package api_test

import (
	"context"
	"testing"
)

func TestProductionSchemaLock(t *testing.T) {
	e := newEnv(t)
	e.svc.Env = "production"
	ctx := context.Background()

	code, body := e.do("GET", "/api/admin/settings/schema", nil)
	if code != 200 || body["env"] != "production" || body["allowSchemaChanges"] != false || body["allowSchemaChangesInProduction"] != false {
		t.Fatalf("locked by default: %d %v", code, body)
	}
	// Perubahan skema ditolak; dry run tetap boleh (untuk pratinjau).
	if code, _ := e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"}); code != 403 || e.tableExists("posts") {
		t.Fatalf("locked create: %d", code)
	}
	if code, _ := e.do("POST", "/api/admin/collections?dryRun=true", map[string]any{"name": "posts"}); code != 200 {
		t.Errorf("dry run: %d", code)
	}
	// Rule bukan perubahan skema: tetap boleh diubah di production.
	if code, _ := e.do("PATCH", "/api/admin/collections/users/rules", map[string]any{"rules": map[string]any{"view": "id = @request.auth.id"}}); code != 200 {
		t.Errorf("rules in production: %d", code)
	}

	// Mode lingkungan tidak bisa diubah dari UI.
	if code, _ := e.do("PATCH", "/api/admin/settings/schema", map[string]any{"env": "dev"}); code != 400 {
		t.Errorf("env change: %d", code)
	}
	if code, _ := e.do("PATCH", "/api/admin/settings/schema", map[string]any{"allowSchemaChangesInProduction": "ya"}); code != 400 {
		t.Errorf("bad value: %d", code)
	}
	if code, _ := e.anon("PATCH", "/api/admin/settings/schema", map[string]any{"allowSchemaChangesInProduction": true}); code != 401 {
		t.Errorf("guard: %d", code)
	}

	code, body = e.do("PATCH", "/api/admin/settings/schema", map[string]any{"allowSchemaChangesInProduction": true})
	if code != 200 || body["allowSchemaChanges"] != true || body["changedBy"] != "superuser" {
		t.Fatalf("unlock: %d %v", code, body)
	}
	if code, _ := e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"}); code != 201 {
		t.Fatalf("unlocked create: %d", code)
	}
	if code, body := e.do("PATCH", "/api/admin/settings/schema", map[string]any{"allowSchemaChangesInProduction": false}); code != 200 || body["allowSchemaChanges"] != false {
		t.Fatalf("relock: %d %v", code, body)
	}
	if code, _ := e.do("POST", "/api/admin/collections/posts/fields", map[string]any{"name": "title", "type": "text"}); code != 403 {
		t.Errorf("relocked add field: %d", code)
	}

	// Setiap perubahan izin tercatat di _logs; membuka kunci berlevel warn.
	var levels string
	_ = e.pool.QueryRow(ctx, `SELECT string_agg(level, ',' ORDER BY id) FROM _logs WHERE data->>'kind' = 'schema_lock_change'`).Scan(&levels)
	if levels != "warn,info" {
		t.Errorf("audit: %q", levels)
	}

	// Di dev, skema selalu bisa diubah walau setting production mati.
	e.svc.Env = "dev"
	if code, body := e.do("GET", "/api/admin/settings/schema", nil); code != 200 || body["allowSchemaChanges"] != true {
		t.Errorf("dev: %d %v", code, body)
	}
}
