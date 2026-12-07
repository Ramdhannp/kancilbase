package collections_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func TestExportProductionRulesToMigrationFile(t *testing.T) {
	ctx := context.Background()
	devDB, _ := testutil.NewDB(t)
	prodDB, _ := testutil.NewDB(t)
	for _, p := range []*collections.Service{{Pool: devDB}, {Pool: prodDB}} {
		if _, err := migrate.Up(ctx, p.Pool, migrate.System()); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(t.TempDir(), "migrations")
	dev := &collections.Service{Pool: devDB, Env: collections.EnvDev, Migrations: &migrate.Generator{Dir: dir}}
	prod := &collections.Service{Pool: prodDB, Env: collections.EnvProduction}
	read := func() []migrate.Migration {
		migs, _ := migrate.FromFS(os.DirFS(dir), ".", "")
		return migs
	}
	if _, err := dev.Create(ctx, "posts", "base", false); err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.UpChecked(ctx, prodDB, read(), migrate.UpOptions{}); err != nil {
		t.Fatal(err)
	}

	// Production tidak menulis file, tetapi bisa mengekspor.
	if _, err := prod.Export(ctx, dir, collections.ExportWrite); err == nil {
		t.Fatal("write mode must be refused in production")
	}
	if _, err := prod.Export(ctx, dir, "zip"); err == nil {
		t.Fatal("unknown mode")
	}
	if res, err := prod.Export(ctx, dir, collections.ExportPreview); err != nil || !res.Empty {
		t.Fatalf("nothing to export: %+v %v", res, err)
	}

	if _, _, err := prod.UpdateRules(ctx, "posts", schema.Rules{List: ptr("@public")}, collections.Actor{Display: "ops"}, false); err != nil {
		t.Fatal(err)
	}
	res, err := prod.Export(ctx, dir, collections.ExportDownload)
	if err != nil || res.Empty || res.Content == "" || res.Migration != "" || len(res.SQL) != 0 {
		t.Fatalf("download: %+v %v", res, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("download must not write into the folder: %v", entries)
	}
	if items, _ := prod.RuleAudit(ctx, collections.RuleAuditQuery{Unrecorded: true}); len(items) != 0 {
		t.Errorf("exported changes still unrecorded: %+v", items)
	}

	// File di-commit ke repositori lalu di-deploy: dilewati di production, dijalankan di dev.
	if err := os.WriteFile(filepath.Join(dir, res.File), []byte(res.Content), 0o644); err != nil {
		t.Fatal(err)
	}
	if ran, err := migrate.UpChecked(ctx, prodDB, read(), migrate.UpOptions{}); err != nil || len(ran) != 0 {
		t.Fatalf("prod redeploy: %v %v", ran, err)
	}
	if ran, err := migrate.UpChecked(ctx, devDB, read(), migrate.UpOptions{}); err != nil || len(ran) != 1 {
		t.Fatalf("dev pull: %v %v", ran, err)
	}
	var list *string
	_ = devDB.QueryRow(ctx, `SELECT rules->>'list' FROM _collections WHERE name = 'posts'`).Scan(&list)
	if list == nil || *list != "@public" {
		t.Errorf("dev rule: %v", list)
	}
	if items, _ := prod.RuleDrift(ctx, read()); len(items) != 0 {
		t.Errorf("drift after export: %+v", items)
	}
}
