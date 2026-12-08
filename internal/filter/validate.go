package filter

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// Issue adalah satu masalah pada teks rule. Pos adalah offset karakter (mulai 0); -1 bila
// tidak menunjuk ke posisi tertentu.
type Issue struct {
	Message string `json:"message"`
	Pos     int    `json:"pos"`
}

// Check adalah hasil validasi satu rule. Error membuat rule tidak bisa disimpan; Warnings
// hanya peringatan (rule tetap sah, tetapi kemungkinan besar tidak sesuai maksud penulis).
type Check struct {
	Valid    bool    `json:"valid"`
	Error    *Issue  `json:"error,omitempty"`
	Warnings []Issue `json:"warnings"`
}

// RuleOptions memberi konteks validasi rule.
type RuleOptions struct {
	// Op adalah operasi rule: list, view, create, update, delete.
	Op string
	// AuthCollection (boleh nil) dipakai untuk memeriksa @request.auth.<field>.
	AuthCollection *schema.Collection
}

// bodyOps adalah operasi yang membawa body request.
var bodyOps = map[string]bool{"create": true, "update": true}

// ValidateRule memeriksa rule terhadap skema: sintaks, field (termasuk traversal relasi),
// tipe nilai, lalu memberi peringatan untuk pola yang hampir pasti keliru.
// Rule kosong selalu sah (artinya hanya superuser).
func ValidateRule(src string, c *schema.Collection, resolve Resolver, opt RuleOptions) Check {
	res := Check{Valid: true, Warnings: []Issue{}}
	fail := func(err error) Check {
		res.Valid = false
		res.Error = issueOf(err)
		return res
	}
	if strings.TrimSpace(src) == "" {
		return res
	}
	n, err := Parse(src)
	if err != nil {
		return fail(err)
	}

	// Kompilasi dua kali: sebagai anonim dan sebagai pengguna login (nilai contoh), untuk
	// memeriksa tipe sekaligus mendeteksi rule yang hasilnya selalu sama.
	// Pada create/update, run kedua juga memakai body contoh (body bisa berisi apa saja).
	sampleBody := map[string]any{}
	if bodyOps[opt.Op] {
		sampleBody = sampleRecord(c)
	}
	results := make([]string, 0, 2)
	for i, auth := range []map[string]any{nil, sampleRecord(opt.AuthCollection)} {
		body := map[string]any{}
		if i == 1 {
			body = sampleBody
		}
		var args Args
		sql, err := Compile(n, c, "t", resolve, Context{Auth: auth, Body: body, Now: time.Now()}, Options{AllowHidden: true}, &args)
		if err != nil {
			return fail(err)
		}
		results = append(results, sql)
	}

	known := map[string]bool{}
	for _, f := range c.Fields {
		known[f.Name] = true
	}
	if c.Type == schema.TypeAuth {
		known["password"], known["passwordConfirm"] = true, true
	}
	authKnown := map[string]bool{}
	if opt.AuthCollection != nil {
		for _, f := range opt.AuthCollection.Fields {
			authKnown[f.Name] = true
		}
	}
	seen := map[string]bool{}
	warn := func(pos int, format string, a ...any) {
		msg := fmt.Sprintf(format, a...)
		if !seen[msg] {
			seen[msg] = true
			res.Warnings = append(res.Warnings, Issue{Message: msg, Pos: pos})
		}
	}
	Walk(n, func(cmp Compare) {
		for _, o := range []Operand{cmp.Left, cmp.Right} {
			v, ok := o.(Var)
			if !ok {
				continue
			}
			switch {
			case strings.HasPrefix(v.Name, "request.body."):
				key := strings.TrimPrefix(v.Name, "request.body.")
				if !bodyOps[opt.Op] {
					warn(v.Pos, "@%s selalu kosong pada operasi %s (tidak ada body).", v.Name, opt.Op)
				} else if !known[key] {
					warn(v.Pos, "@%s: field “%s” tidak ada di %s.", v.Name, key, c.Name)
				}
			case strings.HasPrefix(v.Name, "request.auth."):
				key := strings.TrimPrefix(v.Name, "request.auth.")
				if opt.AuthCollection != nil && !authKnown[key] {
					warn(v.Pos, "@%s: field “%s” tidak ada di %s; nilainya selalu kosong.", v.Name, key, opt.AuthCollection.Name)
				}
			}
		}
	})

	_, isPublic := n.(Public)
	if results[0] == "TRUE" && c.Type == schema.TypeAuth && (opt.Op == "update" || opt.Op == "delete") {
		warn(-1, "Rule ini meloloskan siapa pun, termasuk yang belum login, untuk %s akun di %s: email dan password siapa pun bisa diganti atau akunnya dihapus.", opt.Op, c.Name)
	}
	switch {
	case results[0] == "FALSE" && results[1] == "FALSE":
		warn(-1, "Rule ini tidak pernah lolos untuk siapa pun; hanya superuser yang bisa mengakses (sama dengan rule kosong).")
	case results[0] == "TRUE" && results[1] == "TRUE" && !isPublic:
		warn(-1, "Rule ini selalu lolos untuk siapa pun, termasuk yang belum login (sama dengan @public).")
	}
	return res
}

func issueOf(err error) *Issue {
	var se *SyntaxError
	var ce *CompileError
	switch {
	case errors.As(err, &se):
		return &Issue{Message: se.Msg, Pos: se.Pos}
	case errors.As(err, &ce):
		return &Issue{Message: ce.Msg, Pos: ce.Pos}
	}
	return &Issue{Message: err.Error(), Pos: -1}
}

// sampleRecord membuat record contoh dengan nilai tidak kosong sesuai tipe field.
func sampleRecord(c *schema.Collection) map[string]any {
	rec := map[string]any{"id": "00000000-0000-4000-8000-000000000001"}
	if c == nil {
		return rec
	}
	for _, f := range c.Fields {
		if f.Name == "id" {
			continue
		}
		switch f.Type {
		case schema.FieldNumber:
			rec[f.Name] = 1.0
		case schema.FieldBool:
			rec[f.Name] = true
		case schema.FieldDate:
			rec[f.Name] = time.Now()
		case schema.FieldRelation:
			rec[f.Name] = "00000000-0000-4000-8000-000000000002"
		default:
			rec[f.Name] = "contoh"
		}
	}
	return rec
}
