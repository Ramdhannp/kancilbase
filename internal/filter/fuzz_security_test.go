package filter

import (
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// Koleksi untuk fuzz keamanan: satu field hidden di collection sendiri dan di collection relasi.
var (
	fuzzUsers = &schema.Collection{Name: "users", Type: schema.TypeAuth, Fields: append(schema.DefaultFields(schema.TypeAuth),
		schema.Field{Name: "pin", Type: schema.FieldText, Hidden: true})}
	fuzzNotes = &schema.Collection{Name: "notes", Type: schema.TypeBase, Fields: append(schema.DefaultFields(schema.TypeBase),
		schema.Field{Name: "title", Type: schema.FieldText},
		schema.Field{Name: "secret", Type: schema.FieldText, Hidden: true},
		schema.Field{Name: "owner", Type: schema.FieldRelation, RelationTo: "users"})}
)

func fuzzResolve(name string) (*schema.Collection, bool) {
	switch name {
	case "users":
		return fuzzUsers, true
	case "notes":
		return fuzzNotes, true
	}
	return nil, false
}

// FuzzCompileClientFilter: filter dari klien (AllowHidden=false) yang berhasil dikompilasi tidak
// boleh menyentuh kolom hidden, tidak boleh memuat sisipan SQL mentah (`;`, komentar), dan tidak
// boleh membuat panic di parser, compiler, maupun evaluator memori (#192, OWASP API3/API8).
func FuzzCompileClientFilter(f *testing.F) {
	for _, s := range []string{
		`title = 'x'`, `secret = 'a'`, `owner.pin = '1'`, `owner.email ~ 'a'`, `title ?= 'x' || 1=1`,
		`title = 'x'; DROP TABLE notes --`, `title ~ '%'`, `created >= @now-7d`, `@request.auth.pin = 'x'`,
		`owner.owner.pin = 1`, `title = '\'' || title = "'"`, `(((title = 'a')))`, "title = '\x00'",
	} {
		f.Add(s)
	}
	ctx := Context{Now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Auth: map[string]any{"id": "11111111-1111-1111-1111-111111111111", "pin": "1234"}}
	f.Fuzz(func(t *testing.T, src string) {
		n, err := Parse(src)
		if err != nil {
			return
		}
		var args Args
		sql, err := Compile(n, fuzzNotes, "t", fuzzResolve, ctx, Options{}, &args)
		if err == nil {
			for _, bad := range []string{`"secret"`, `"pin"`, ";", "--", "/*", "*/"} {
				if strings.Contains(sql, bad) {
					t.Fatalf("SQL dari %q memuat %q: %s", src, bad, sql)
				}
			}
		}
		// Evaluator memori harus berhenti tanpa panic untuk input apa pun.
		_, _ = Eval(n, fuzzNotes, map[string]any{"id": "x", "title": "t"}, ctx)
	})
}
