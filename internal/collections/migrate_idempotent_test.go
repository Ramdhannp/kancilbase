package collections_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func freshDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(context.Background(), pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	return pool
}

// snapshot: _collections tanpa timestamp, untuk membandingkan dua database. id users
// dibuat acak oleh migrasi sistem di tiap database, jadi tidak dibandingkan.
func snapshot(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var out []byte
	err := pool.QueryRow(context.Background(), `
		SELECT coalesce(jsonb_agg(jsonb_build_object('id', CASE WHEN name = 'users' THEN NULL ELSE id END, 'name', name, 'type', type, 'fields', fields, 'rules', rules, 'indexes', indexes) ORDER BY name), '[]')
		FROM _collections`).Scan(&out)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	_ = json.Unmarshal(out, &v)
	b, _ := json.Marshal(v)
	return string(b)
}

func userMigrations(t *testing.T, dir string) []migrate.Migration {
	t.Helper()
	migs, err := migrate.FromFS(os.DirFS(dir), ".", "")
	if err != nil {
		t.Fatal(err)
	}
	return migs
}

func TestMigrationsIdempotent(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "migrations")

	// Dev: perubahan lewat service menghasilkan file.
	dev := freshDB(t)
	svc := &collections.Service{Pool: dev, AllowSchemaChanges: true, Migrations: &migrate.Generator{Dir: dir}}
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(svc.Create(ctx, "categories", "base", false))
	must(svc.AddField(ctx, "categories", schema.Field{Name: "name", Type: "text", Required: true}, false))
	must(svc.Create(ctx, "posts", "base", false))
	must(svc.AddField(ctx, "posts", schema.Field{Name: "title", Type: "text"}, false))
	must(svc.AddField(ctx, "posts", schema.Field{Name: "category", Type: "relation", RelationTo: "categories"}, false))
	must(svc.AddField(ctx, "posts", schema.Field{Name: "tmp", Type: "number"}, false))
	must(svc.DeleteField(ctx, "posts", "tmp", false))
	pub := "@public"
	if _, _, err := svc.UpdateRules(ctx, "posts", schema.Rules{List: &pub, View: &pub}, collections.Actor{}, false); err != nil {
		t.Fatal(err)
	}
	must(svc.Rename(ctx, "categories", "topics", false))
	// Collection bawaan users (id berbeda di tiap database) tetap bisa dimigrasikan.
	must(svc.AddField(ctx, "users", schema.Field{Name: "bio", Type: "text"}, false))
	migs := userMigrations(t, dir)
	if len(migs) != 10 {
		t.Fatalf("files: %d", len(migs))
	}

	// 1. Database yang membuat file tidak menjalankannya lagi.
	ran, err := migrate.Up(ctx, dev, migs)
	if err != nil || len(ran) != 0 {
		t.Fatalf("dev re-run: %v %v", ran, err)
	}

	// 2. Database baru: semua file berjalan dan hasilnya sama persis dengan dev.
	prod := freshDB(t)
	ran, err = migrate.Up(ctx, prod, migs)
	if err != nil || len(ran) != len(migs) {
		t.Fatalf("fresh run: %d %v", len(ran), err)
	}
	if a, b := snapshot(t, dev), snapshot(t, prod); a != b {
		t.Fatalf("_collections differ:\ndev  %s\nprod %s", a, b)
	}
	var cols []string
	rows, _ := prod.Query(ctx, `SELECT column_name FROM information_schema.columns WHERE table_name = 'posts' ORDER BY column_name`)
	for rows.Next() {
		var c string
		_ = rows.Scan(&c)
		cols = append(cols, c)
	}
	rows.Close()
	if got, _ := json.Marshal(cols); string(got) != `["category","created_at","id","title","updated_at"]` {
		t.Errorf("posts columns: %s", got)
	}
	// Collection hasil migrasi bisa dipakai service di database baru.
	prodSvc := &collections.Service{Pool: prod}
	if c, err := prodSvc.Get(ctx, "topics"); err != nil || c.Rules.List != nil {
		t.Errorf("topics: %v %+v", err, c)
	}

	// 3. Menjalankan ulang tidak mengubah apa pun.
	before := snapshot(t, prod)
	if ran, err := migrate.Up(ctx, prod, migs); err != nil || len(ran) != 0 {
		t.Fatalf("re-run: %v %v", ran, err)
	}
	if snapshot(t, prod) != before {
		t.Fatal("re-run changed _collections")
	}

	// 4. Beberapa instance bersamaan: setiap file berjalan tepat sekali.
	multi := freshDB(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	total := 0
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := migrate.Up(ctx, multi, migs)
			if err != nil {
				t.Errorf("concurrent: %v", err)
			}
			mu.Lock()
			total += len(r)
			mu.Unlock()
		}()
	}
	wg.Wait()
	if total != len(migs) {
		t.Fatalf("concurrent runs applied %d files, want %d", total, len(migs))
	}
	var recorded int
	_ = multi.QueryRow(ctx, `SELECT count(*) FROM _migrations WHERE file NOT LIKE 'system/%'`).Scan(&recorded)
	if recorded != len(migs) {
		t.Fatalf("_migrations rows: %d", recorded)
	}

	// 5. File gagal di tengah: di-rollback utuh, file sebelumnya tetap; setelah diperbaiki lanjut.
	partial := freshDB(t)
	broken := append([]migrate.Migration{}, migs...)
	broken[3] = migrate.Migration{Name: migs[3].Name, SQL: migs[3].SQL + "\nSELECT * FROM tabel_tidak_ada;"}
	ran, err = migrate.Up(ctx, partial, broken)
	if err == nil || len(ran) != 3 {
		t.Fatalf("broken run: %v %v", ran, err)
	}
	var hasTitle bool
	_ = partial.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='posts' AND column_name='title')`).Scan(&hasTitle)
	if hasTitle {
		t.Fatal("failed file left DDL behind")
	}
	if ran, err = migrate.Up(ctx, partial, migs); err != nil || len(ran) != len(migs)-3 {
		t.Fatalf("resume: %d %v", len(ran), err)
	}
	if snapshot(t, partial) != snapshot(t, dev) {
		t.Fatal("resumed database differs from dev")
	}

	// 6. File yang sudah dijalankan lalu diubah → ditolak.
	edited := append([]migrate.Migration{}, migs...)
	edited[0] = migrate.Migration{Name: migs[0].Name, SQL: migs[0].SQL + "\n-- diubah"}
	if _, err := migrate.Up(ctx, prod, edited); !errors.Is(err, migrate.ErrChecksumMismatch) {
		t.Fatalf("checksum: %v", err)
	}
}
