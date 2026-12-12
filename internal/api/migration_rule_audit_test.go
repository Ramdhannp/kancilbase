package api_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// Rule yang berubah lewat file migrasi yang dijalankan dari admin muncul di riwayat rule seperti
// perubahan lewat UI: dengan nama file sumbernya, mode server, dan pelakunya; tidak dihitung
// sebagai "belum masuk file migrasi".
func TestRunMigrationRuleChangesAppearInHistory(t *testing.T) {
	e := newEnv(t)
	e.svc.Env = "production"
	dir := t.TempDir()
	e.api.MigrationsDir = dir
	pos := func(s string) *string { return &s }
	f := migrate.NewFile(schema.CreateTableSQL("notes", schema.DefaultFields("base")), []migrate.MetaChange{{
		Collection: "notes", ID: "6f1c2a3e-0000-4000-8000-0000000000cc", Op: migrate.OpCreate,
		After: &migrate.CollectionState{Name: "notes", Type: "base", Fields: schema.DefaultFields("base"), Rules: &schema.Rules{List: pos("@public")}},
	}})
	if err := os.WriteFile(filepath.Join(dir, "0001_notes.sql"), []byte(f.Render()), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, body := e.do("POST", "/api/admin/migrations/run", nil); code != 200 {
		t.Fatalf("run: %d %v", code, body)
	}

	code, body := e.do("GET", "/api/admin/collections/notes/rules/history", nil)
	items, _ := body["items"].([]any)
	if code != 200 || len(items) != 1 {
		t.Fatalf("history: %d %v", code, body)
	}
	it := items[0].(map[string]any)
	if it["op"] != "list" || it["before"] != nil || it["after"] != "@public" || it["actor"] != "migrasi 0001_notes.sql" ||
		it["env"] != "production" || it["recordedIn"] != "0001_notes.sql" {
		t.Errorf("entry: %v", it)
	}
	// Sudah ada di file migrasi, jadi tidak muncul sebagai perubahan yang perlu di-snapshot.
	code, body = e.do("GET", "/api/admin/rules/history?env=production&unrecorded=true", nil)
	if n := len(body["items"].([]any)); code != 200 || n != 0 {
		t.Errorf("unrecorded: %d %v", code, body)
	}
	if code, body = e.do("GET", "/api/admin/rules/history?env=production", nil); code != 200 || len(body["items"].([]any)) != 1 {
		t.Errorf("by env: %d %v", code, body)
	}
}
