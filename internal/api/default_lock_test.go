package api_test

import (
	"context"
	"testing"
)

func TestNewCollectionDefaultLocked(t *testing.T) {
	e := newEnv(t)
	// Tidak bisa membuat collection yang langsung terbuka.
	code, body := e.do("POST", "/api/admin/collections", map[string]any{"name": "notes", "rules": map[string]any{"list": "@public"}})
	if code != 400 || body["data"].(map[string]any)["rules"] == nil {
		t.Fatalf("create with rules: %d %v", code, body)
	}
	if e.tableExists("notes") {
		t.Fatal("rejected create must not create table")
	}
	code, body = e.do("POST", "/api/admin/collections", map[string]any{"name": "notes"})
	if code != 201 {
		t.Fatalf("create: %d %v", code, body)
	}
	rules := body["collection"].(map[string]any)["rules"].(map[string]any)
	for _, op := range []string{"list", "view", "create", "update", "delete"} {
		if v, ok := rules[op]; !ok || v != nil {
			t.Errorf("rule %s should be null, got %v (present=%v)", op, v, ok)
		}
	}
	// Tersimpan eksplisit di database (bukan hanya default kolom).
	var explicit bool
	_ = e.pool.QueryRow(context.Background(),
		`SELECT rules = '{"list":null,"view":null,"create":null,"update":null,"delete":null}'::jsonb FROM _collections WHERE name = 'notes'`).Scan(&explicit)
	if !explicit {
		t.Errorf("rules not stored as all-null")
	}
	e.do("POST", "/api/admin/collections/notes/fields", map[string]any{"name": "body", "type": "text"})

	// Status kunci di admin API.
	_, got := e.do("GET", "/api/admin/collections/notes", nil)
	lock := got["lock"].(map[string]any)
	if lock["level"] != "locked" || len(lock["locked"].([]any)) != 5 {
		t.Errorf("lock: %v", lock)
	}

	// Semua akses non-superuser tertolak; superuser tetap bisa.
	_, rec := e.do("POST", "/api/collections/notes/records", map[string]any{"body": "rahasia"})
	path := "/api/collections/notes/records/" + rec["id"].(string)
	for _, who := range []string{"", "11111111-1111-4111-8111-111111111111"} {
		call := func(method, p string, b any) int {
			if who == "" {
				c, _ := e.anon(method, p, b)
				return c
			}
			c, _ := e.as(who, method, p, b)
			return c
		}
		code, list := e.anon("GET", "/api/collections/notes/records", nil)
		if code != 200 || list["totalItems"].(float64) != 0 {
			t.Errorf("list: %d %v", code, list)
		}
		for _, c := range []struct {
			method, path string
			body         any
			want         int
		}{
			{"GET", path, nil, 404},
			{"POST", "/api/collections/notes/records", map[string]any{"body": "x"}, 403},
			{"PATCH", path, map[string]any{"body": "x"}, 404},
			{"DELETE", path, nil, 404},
		} {
			if got := call(c.method, c.path, c.body); got != c.want {
				t.Errorf("user %q %s %s: %d want %d", who, c.method, c.path, got, c.want)
			}
		}
	}
	if code, _ := e.do("GET", path, nil); code != 200 {
		t.Errorf("superuser view: %d", code)
	}

	// Rule merujuk field yang lalu dihapus → ditandai broken dan tetap menolak.
	e.setRule("notes", "list", `body != ""`)
	e.setRule("notes", "view", "@public")
	if code, _ := e.do("DELETE", "/api/admin/collections/notes/fields/body?confirm=notes", nil); code != 200 {
		t.Fatalf("delete field: %d", code)
	}
	_, got = e.do("GET", "/api/admin/collections/notes", nil)
	lock = got["lock"].(map[string]any)
	if lock["level"] != "partial" || len(lock["broken"].([]any)) != 1 || lock["broken"].([]any)[0] != "list" || len(lock["public"].([]any)) != 1 {
		t.Errorf("broken lock: %v", lock)
	}
	if _, list := e.anon("GET", "/api/collections/notes/records", nil); list["totalItems"].(float64) != 0 {
		t.Errorf("broken rule must deny")
	}
}
