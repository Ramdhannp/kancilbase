package collections_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMigrationPreview(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "migrations")
	dev := freshDB(t)
	svc := &collections.Service{Pool: dev, AllowSchemaChanges: true, Migrations: &migrate.Generator{Dir: dir}}
	if _, err := svc.Create(ctx, "posts", "base", false); err != nil {
		t.Fatal(err)
	}
	for _, f := range []schema.Field{{Name: "title", Type: "text"}, {Name: "views", Type: "number"}} {
		if _, err := svc.AddField(ctx, "posts", f, false); err != nil {
			t.Fatal(err)
		}
	}
	migs := userMigrations(t, dir) // create, +title, +views

	// Production sudah menjalankan dua file pertama dan punya data.
	prod := freshDB(t)
	if _, err := migrate.Up(ctx, prod, migs[:2]); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		mustExec(t, prod, ctx, `INSERT INTO posts (title) VALUES ('x')`)
	}
	// Dev lanjut: hapus views (destruktif) dan ubah rule.
	if _, err := svc.DeleteField(ctx, "posts", "views", false); err != nil {
		t.Fatal(err)
	}
	pub := "@public"
	if _, _, err := svc.UpdateRules(ctx, "posts", schema.Rules{List: &pub}, collections.Actor{}, false); err != nil {
		t.Fatal(err)
	}
	migs = userMigrations(t, dir)

	// Isi views di prod setelah file ke-3 diterapkan nanti: simulasikan dengan menerapkan dulu.
	if _, err := migrate.Up(ctx, prod, migs[:3]); err != nil {
		t.Fatal(err)
	}
	mustExec(t, prod, ctx, `UPDATE posts SET views = 1 WHERE ctid IN (SELECT ctid FROM posts LIMIT 2)`)
	// Rule di prod diubah langsung → konflik rule (hanya peringatan).
	mustExec(t, prod, ctx, `UPDATE _collections SET rules = jsonb_set(rules, '{view}', '"@public"') WHERE name = 'posts'`)

	before := snapshot(t, prod)
	rep, err := migrate.Preview(ctx, prod, migs)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot(t, prod) != before {
		t.Fatal("preview changed the database")
	}
	var cols int
	if err := prod.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name='posts' AND column_name='views'`).Scan(&cols); err != nil {
		t.Fatal(err)
	}
	if cols != 1 {
		t.Fatal("preview dropped the column")
	}
	if len(rep.Files) != 2 {
		t.Fatalf("pending files: %+v", rep.Files)
	}
	drop := rep.Files[0]
	if drop.DryRun != "ok" || !drop.Destructive {
		t.Errorf("drop file: %+v", drop)
	}
	var dropImpact *migrate.Impact
	for i, im := range drop.Impacts {
		if im.Kind == "drop_column" {
			dropImpact = &drop.Impacts[i]
		}
	}
	if dropImpact == nil || dropImpact.Rows == nil || *dropImpact.Rows != 2 || dropImpact.Severity != migrate.SeverityDanger {
		t.Errorf("drop impact: %+v", dropImpact)
	}
	rules := rep.Files[1]
	foundRule, foundConflict := false, false
	for _, im := range rules.Impacts {
		if im.Kind == "rule" && im.Column == "list" && strings.Contains(im.Detail, "@public") {
			foundRule = true
		}
	}
	for _, c := range rules.Conflicts {
		if strings.HasPrefix(c.Key, "rules.") && c.Severity == migrate.SeverityWarn && c.Incoming != nil {
			foundConflict = true
		}
	}
	if !foundRule || !foundConflict {
		t.Errorf("rules file: %+v", rules)
	}
	if rep.Blocked {
		t.Errorf("rule conflicts alone must not block: %+v", rep)
	}

	// File yang akan gagal: NOT NULL tanpa default pada tabel berisi.
	bad := migrate.Migration{Name: "9999999999_bad.sql", SQL: `ALTER TABLE "posts" ADD COLUMN "slug" text NOT NULL;`}
	after := migrate.Migration{Name: "9999999999_z_after.sql", SQL: `SELECT 1;`}
	rep, _ = migrate.Preview(ctx, prod, append(append([]migrate.Migration{}, migs...), bad, after))
	last := rep.Files[len(rep.Files)-2]
	if last.DryRun != "failed" || last.Error == "" || last.Impacts[0].Severity != migrate.SeverityDanger || !rep.Blocked {
		t.Errorf("failing file: %+v", last)
	}
	if rep.Files[len(rep.Files)-1].DryRun != "skipped" {
		t.Errorf("file after failure should be skipped: %+v", rep.Files[len(rep.Files)-1])
	}

	// File lama yang diubah → drift, memblokir.
	edited := append([]migrate.Migration{}, migs...)
	edited[0].SQL += "\n-- ubah"
	rep, _ = migrate.Preview(ctx, prod, edited)
	if rep.Files[0].Status != "drift" || !rep.Blocked {
		t.Errorf("drift: %+v", rep.Files[0])
	}

	// Konflik non-rule: fields di prod berbeda dari "before" file → danger.
	mustExec(t, prod, ctx, `UPDATE _collections SET fields = fields || '[{"name":"liar","type":"text"}]'::jsonb WHERE name = 'posts'`)
	rep, _ = migrate.Preview(ctx, prod, migs)
	if !rep.Blocked {
		t.Errorf("fields conflict should block: %+v", rep.Files)
	}
}

// mustExec menjalankan SQL penyiapan tes dan menggagalkan tes bila galat.
func mustExec(t *testing.T, pool *pgxpool.Pool, ctx context.Context, sql string) {
	t.Helper()
	if _, err := pool.Exec(ctx, sql); err != nil {
		t.Fatal(err)
	}
}
