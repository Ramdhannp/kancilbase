package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

// Skenario PRD V01-16: rule diubah langsung di production → `kancil migrate snapshot` (dijalankan
// dengan KANCIL_ENV=production, folder migrasi belum ada) menulis satu file migrasi berisi DDL dan
// metadata yang belum tercatat; perubahan rule ditandai sudah masuk file; snapshot berikutnya kosong;
// database lain yang menjalankan file itu mendapat skema dan rule yang sama.
func TestMigrateSnapshotFromProductionEndToEnd(t *testing.T) {
	ctx := context.Background()
	pool, dsn := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	// Skema dibuat saat dev (tanpa file migrasi), rule diubah kemudian di production.
	dev := &collections.Service{Pool: pool, Env: collections.EnvDev}
	if _, err := dev.Create(ctx, "posts", "base", false); err != nil {
		t.Fatal(err)
	}
	if _, err := dev.AddField(ctx, "posts", schema.Field{Name: "title", Type: "text"}, false); err != nil {
		t.Fatal(err)
	}
	prod := &collections.Service{Pool: pool, Env: collections.EnvProduction}
	list := "@public"
	if _, _, err := prod.UpdateRules(ctx, "posts", schema.Rules{List: &list}, collections.Actor{Display: "ops", Reason: "hotfix"}, false); err != nil {
		t.Fatal(err)
	}

	wd := t.TempDir()
	dir := filepath.Join(wd, "migrations")
	env := map[string]string{"DATABASE_URL": dsn, "_WD": wd, "KANCIL_ENV": "production"}

	// Folder belum ada; --dry-run hanya menampilkan isi file dan tidak menulis apa pun.
	r := run(t, env, "", "migrate", "snapshot", "--dry-run")
	if r.code != 0 || !strings.Contains(r.stdout, `CREATE TABLE "posts"`) || !strings.Contains(r.stdout, `"list":"@public"`) {
		t.Fatalf("dry run: %+v", r)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("dry run created the migrations folder")
	}

	r = run(t, env, "", "migrate", "snapshot")
	if r.code != 0 || !strings.Contains(r.stdout, "✓ "+dir) || !strings.Contains(r.stdout, "perubahan metadata") || !strings.Contains(r.stdout, "Commit file ini") || strings.Contains(r.stdout, "destruktif") {
		t.Fatalf("snapshot: %+v", r)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.sql"))
	if len(files) != 1 {
		t.Fatalf("files: %v", files)
	}
	content, _ := os.ReadFile(files[0])
	if !strings.Contains(string(content), `CREATE TABLE "posts"`) || !strings.Contains(string(content), `"list":"@public"`) || !strings.Contains(string(content), "-- kancil:metadata") {
		t.Errorf("file content:\n%s", content)
	}
	name := filepath.Base(files[0])

	// Perubahan rule production kini tercatat masuk file ini; file dianggap sudah dijalankan di database ini.
	var recorded string
	if err := pool.QueryRow(ctx, `SELECT recorded_in FROM _rule_changes WHERE collection = 'posts' AND op = 'list'`).Scan(&recorded); err != nil || recorded != name {
		t.Errorf("recorded_in = %q (%v), want %s", recorded, err, name)
	}
	if r := run(t, env, "", "migrate", "status"); r.code != 0 || !strings.Contains(r.stdout, name) || !strings.Contains(r.stdout, "0 tertunda") {
		t.Errorf("status: %+v", r)
	}
	if r := run(t, env, "", "migrate", "snapshot"); r.code != 0 || !strings.Contains(r.stdout, "tidak ada yang ditulis") {
		t.Errorf("second snapshot: %+v", r)
	}
	if r := run(t, env, "", "migrate", "up"); r.code != 0 || !strings.Contains(r.stdout, "Tidak ada migrasi baru") {
		t.Errorf("up on source db: %+v", r)
	}

	// Database lain: file yang sama menghasilkan skema dan rule yang sama.
	other, otherDSN := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, other, migrate.System()); err != nil {
		t.Fatal(err)
	}
	env2 := map[string]string{"DATABASE_URL": otherDSN, "_WD": wd, "KANCIL_ENV": "production"}
	if r := run(t, env2, "", "migrate", "up"); r.code != 0 || !strings.Contains(r.stdout, name) {
		t.Fatalf("up on other db: %+v", r)
	}
	var cols, rule string
	_ = other.QueryRow(ctx, `SELECT string_agg(column_name, ',' ORDER BY column_name) FROM information_schema.columns WHERE table_name = 'posts'`).Scan(&cols)
	_ = other.QueryRow(ctx, `SELECT coalesce(rules->>'list', '') FROM _collections WHERE name = 'posts'`).Scan(&rule)
	if cols != "created_at,id,title,updated_at" || rule != "@public" {
		t.Errorf("other db: cols=%s rule=%q", cols, rule)
	}
	if r := run(t, env2, "", "migrate", "snapshot"); r.code != 0 || !strings.Contains(r.stdout, "tidak ada yang ditulis") {
		t.Errorf("snapshot on other db should be empty: %+v", r)
	}
}
