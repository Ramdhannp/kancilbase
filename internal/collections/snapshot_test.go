package collections_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func TestSnapshotCatchesUpUnrecordedChanges(t *testing.T) {
	ctx := context.Background()
	dev, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, dev, migrate.System()); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "migrations")
	gen := &migrate.Generator{Dir: dir}
	svc := &collections.Service{Pool: dev, AllowSchemaChanges: true, Migrations: gen}

	if _, err := (&collections.Service{Pool: dev}).Snapshot(ctx, true); !errors.Is(err, collections.ErrMigrationFilesDisabled) {
		t.Fatalf("disabled: %v", err)
	}
	if res, err := svc.Snapshot(ctx, true); err != nil || !res.Empty {
		t.Fatalf("empty: %+v %v", res, err)
	}

	if _, err := svc.Create(ctx, "posts", "base", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddField(ctx, "posts", schema.Field{Name: "title", Type: "text"}, false); err != nil {
		t.Fatal(err)
	}
	// Perubahan yang tidak tertulis sebagai file: generator dimatikan sementara.
	svc.Migrations = nil
	if _, err := svc.Create(ctx, "tags", "base", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddField(ctx, "posts", schema.Field{Name: "views", Type: "number"}, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.UpdateRules(ctx, "posts", schema.Rules{List: ptr("@public")}, collections.Actor{}, false); err != nil {
		t.Fatal(err)
	}
	svc.Migrations = gen
	files, _ := os.ReadDir(dir)
	before := len(files)

	res, err := svc.Snapshot(ctx, true)
	if err != nil || res.Empty || res.Destructive {
		t.Fatalf("dry run: %+v %v", res, err)
	}
	sql := strings.Join(res.SQL, "\n")
	if !strings.Contains(sql, `CREATE TABLE "tags"`) || !strings.Contains(sql, `ADD COLUMN "views"`) || strings.Contains(sql, `"title"`) {
		t.Errorf("snapshot sql:\n%s", sql)
	}
	if len(res.Changes) != 2 || !strings.Contains(res.Content, `"list":"@public"`) {
		t.Errorf("changes: %+v\n%s", res.Changes, res.Content)
	}
	if files, _ := os.ReadDir(dir); len(files) != before {
		t.Fatal("dry run wrote a file")
	}

	res, err = svc.Snapshot(ctx, false)
	if err != nil || res.Migration == "" {
		t.Fatalf("write: %+v %v", res, err)
	}
	// Sudah tercatat di database ini: tidak dijalankan ulang, snapshot berikutnya kosong.
	migs, _ := migrate.FromFS(os.DirFS(dir), ".", "")
	if ran, err := migrate.Up(ctx, dev, migs); err != nil || len(ran) != 0 {
		t.Fatalf("dev re-run: %v %v", ran, err)
	}
	if res, _ := svc.Snapshot(ctx, true); !res.Empty {
		t.Fatalf("second snapshot not empty: %+v", res)
	}

	// Database lain mendapat skema yang sama dari file-file itu.
	prod, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, prod, migrate.System()); err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Up(ctx, prod, migs); err != nil {
		t.Fatalf("prod: %v", err)
	}
	var cols string
	_ = prod.QueryRow(ctx, `SELECT string_agg(column_name, ',' ORDER BY column_name) FROM information_schema.columns WHERE table_name = 'posts'`).Scan(&cols)
	if cols != "created_at,id,title,updated_at,views" {
		t.Errorf("prod posts columns: %s", cols)
	}
	var list *string
	_ = prod.QueryRow(ctx, `SELECT rules->>'list' FROM _collections WHERE name = 'posts'`).Scan(&list)
	if list == nil || *list != "@public" {
		t.Errorf("prod rule: %v", list)
	}
	var tags bool
	_ = prod.QueryRow(ctx, `SELECT to_regclass('tags') IS NOT NULL`).Scan(&tags)
	if !tags {
		t.Error("tags table missing in prod")
	}
}

func ptr(s string) *string { return &s }

func TestBuiltinBaselineMatchesSystemMigrations(t *testing.T) {
	ctx := context.Background()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	svc := &collections.Service{Pool: pool, AllowSchemaChanges: true, Migrations: &migrate.Generator{Dir: t.TempDir()}}
	// Database baru tanpa file migrasi: tidak ada selisih (users bawaan sudah di baseline).
	res, err := svc.Snapshot(ctx, true)
	if err != nil || !res.Empty {
		t.Fatalf("fresh database must match builtin baseline: %+v %v", res, err)
	}
	// Perubahan pada users bawaan tertangkap.
	svc.Migrations = nil
	gen := &migrate.Generator{Dir: t.TempDir()}
	if _, err := svc.AddField(ctx, "users", schema.Field{Name: "avatar", Type: "text"}, false); err != nil {
		t.Fatal(err)
	}
	svc.Migrations = gen
	res, err = svc.Snapshot(ctx, true)
	if err != nil || len(res.Changes) != 1 || res.Changes[0].Op != migrate.OpUpdate || !strings.Contains(strings.Join(res.SQL, ";"), `ADD COLUMN "avatar"`) {
		t.Fatalf("users drift: %+v %v", res, err)
	}
}

func TestSnapshotMarksProductionRuleChangesRecorded(t *testing.T) {
	ctx := context.Background()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	svc := &collections.Service{Pool: pool, Env: collections.EnvProduction}
	_, changes, err := svc.UpdateRules(ctx, "users", schema.Rules{View: ptr("@public")}, collections.Actor{Display: "ops", Reason: "darurat"}, false)
	if err != nil || len(changes) != 1 || changes[0].RecordedIn != "" || changes[0].Env != "production" {
		t.Fatalf("update: %+v %v", changes, err)
	}
	if items, _ := svc.RuleAudit(ctx, collections.RuleAuditQuery{Unrecorded: true}); len(items) != 1 {
		t.Fatalf("unrecorded: %+v", items)
	}
	// Di mesin dev, snapshot menyusulkan perubahan itu ke file dan menandai log-nya.
	svc.Migrations = &migrate.Generator{Dir: t.TempDir()}
	res, err := svc.Snapshot(ctx, false)
	if err != nil || res.Empty {
		t.Fatalf("snapshot: %+v %v", res, err)
	}
	items, _ := svc.RuleAudit(ctx, collections.RuleAuditQuery{})
	if len(items) != 1 || items[0].RecordedIn != res.File || items[0].Reason != "darurat" {
		t.Errorf("recorded: %+v", items)
	}
	if items, _ := svc.RuleAudit(ctx, collections.RuleAuditQuery{Unrecorded: true}); len(items) != 0 {
		t.Errorf("still unrecorded: %+v", items)
	}
}
