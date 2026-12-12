package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/config"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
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

func TestSchemaSettingsCustomMigrationsDir(t *testing.T) {
	e := newEnv(t)
	code, body := e.do("GET", "/api/admin/settings/schema", nil)
	if code != 200 || body["env"] != "dev" || body["migrationsDirSource"] != "default" || body["writeMigrationFiles"] != false {
		t.Fatalf("default: %d %v", code, body)
	}

	dir := filepath.Join(t.TempDir(), "db", "migrations")
	cfg, err := config.Load(config.Flags{MigrationsDir: dir}, nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e.api.Config = &cfg
	e.svc.Migrations = cfg.Generator()
	code, body = e.do("GET", "/api/admin/settings/schema", nil)
	if code != 200 || body["migrationsDir"] != dir || body["migrationsDirSource"] != "flag" || body["migrationsDirExists"] != false || body["writeMigrationFiles"] != true {
		t.Fatalf("custom: %d %v", code, body)
	}

	// Perubahan skema menulis file ke folder kustom, dan pratinjau membacanya dari sana.
	if code, _ := e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"}); code != 201 {
		t.Fatalf("create: %d", code)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("migration file in custom dir: %v", entries)
	}
	if _, body := e.do("GET", "/api/admin/settings/schema", nil); body["migrationFiles"].(float64) != 1 || body["migrationsDirExists"] != true {
		t.Errorf("after write: %v", body)
	}
	if code, body := e.do("GET", "/api/admin/migrations/preview", nil); code != 200 || len(body["files"].([]any)) != 0 {
		t.Errorf("file written by dev change is already applied: %d %v", code, body)
	}
	if code, _ := e.anon("GET", "/api/admin/settings/schema", nil); code != 401 {
		t.Errorf("guard: %d", code)
	}
}

func TestSchemaChangeWaitsForMigrationLock(t *testing.T) {
	e := newEnv(t)
	e.svc.LockTimeout = 150 * time.Millisecond
	ctx := context.Background()
	holder, err := e.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrate.LockKey); err != nil {
		t.Fatal(err)
	}
	if code, body := e.do("GET", "/api/admin/migrations/lock", nil); code != 200 || body["locked"] != true {
		t.Fatalf("lock status: %d %v", code, body)
	}

	code, body := e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"})
	data, _ := body["data"].(map[string]any)
	if code != 409 || data["code"] != "migration_locked" || data["holder"] == nil || e.tableExists("posts") {
		t.Fatalf("locked create: %d %v", code, body)
	}
	if code, body := e.do("PATCH", "/api/admin/collections/users/rules", map[string]any{"rules": map[string]any{"list": "@public"}}); code != 409 {
		t.Fatalf("locked rule update: %d %v", code, body)
	}
	// Dry run tidak butuh lock migrasi untuk rule.
	if code, _ := e.do("PATCH", "/api/admin/collections/users/rules?dryRun=true", map[string]any{"rules": map[string]any{"list": "@public"}}); code != 200 {
		t.Errorf("dry run rule update: %d", code)
	}

	if _, err := holder.Exec(ctx, `SELECT pg_advisory_unlock($1)`, migrate.LockKey); err != nil {
		t.Fatal(err)
	}
	if code, _ := e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"}); code != 201 {
		t.Fatalf("after unlock: %d", code)
	}
	if code, body := e.do("GET", "/api/admin/migrations/lock", nil); code != 200 || body["locked"] != false {
		t.Errorf("free: %d %v", code, body)
	}
}

func TestSnapshotEndpoint(t *testing.T) {
	e := newEnv(t)
	if code, _ := e.do("POST", "/api/admin/migrations/snapshot?dryRun=true", nil); code != 403 {
		t.Errorf("disabled: %d", code)
	}
	e.svc.Migrations = &migrate.Generator{Dir: t.TempDir()}
	code, body := e.do("POST", "/api/admin/migrations/snapshot?dryRun=true", nil)
	if code != 200 || body["empty"] != true {
		t.Fatalf("empty: %d %v", code, body)
	}
	if code, _ := e.anon("POST", "/api/admin/migrations/snapshot", nil); code != 401 {
		t.Errorf("guard: %d", code)
	}
}

func TestRuleDriftEndpoint(t *testing.T) {
	e := newEnv(t)
	e.api.MigrationsDir = t.TempDir()
	code, body := e.do("GET", "/api/admin/migrations/rule-drift", nil)
	if code != 200 || len(body["items"].([]any)) != 0 {
		t.Fatalf("no drift: %d %v", code, body)
	}
	// users bawaan masuk baseline: rule yang diubah tanpa file migrasi terdeteksi.
	e.do("PATCH", "/api/admin/collections/users/rules", map[string]any{"rules": map[string]any{"view": "id = @request.auth.id"}})
	code, body = e.do("GET", "/api/admin/migrations/rule-drift", nil)
	items, _ := body["items"].([]any)
	if code != 200 || len(items) != 1 || items[0].(map[string]any)["op"] != "view" || items[0].(map[string]any)["changedBy"] != "superuser" {
		t.Fatalf("drift: %d %v", code, body)
	}
}

