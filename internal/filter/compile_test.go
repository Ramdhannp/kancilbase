package filter

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

var (
	usersCol = &schema.Collection{Name: "users", Type: schema.TypeAuth, Fields: schema.DefaultFields(schema.TypeAuth)}
	postsCol = &schema.Collection{Name: "posts", Type: schema.TypeBase, Fields: append(schema.DefaultFields(schema.TypeBase),
		schema.Field{Name: "title", Type: schema.FieldText},
		schema.Field{Name: "views", Type: schema.FieldNumber},
		schema.Field{Name: "published", Type: schema.FieldBool},
		schema.Field{Name: "published_at", Type: schema.FieldDate},
		schema.Field{Name: "tags", Type: schema.FieldJSON},
		schema.Field{Name: "owner", Type: schema.FieldRelation, RelationTo: "users"},
	)}
)

func resolveTest(name string) (*schema.Collection, bool) {
	switch name {
	case "users":
		return usersCol, true
	case "posts":
		return postsCol, true
	}
	return nil, false
}

func compileStr(t *testing.T, src string, ctx Context, opts Options) (string, []any, error) {
	t.Helper()
	n, err := Parse(src)
	if err != nil {
		t.Fatalf("parse %q: %v", src, err)
	}
	var args Args
	sql, err := Compile(n, postsCol, "t", resolveTest, ctx, opts, &args)
	return sql, args.Values, err
}

func TestCompileShapes(t *testing.T) {
	now := time.Date(2026, 3, 10, 15, 0, 0, 0, time.UTC)
	ctx := Context{Now: now, Auth: map[string]any{"id": "11111111-1111-1111-1111-111111111111"}}
	cases := []struct {
		src      string
		wantSQL  string
		wantArgs []any
	}{
		{"", "TRUE", nil},
		{"@public", "TRUE", nil},
		{"views > 10", `(t."views" > $1::double precision)`, []any{10.0}},
		{"title = null", `(t."title" IS NULL OR t."title" = '')`, nil},
		{"title != 'x'", `(t."title" IS NULL OR t."title" <> $1::text)`, []any{"x"}},
		{"title ~ '50%_'", `(t."title"::text ILIKE $1 ESCAPE '\')`, []any{`%50\%\_%`}},
		{"owner = @request.auth.id", `(t."owner" = $1::uuid)`, []any{"11111111-1111-1111-1111-111111111111"}},
		{"@request.auth.id != ''", "TRUE", nil},
		{"id = 'nope'", "FALSE", nil},
		{"published_at < @now", `(t."published_at" < $1::timestamptz)`, []any{now}},
		{"published_at >= @todayStart-1d", `(t."published_at" >= $1::timestamptz)`, []any{time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC)}},
		{"10 < views", `(t."views" > $1::double precision)`, []any{10.0}},
		{"created_at < updated_at", `(t."created_at" < t."updated_at")`, nil},
		{"owner.email = 'a@b.c'", `((SELECT t_r1."email" FROM "users" t_r1 WHERE t_r1."id" = t."owner") = $1::text)`, []any{"a@b.c"}},
		{"published = true && (views > 1 || title ~ 'go')", `((t."published" = $1::boolean) AND ((t."views" > $2::double precision) OR (t."title"::text ILIKE $3 ESCAPE '\')))`, []any{true, 1.0, "%go%"}},
	}
	cases = append(cases,
		struct {
			src      string
			wantSQL  string
			wantArgs []any
		}{"views > 1 && @request.auth.id = ''", "FALSE", nil},
		struct {
			src      string
			wantSQL  string
			wantArgs []any
		}{"views > 1 || @request.auth.id != ''", "TRUE", nil},
		struct {
			src      string
			wantSQL  string
			wantArgs []any
		}{"@request.auth.id != '' && views > 2", `(t."views" > $1::double precision)`, []any{2.0}},
	)
	for _, c := range cases {
		sql, args, err := compileStr(t, c.src, ctx, Options{})
		if err != nil {
			t.Errorf("%q: %v", c.src, err)
			continue
		}
		if sql != c.wantSQL {
			t.Errorf("%q:\n got %s\nwant %s", c.src, sql, c.wantSQL)
		}
		if len(args) != len(c.wantArgs) {
			t.Errorf("%q: args %v, want %v", c.src, args, c.wantArgs)
			continue
		}
		for i := range args {
			if a, ok := args[i].(time.Time); ok {
				if !a.Equal(c.wantArgs[i].(time.Time)) {
					t.Errorf("%q arg %d: %v want %v", c.src, i, a, c.wantArgs[i])
				}
			} else if args[i] != c.wantArgs[i] {
				t.Errorf("%q arg %d: %v want %v", c.src, i, args[i], c.wantArgs[i])
			}
		}
	}
}

func TestCompileAnonymousAuth(t *testing.T) {
	sql, _, err := compileStr(t, "@request.auth.id != ''", Context{}, Options{})
	if err != nil || sql != "FALSE" {
		t.Fatalf("anon: %s %v", sql, err)
	}
	// Anonim tidak pernah cocok dengan field lewat @request.auth.* (bukan "baris tanpa owner").
	for src, want := range map[string]string{
		"owner = @request.auth.id":            "FALSE",
		"@request.auth.id = owner":            "FALSE",
		"owner.id = @request.auth.id":         "FALSE",
		"title ~ @request.auth.name":          "FALSE",
		"owner != @request.auth.id":           "TRUE",
		"title !~ @request.auth.name":         "TRUE",
		"@request.auth.id = @request.body.x":  "FALSE",
		"@request.auth.id = @request.auth.id": "TRUE",  // sesama auth: konstanta
		"@request.auth.role = 'admin'":        "FALSE", // literal: konstanta ("" = 'admin')
		"@request.auth.id = ''":               "TRUE",
	} {
		sql, _, err := compileStr(t, src, Context{}, Options{})
		if err != nil || sql != want {
			t.Errorf("anon %s: %s %v, want %s", src, sql, err, want)
		}
	}
}

