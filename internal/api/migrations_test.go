package api_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRunMigrationsEndpointConfirmation(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	e.api.MigrationsDir = dir
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `CREATE TABLE notes (id int, body text); INSERT INTO notes VALUES (1, 'x')`); err != nil {
		t.Fatal(err)
	}
	write := func(name, sql string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(sql), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("0001_tag.sql", "-- kancil:migration v1\n-- destructive: false\nALTER TABLE notes ADD COLUMN tag text;\n")
	write("0002_drop.sql", "-- kancil:migration v1\n-- destructive: true\nALTER TABLE notes DROP COLUMN body;\n")

	code, body := e.do("POST", "/api/admin/migrations/run", nil)
	data, _ := body["data"].(map[string]any)
	if code != 409 || data["code"] != "confirmation_required" || len(data["files"].([]any)) != 1 {
		t.Fatalf("unconfirmed: %d %v", code, body)
	}
	if code, body := e.do("GET", "/api/admin/migrations/preview", nil); code != 200 || len(body["files"].([]any)) != 2 {
		t.Fatalf("nothing should have run: %d %v", code, body)
	}

	code, body = e.do("POST", "/api/admin/migrations/run", map[string]any{"confirm": []string{"0002_drop.sql"}})
	if code != 200 || len(body["ran"].([]any)) != 2 {
		t.Fatalf("confirmed: %d %v", code, body)
	}
	if code, body := e.do("POST", "/api/admin/migrations/run", nil); code != 200 || len(body["ran"].([]any)) != 0 {
		t.Fatalf("idempotent: %d %v", code, body)
	}

	// File lama diubah setelah dijalankan → 409, tidak dijalankan ulang.
	write("0001_tag.sql", "-- kancil:migration v1\nALTER TABLE notes ADD COLUMN tag2 text;\n")
	if code, _ := e.do("POST", "/api/admin/migrations/run", nil); code != 409 {
		t.Errorf("drift: %d", code)
	}
	if code, _ := e.anon("POST", "/api/admin/migrations/run", nil); code != 401 {
		t.Errorf("guard: %d", code)
	}
}

func TestDeleteCollectionWithDataNeedsConfirmation(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"})
	_, _ = e.pool.Exec(context.Background(), `INSERT INTO posts DEFAULT VALUES`)
	code, body := e.do("DELETE", "/api/admin/collections/posts", nil)
	if data, _ := body["data"].(map[string]any); code != 409 || data["confirmWord"] != "posts" || !e.tableExists("posts") {
		t.Fatalf("unconfirmed: %d %v", code, body)
	}
	if code, body := e.do("DELETE", "/api/admin/collections/posts?dryRun=true", nil); code != 200 || body["destructive"] != true {
		t.Fatalf("dry run: %d %v", code, body)
	}
	if code, _ := e.send("DELETE", "/api/admin/collections/posts", nil, map[string]string{superuserHeader: "1", "X-Kancil-Confirm": "posts"}); code != 200 || e.tableExists("posts") {
		t.Fatalf("confirmed via header: %d", code)
	}
}