func TestStartupReportEndpoint(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	e.api.MigrationsDir = dir
	if err := os.WriteFile(filepath.Join(dir, "0001_x.sql"), []byte("SELECT 1;"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := e.api.RunStartupCheck(context.Background())
	if len(rep.Pending) != 1 || !rep.RuleDriftChecked {
		t.Fatalf("startup: %+v", rep)
	}
	code, body := e.do("GET", "/api/admin/migrations/startup-report", nil)
	if code != 200 || len(body["pending"].([]any)) != 1 || len(body["warnings"].([]any)) != 1 {
		t.Fatalf("report: %d %v", code, body)
	}
	// Rule diubah setelah startup: baru terlihat setelah refresh.
	e.do("PATCH", "/api/admin/collections/users/rules", map[string]any{"rules": map[string]any{"view": "id = @request.auth.id"}})
	if _, body := e.do("GET", "/api/admin/migrations/startup-report", nil); len(body["ruleDrift"].([]any)) != 0 {
		t.Errorf("cached report changed: %v", body)
	}
	if _, body := e.do("GET", "/api/admin/migrations/startup-report?refresh=true", nil); len(body["ruleDrift"].([]any)) != 1 {
		t.Errorf("refresh: %v", body)
	}
}

func TestExportEndpoints(t *testing.T) {
	e := newEnv(t)
	e.svc.Env = "production"
	e.api.MigrationsDir = t.TempDir()
	e.do("PATCH", "/api/admin/collections/users/rules", map[string]any{"rules": map[string]any{"view": "id = @request.auth.id"}})

	code, body := e.do("POST", "/api/admin/migrations/export", nil)
	if code != 200 || body["mode"] != "preview" || body["empty"] != false {
		t.Fatalf("preview: %d %v", code, body)
	}
	if code, _ := e.do("POST", "/api/admin/migrations/export?mode=write", nil); code != 403 {
		t.Errorf("write in production: %d", code)
	}
	if code, _ := e.do("POST", "/api/admin/migrations/export?mode=zip", nil); code != 400 {
		t.Errorf("bad mode: %d", code)
	}
	if code, _ := e.do("POST", "/api/admin/migrations/export?format=xml", nil); code != 400 {
		t.Errorf("bad format: %d", code)
	}

	req, _ := http.NewRequest("POST", e.srv.URL+"/api/admin/migrations/export?mode=download&format=sql", nil)
	req.Header.Set(superuserHeader, "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Disposition"), ".sql") || !strings.Contains(string(b), "-- kancil:metadata") {
		t.Fatalf("sql download: %d %s %s", resp.StatusCode, resp.Header.Get("Content-Disposition"), b)
	}
	// Setelah file di-commit ke folder migrasi, tidak ada lagi yang perlu diekspor.
	name := strings.TrimSuffix(strings.TrimPrefix(resp.Header.Get("Content-Disposition"), `attachment; filename="`), `"`)
	if err := os.WriteFile(filepath.Join(e.api.MigrationsDir, name), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if code, body := e.do("POST", "/api/admin/migrations/export", nil); code != 200 || body["empty"] != true {
		t.Errorf("after download: %d %v", code, body)
	}

	req, _ = http.NewRequest("GET", e.srv.URL+"/api/admin/settings/schema/export", nil)
	req.Header.Set(superuserHeader, "1")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&cfg)
	resp.Body.Close()
	if resp.StatusCode != 200 || cfg["migrationsDir"] == nil || cfg["warnRuleDrift"] != true || cfg["env"] != nil {
		t.Errorf("settings export: %d %v", resp.StatusCode, cfg)
	}
}

// Folder migrasi yang tidak bisa dibaca tidak menggagalkan startup: pemeriksaan tetap jalan
// dan error-nya masuk laporan sebagai peringatan. Setting warnRuleDrift dari Config dihormati.
func TestStartupCheckUnreadableDirAndRuleDriftSetting(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Join(t.TempDir(), "migrations")
	if err := os.WriteFile(dir, []byte("bukan folder"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.api.MigrationsDir = dir
	e.api.Config = &config.Config{WarnRuleDrift: true}
	e.do("PATCH", "/api/admin/collections/users/rules", map[string]any{"rules": map[string]any{"view": "id = @request.auth.id"}})

	rep := e.api.RunStartupCheck(context.Background())
	found := false
	for _, w := range rep.Warnings {
		found = found || strings.Contains(w, "Gagal membaca folder migrasi "+dir)
	}
	if !found || !rep.RuleDriftChecked || len(rep.RuleDrift) != 1 {
		t.Fatalf("folder tak terbaca: %+v", rep)
	}

	e.api.Config = &config.Config{WarnRuleDrift: false}
	rep = e.api.RunStartupCheck(context.Background())
	if rep.RuleDriftChecked || len(rep.RuleDrift) != 0 {
		t.Errorf("warnRuleDrift=false: %+v", rep)
	}
}
