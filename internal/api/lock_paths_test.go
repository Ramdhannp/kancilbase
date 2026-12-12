package api_test

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMigrationCreatedCollectionLocked: collection yang lahir lewat migrasi metadata mengikuti
// aturan yang sama dengan API: tanpa rule = terkunci; rule yang tidak disebut = terkunci; hanya
// operasi yang ditulis eksplisit yang terbuka.
func TestMigrationCreatedCollectionLocked(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	e.api.MigrationsDir = dir
	const idField = `[{"name":"id","type":"text","system":true,"required":true},{"name":"created_at","type":"date","system":true},{"name":"updated_at","type":"date","system":true}]`
	sql := "-- kancil:migration v1\n-- destructive: false\n" +
		"CREATE TABLE bare (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());\n" +
		"CREATE TABLE half (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());\n" +
		"-- kancil:metadata\n" +
		`-- {"collection":"bare","op":"create","after":{"name":"bare","type":"base","fields":` + idField + `}}` + "\n" +
		`-- {"collection":"half","op":"create","after":{"name":"half","type":"base","fields":` + idField + `,"rules":{"list":"@public"}}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "0001_new.sql"), []byte(sql), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, body := e.do("POST", "/api/admin/migrations/run", nil); code != 200 {
		t.Fatalf("run: %d %v", code, body)
	}
	for _, name := range []string{"bare", "half"} {
		if code, body := e.do("POST", "/api/collections/"+name+"/records", map[string]any{}); code != 200 {
			t.Fatalf("superuser create %s: %d %v", name, code, body)
		}
	}
	// bare: semua operasi tertutup untuk anonim.
	_, rec := e.do("GET", "/api/collections/bare/records", nil)
	items, _ := rec["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("superuser list: %v", rec)
	}
	id := items[0].(map[string]any)["id"].(string)
	if code, out := e.anon("GET", "/api/collections/bare/records", nil); code != 200 || out["totalItems"].(float64) != 0 {
		t.Errorf("bare list: %d %v", code, out)
	}
	for _, c := range []struct{ m, p string }{
		{"GET", "/records/" + id}, {"PATCH", "/records/" + id}, {"DELETE", "/records/" + id},
	} {
		if code, _ := e.anon(c.m, "/api/collections/bare"+c.p, map[string]any{}); code != 404 {
			t.Errorf("bare %s: %d", c.m, code)
		}
	}
	if code, _ := e.anon("POST", "/api/collections/bare/records", map[string]any{}); code != 403 {
		t.Errorf("bare create: %d", code)
	}
	// half: list terbuka, sisanya tetap terkunci.
	if code, out := e.anon("GET", "/api/collections/half/records", nil); code != 200 || out["totalItems"].(float64) != 1 {
		t.Errorf("half list: %d %v", code, out)
	}
	if code, _ := e.anon("POST", "/api/collections/half/records", map[string]any{}); code != 403 {
		t.Errorf("half create: %d", code)
	}
	_, got := e.do("GET", "/api/admin/collections/bare", nil)
	if lock := got["lock"].(map[string]any); lock["level"] != "locked" {
		t.Errorf("bare lock: %v", lock)
	}
}
