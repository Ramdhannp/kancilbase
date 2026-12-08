package rules

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/filter"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

var (
	users = &schema.Collection{Name: "users", Type: schema.TypeAuth, Fields: schema.DefaultFields(schema.TypeAuth)}
	posts = &schema.Collection{Name: "posts", Fields: append(schema.DefaultFields(schema.TypeBase),
		schema.Field{Name: "title", Type: schema.FieldText},
		schema.Field{Name: "status", Type: schema.FieldSelect, Options: []string{"draft", "published"}},
		schema.Field{Name: "owner", Type: schema.FieldRelation, RelationTo: "users"},
	)}
)

func resolve(name string) (*schema.Collection, bool) {
	if name == "users" {
		return users, true
	}
	return nil, false
}

func str(s string) *string { return &s }

const alice = "11111111-1111-4111-8111-111111111111"

func TestCompileVerdicts(t *testing.T) {
	e := &Engine{}
	anon := Request{}
	user := Request{Auth: map[string]any{"id": alice, "verified": true}}
	su := Request{Superuser: true}
	cases := []struct {
		name    string
		rule    *string
		req     Request
		verdict Verdict
		sql     string
		args    []any
	}{
		{"superuser bypass", nil, su, Allow, "TRUE", nil},
		{"empty rule", nil, user, Deny, "FALSE", nil},
		{"blank rule", str("   "), user, Deny, "FALSE", nil},
		{"public", str("@public"), anon, Allow, "TRUE", nil},
		{"login required anon", str(`@request.auth.id != ""`), anon, NeedsLogin, "FALSE", nil},
		{"login required user", str(`@request.auth.id != ""`), user, Allow, "TRUE", nil},
		{"anon only rule, logged in", str(`@request.auth.id = ""`), user, Deny, "FALSE", nil},
		{"owner user", str(`owner = @request.auth.id`), user, Conditional, `(t."owner" = $1::uuid)`, []any{alice}},
		{"owner anon", str(`owner = @request.auth.id`), anon, NeedsLogin, "FALSE", nil},
		{"mixed anon", str(`@request.auth.id != "" && status = "published"`), anon, NeedsLogin, "FALSE", nil},
		{"mixed user", str(`@request.auth.verified = true && status = "published"`), user, Conditional, `(t."status" IS NULL OR t."status" <> $1::text)`, nil},
		{"invalid rule denies", str(`nope = 1`), user, Deny, "FALSE", nil},
		{"syntax error denies", str(`status = `), user, Deny, "FALSE", nil},
		{"body rule", str(`@request.body.title ~ "go"`), Request{Body: map[string]any{"title": "Belajar Go"}}, Allow, "TRUE", nil},
		{"query rule", str(`status = @request.query.status`), Request{Query: map[string]string{"status": "draft"}}, Conditional, `(t."status" = $1::text)`, []any{"draft"}},
	}
	for _, c := range cases {
		var args filter.Args
		got := e.Compile(posts, c.rule, "t", resolve, c.req, &args)
		if got.Verdict != c.verdict {
			t.Errorf("%s: verdict %v want %v (sql %s)", c.name, got.Verdict, c.verdict, got.SQL)
		}
		if c.name == "mixed user" {
			// status = "published" → kolom = $1
			if got.SQL != `(t."status" = $1::text)` || fmt.Sprint(args.Values) != "[published]" {
				t.Errorf("%s: %s %v", c.name, got.SQL, args.Values)
			}
			continue
		}
		if got.SQL != c.sql || fmt.Sprint(args.Values) != fmt.Sprint(c.args) && !(len(args.Values) == 0 && len(c.args) == 0) {
			t.Errorf("%s: sql %s args %v, want %s %v", c.name, got.SQL, args.Values, c.sql, c.args)
		}
	}
}

func TestCompileAppendsToExistingArgs(t *testing.T) {
	e := &Engine{}
	args := filter.Args{Values: []any{"x", 2}}
	got := e.Compile(posts, str(`owner = @request.auth.id && title ~ "a"`), "t", resolve, Request{Auth: map[string]any{"id": alice}}, &args)
	if !strings.Contains(got.SQL, "$3") || !strings.Contains(got.SQL, "$4") || len(args.Values) != 4 {
		t.Fatalf("placeholders must continue numbering: %s %v", got.SQL, args.Values)
	}
	// Rule tidak valid tidak meninggalkan argumen sisa.
	args = filter.Args{Values: []any{"x"}}
	e.Compile(posts, str(`owner = @request.auth.id && nope = 1`), "t", resolve, Request{Auth: map[string]any{"id": alice}}, &args)
	if len(args.Values) != 1 {
		t.Fatalf("leftover args after failed compile: %v", args.Values)
	}
}

func TestNowIsParameter(t *testing.T) {
	e := &Engine{}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	c := &schema.Collection{Name: "events", Fields: append(schema.DefaultFields(schema.TypeBase), schema.Field{Name: "starts", Type: schema.FieldDate})}
	var args filter.Args
	got := e.Compile(c, str(`starts > @now-1h`), "t", resolve, Request{Ctx: filter.Context{Now: now}}, &args)
	if got.SQL != `(t."starts" > $1::timestamptz)` || !args.Values[0].(time.Time).Equal(now.Add(-time.Hour)) {
		t.Fatalf("now param: %s %v", got.SQL, args.Values)
	}
}

func TestParseCacheConcurrent(t *testing.T) {
	e := &Engine{}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				var args filter.Args
				rule := fmt.Sprintf(`title = "t%d"`, (i*50+j)%(MaxCache+10))
				if got := e.Compile(posts, &rule, "t", resolve, Request{}, &args); got.Verdict != Conditional {
					t.Errorf("verdict %v", got.Verdict)
				}
			}
		}(i)
	}
	wg.Wait()
	e.mu.RLock()
	n := len(e.cache)
	e.mu.RUnlock()
	if n > MaxCache {
		t.Fatalf("cache exceeded limit: %d", n)
	}
}

func TestHiddenFields(t *testing.T) {
	c := &schema.Collection{Name: "posts", Fields: []schema.Field{
		{Name: "title", Type: schema.FieldText},
		{Name: "secret", Type: schema.FieldText, Hidden: true},
		{Name: "pin", Type: schema.FieldText, Hidden: true},
		{Name: "owner", Type: schema.FieldRelation, RelationTo: "users"},
	}}
	e := &Engine{}
	str := func(s string) *string { return &s }
	cases := []struct {
		name string
		rule *string
		want []string
	}{
		{"nil", nil, nil},
		{"kosong", str(""), nil},
		{"rusak", str("secret ="), nil},
		{"publik", str("@public"), nil},
		{"tanpa hidden", str(`title = "a" && owner = @request.auth.id`), nil},
		{"satu hidden", str(`secret != "x"`), []string{"secret"}},
		{"hidden di kanan", str(`"x" = secret`), []string{"secret"}},
		{"dua hidden terurut dan unik", str(`pin = "1" || secret = "a" || secret = "b"`), []string{"pin", "secret"}},
		{"melalui relasi bukan hidden milik c", str(`owner.secret = "x"`), nil},
		{"hidden di dalam kombinasi", str(`title = "a" && (pin = "1" || title = "b")`), []string{"pin"}},
	}
	for _, tc := range cases {
		got := e.HiddenFields(c, tc.rule)
		if len(got) != len(tc.want) {
			t.Errorf("%s: %v, mau %v", tc.name, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: %v, mau %v", tc.name, got, tc.want)
			}
		}
	}
}
