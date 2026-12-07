package collections_test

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

func TestSchemaChangesWriteMigrations(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "migrations")
	svc := &collections.Service{Pool: pool, AllowSchemaChanges: true, Migrations: &migrate.Generator{Dir: dir}}

	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	res, err := svc.Create(ctx, "posts", "base", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(res.Migration, "_create_posts.sql") {
		t.Fatalf("create migration: %q", res.Migration)
	}
	body := read(res.Migration)
	if !strings.Contains(body, `CREATE TABLE "posts"`) || !strings.Contains(body, `"op":"create"`) || !strings.Contains(body, "-- destructive: false") {
		t.Errorf("create file:\n%s", body)
	}

	// Dry run tidak menulis file.
	if r, _ := svc.AddField(ctx, "posts", schema.Field{Name: "x", Type: "text"}, true); r.Migration != "" {
		t.Error("dry run wrote a migration")
	}
	res, err = svc.AddField(ctx, "posts", schema.Field{Name: "views", Type: "number"}, false)
	if err != nil {
		t.Fatal(err)
	}
	body = read(res.Migration)
	if !strings.Contains(body, `ADD COLUMN "views"`) || !strings.Contains(body, "fields +views") || !strings.HasSuffix(res.Migration, "_posts_fields.sql") {
		t.Errorf("add field file %s:\n%s", res.Migration, body)
	}

	res, _ = svc.DeleteField(ctx, "posts", "views", false)
	if body = read(res.Migration); !strings.Contains(body, "-- destructive: true") || !strings.Contains(body, "DROP COLUMN") {
		t.Errorf("delete field file:\n%s", body)
	}

	pub := "@public"
	_, _, path, err := svc.UpdateRulesWithMigration(ctx, "posts", schema.Rules{List: &pub}, collections.Actor{}, false)
	if err != nil || !strings.HasSuffix(path, "_posts_rules.sql") {
		t.Fatalf("rules migration: %q %v", path, err)
	}
	if body = read(path); !strings.Contains(body, `"rules":{"list":"@public"`) || strings.Contains(body, "CREATE") {
		t.Errorf("rules file:\n%s", body)
	}

	res, _ = svc.Rename(ctx, "posts", "articles", false)
	if !strings.HasSuffix(res.Migration, "_rename_posts_articles.sql") {
		t.Errorf("rename: %s", res.Migration)
	}
	res, _ = svc.Delete(ctx, "articles", false)
	if body = read(res.Migration); !strings.Contains(body, "DROP TABLE") || !strings.Contains(body, `"op":"delete"`) {
		t.Errorf("delete file:\n%s", body)
	}

	entries, _ := os.ReadDir(dir)
	if len(entries) != 6 {
		t.Errorf("expected 6 migration files, got %d", len(entries))
	}
	// Urutan nama file = urutan kejadian.
	migs, _ := migrate.FromFS(os.DirFS(dir), ".", "")
	order := []string{"create_posts", "posts_fields", "posts_fields", "posts_rules", "rename_posts_articles", "delete_articles"}
	for i, m := range migs {
		if !strings.Contains(m.Name, order[i]) {
			t.Errorf("file %d = %s, want *%s*", i, m.Name, order[i])
		}
	}

	// Gagal menulis file: perubahan tetap tersimpan, ada peringatan.
	blocker := filepath.Join(t.TempDir(), "bukan-folder")
	_ = os.WriteFile(blocker, []byte("x"), 0o644)
	svc.Migrations = &migrate.Generator{Dir: blocker}
	res, err = svc.Create(ctx, "notes", "base", false)
	if err != nil || res.Migration != "" || len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "migrate snapshot") {
		t.Errorf("write failure: %v %+v", err, res)
	}
	if _, err := svc.Get(ctx, "notes"); err != nil {
		t.Errorf("collection should exist despite file failure: %v", err)
	}
}
