package api_test

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/filter"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/rules"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// Differential test wajib (PRD V02-07): evaluator rule di memori (realtime) harus memberi hasil
// identik dengan compiler SQL untuk kasus yang sama — NULL, string kosong, case-sensitivity ~,
// perbandingan tanggal — dan menyerahkan ke SQL apa pun yang di luar cakupannya.
func TestRuleEvalMatchesSQL(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mkUser := func(email, name string) string {
		code, u := e.do("POST", "/api/collections/users/records", map[string]any{"email": email, "password": "rahasia123", "passwordConfirm": "rahasia123", "name": name})
		if code != 200 {
			t.Fatalf("user: %d %v", code, u)
		}
		return u["id"].(string)
	}
	u1, u2 := mkUser("a@contoh.id", "Alice"), mkUser("b@contoh.id", "")

	e.do("POST", "/api/admin/collections", map[string]any{"name": "items"})
	for _, f := range []map[string]any{
		{"name": "title", "type": "text"}, {"name": "note", "type": "text"},
		{"name": "n", "type": "number"}, {"name": "n2", "type": "number"},
		{"name": "flag", "type": "bool"}, {"name": "at", "type": "date"}, {"name": "at2", "type": "date"},
		{"name": "owner", "type": "relation", "relationTo": "users"},
		{"name": "data", "type": "json"}, {"name": "secret", "type": "text", "hidden": true},
	} {
		if code, b := e.do("POST", "/api/admin/collections/items/fields", f); code != 201 {
			t.Fatalf("field %v: %d %v", f["name"], code, b)
		}
	}
	now := time.Now().UTC()
	rows := []map[string]any{
		{"title": "Halo", "note": "halo dunia", "n": 5, "n2": 3, "flag": true, "at": "2026-03-01T10:00:00Z", "at2": "2026-03-01T10:00:00Z", "owner": u1},
		{"title": "", "n2": 1, "flag": false, "owner": nil},
		{"note": "", "n": 0, "n2": 0, "at": "2025-12-31T23:59:59Z", "at2": "2026-01-01T00:00:00Z", "owner": u2},
		{"title": "50% off", "note": "a_b", "n": 10.5, "n2": 20, "flag": true, "at": now.Add(-time.Hour).Format(time.RFC3339Nano), "owner": u1, "secret": "s"},
		{"title": "HALO", "note": "HALO", "n": -1, "n2": -1, "flag": false, "at": "2026-06-01T00:00:00Z", "at2": "2026-05-31T00:00:00Z", "owner": u2},
		{"title": "aXb", "note": "Alice", "n": 5, "at": now.Add(-40 * 24 * time.Hour).Format(time.RFC3339Nano), "data": []any{"x", 3}},
		{"title": "halo", "note": "halo", "n": 3, "n2": 5, "at": now.Add(time.Hour).Format(time.RFC3339Nano), "owner": strings.ToUpper(u1)},
	}
	for _, r := range rows {
		if code, b := e.do("POST", "/api/collections/items/records", r); code != 200 {
			t.Fatalf("row %v: %d %v", r, code, b)
		}
	}
	// Snapshot persis seperti yang dibawa event realtime: JSON hasil serializer.
	_, list := e.do("GET", "/api/collections/items/records?perPage=100", nil)
	var snaps []map[string]any
	for _, it := range list["items"].([]any) {
		snaps = append(snaps, it.(map[string]any))
	}
	col, err := e.svc.Lookup(ctx, "items")
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(name string) (*schema.Collection, bool) {
		c, err := e.svc.Lookup(ctx, name)
		return c, err == nil
	}
	auths := map[string]map[string]any{
		"anon": nil,
		"u1":   {"id": u1, "name": "Alice", "email": "a@contoh.id"},
		"u2":   {"id": u2, "name": "", "email": "b@contoh.id"},
	}

	memory := []string{
		`title = "Halo"`, `title = "halo"`, `title != "halo"`, `title ~ "HAL"`, `title !~ "hal"`,
		`title = ""`, `title != ""`, `title = null`, `title != null`, `note ~ ""`, `note !~ ""`,
		`title ~ "50%"`, `title ~ "%"`, `note ~ "a_b"`, `title ~ "a_b"`, `title = note`, `title != note`,
		`n > 5`, `n >= 5`, `n < 5`, `n <= 0`, `n = 5`, `n != 5`, `n = ""`, `n != null`, `n > "3"`, `n >= n2`, `n < n2`, `n = n2`, `n != n2`,
		`flag = true`, `flag != true`, `flag = false`, `flag = ""`, `flag != false`,
		`at > "2026-01-01"`, `at <= "2026-06-01T00:00:00Z"`, `at = null`, `at != null`, `at >= @now`, `at < @now-30d`,
		`at > @todayStart`, `at = "2026-03-01T10:00:00Z"`, `at = at2`, `at < at2`, `at >= at2`,
		`owner = @request.auth.id`, `owner != @request.auth.id`, `owner = ""`, `id = "bukan-uuid"`, `id != "bukan-uuid"`,
		`owner = "` + strings.ToUpper(u1) + `"`, `@request.auth.id != "" && owner = @request.auth.id`,
		`title = "HALO" || n > 5`, `(n > 0 && flag = true) || owner = @request.auth.id`, `note = @request.auth.name`,
		`note ~ @request.auth.name`, `@request.auth.name ~ "ali"`, `@public`, `title = "x" && n > 1000`,
		`@request.auth.email != "" && (title ~ "halo" || n >= 10)`,
		// Anonim: field vs @request.auth.* tidak pernah cocok (negatif selalu benar); sesama auth konstanta.
		`note !~ @request.auth.name`, `@request.auth.id = owner || flag = true`, `@request.auth.id = @request.auth.id`,
	}
	fallback := []string{`owner.name = "Alice"`, `data ~ "x"`, `data ?= "x"`, `secret = "s"`, `title > "m"`, `title ~ note`, `n > 1 && owner.email ~ "contoh"`}

	eng := &rules.Engine{}
	for _, src := range append(append([]string{}, memory...), fallback...) {
		rule := src
		for who, auth := range auths {
			req := rules.Request{Auth: auth, Ctx: filter.Context{Now: now}}
			var args filter.Args
			res := eng.Compile(col, &rule, records.Alias, resolve, req, &args)
			if res.Verdict == rules.Deny && res.SQL == "FALSE" && !strings.Contains(rule, "auth") && !strings.Contains(rule, "bukan") && !strings.Contains(rule, "1000") {
				t.Fatalf("rule %q tidak valid untuk compiler: %+v", rule, res)
			}
			sqlIDs := map[string]bool{}
			q := `SELECT ` + records.Alias + `.id::text FROM items ` + records.Alias + ` WHERE ` + res.SQL
			r, err := e.pool.Query(ctx, q, args.Values...)
			if err != nil {
				t.Fatalf("%q: %v\n%s", rule, err, q)
			}
			for r.Next() {
				var id string
				_ = r.Scan(&id)
				sqlIDs[id] = true
			}
			r.Close()

			var memIDs []string
			supported := true
			for _, snap := range snaps {
				ok, inScope := eng.Eval(col, &rule, req, snap)
				if !inScope {
					supported = false
					break
				}
				if ok {
					memIDs = append(memIDs, snap["id"].(string))
				}
			}
			isMemory := contains(memory, rule)
			if supported != isMemory {
				t.Fatalf("%q (%s): cakupan memori = %v, seharusnya %v", rule, who, supported, isMemory)
			}
			if !supported {
				continue
			}
			var want []string
			for id := range sqlIDs {
				want = append(want, id)
			}
			sort.Strings(want)
			sort.Strings(memIDs)
			if fmt.Sprint(want) != fmt.Sprint(memIDs) {
				t.Errorf("%q (%s): SQL %d baris %v, memori %d baris %v", rule, who, len(want), titlesOf(snaps, want), len(memIDs), titlesOf(snaps, memIDs))
			}
		}
	}
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func titlesOf(snaps []map[string]any, ids []string) []string {
	var out []string
	for _, id := range ids {
		for _, s := range snaps {
			if s["id"] == id {
				out = append(out, fmt.Sprintf("%q", s["title"]))
			}
		}
	}
	return out
}