func TestCompileErrors(t *testing.T) {
	cases := map[string]string{
		"missing = 1":               "tidak ada",
		"owner.password_hash = 'x'": "tidak bisa dipakai",
		"title.foo = 1":             "bukan relation",
		"views = 'abc'":             "angka",
		"published = 'yes'":         "true atau false",
		"published_at > 'kemarin'":  "tanggal",
		"views ~ 'x'":               "hanya untuk teks",
		"published > true":          "tidak berlaku",
		"views = title":             "Tidak bisa membandingkan",
		"owner.owner.email = 'x'":   "tidak ada", // users tidak punya owner
	}
	for src, want := range cases {
		_, _, err := compileStr(t, src, Context{}, Options{})
		var ce *CompileError
		if !errors.As(err, &ce) || !strings.Contains(ce.Msg, want) {
			t.Errorf("%q: err %v, want contains %q", src, err, want)
		}
	}
	// Rule (AllowHidden) boleh memakai field hidden.
	if _, _, err := compileStr(t, "owner.password_hash != ''", Context{}, Options{AllowHidden: true}); err != nil {
		t.Errorf("AllowHidden: %v", err)
	}
}

func TestCompileTraversalLimit(t *testing.T) {
	path := strings.Repeat("owner.", MaxTraversal+1) + "id"
	_, _, err := compileStr(t, path+" = ''", Context{}, Options{})
	if err == nil || !strings.Contains(err.Error(), "maksimal") {
		t.Fatalf("expected traversal limit, got %v", err)
	}
}

// TestCompileExecutes menjalankan hasil kompilasi di PostgreSQL sungguhan.
func TestCompileExecutes(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	for _, stmt := range []string{"CREATE EXTENSION IF NOT EXISTS pgcrypto"} {
		_, _ = pool.Exec(ctx, stmt)
	}
	for _, c := range []*schema.Collection{usersCol, postsCol} {
		for _, stmt := range schema.CreateTableSQL(c.Name, c.Fields) {
			if _, err := pool.Exec(ctx, stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		}
	}
	const alice = "aaaaaaaa-0000-0000-0000-000000000001"
	const bob = "bbbbbbbb-0000-0000-0000-000000000002"
	mustExec := func(sql string, args ...any) {
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	mustExec(`INSERT INTO users (id, email, password_hash, name) VALUES ($1,'alice@x.io','h','Alice'),($2,'bob@x.io','h','Bob')`, alice, bob)
	mustExec(`INSERT INTO posts (title, views, published, published_at, tags, owner) VALUES
		('Halo Go', 50, true, '2026-03-01T00:00:00Z', '["go","db"]', $1),
		('50% diskon_', 5, false, NULL, '["promo"]', $2),
		('', 0, false, '2026-03-09T12:00:00Z', NULL, NULL),
		(NULL, NULL, true, '2026-03-10T08:00:00Z', '[1, 2, 30]', $1)`, alice, bob)

	now := time.Date(2026, 3, 10, 15, 0, 0, 0, time.UTC)
	cctx := Context{Now: now, Auth: map[string]any{"id": alice}}
	cases := map[string][]string{
		"views > 10":                       {"Halo Go"},
		"title = ''":                       {"", "<nil>"},
		"title != ''":                      {"50% diskon_", "Halo Go"},
		"title ~ '50%'":                    {"50% diskon_"},
		"title ~ 'n_'":                     {"50% diskon_"},
		"title !~ 'go'":                    {"", "50% diskon_", "<nil>"},
		"owner = @request.auth.id":         {"<nil>", "Halo Go"},
		"owner.name = 'Bob'":               {"50% diskon_"},
		"owner.email ~ 'ALICE'":            {"<nil>", "Halo Go"},
		"published_at >= @todayStart-1d":   {"", "<nil>"},
		"published_at < '2026-03-05'":      {"Halo Go"},
		"tags ?= 'go'":                     {"Halo Go"},
		"tags ?> 10":                       {"<nil>"},
		"tags ?~ 'pro'":                    {"50% diskon_"},
		"id = 'not-a-uuid'":                {},
		"id != 'not-a-uuid'":               {"", "50% diskon_", "<nil>", "Halo Go"},
		"published = true && views = null": {"<nil>"},
		"owner = null":                     {""},
	}
	for src, want := range cases {
		n, err := Parse(src)
		if err != nil {
			t.Fatalf("parse %q: %v", src, err)
		}
		var args Args
		where, err := Compile(n, postsCol, "t", resolveTest, cctx, Options{}, &args)
		if err != nil {
			t.Errorf("compile %q: %v", src, err)
			continue
		}
		rows, err := pool.Query(ctx, `SELECT coalesce(title, '<nil>') FROM posts t WHERE `+where, args.Values...)
		if err != nil {
			t.Errorf("exec %q (%s): %v", src, where, err)
			continue
		}
		got := []string{}
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			got = append(got, s)
		}
		rows.Close()
		sort.Strings(got)
		sort.Strings(want)
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%q: got %q want %q\n  sql: %s", src, got, want, where)
		}
	}
}
