package api_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/hooks"
)

// withHooks memuat file hook ke folder sementara dan memasang runtime-nya di server test.
func withHooks(e *testEnv, files map[string]string) {
	e.t.Helper()
	dir := e.t.TempDir()
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			e.t.Fatal(err)
		}
	}
	store, err := hooks.NewStore(hooks.Options{Dir: dir})
	if err != nil {
		e.t.Fatal(err)
	}
	for _, f := range store.Current().Files {
		if f.Error != nil {
			e.t.Fatalf("hook %s gagal dimuat: %v", f.Path, f.Error)
		}
	}
	store.Executions().SetSink(hooks.LogsSink(e.pool, nil))
	e.api.Hooks = store
	e.api.HookTimeout = time.Second
	e.api.Records.Hooks = &hooks.Runtime{Store: store, Timeout: time.Second}
}

func TestRecordHooksAroundCRUD(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	if _, err := e.pool.Exec(context.Background(), `CREATE TABLE hook_log (msg text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	withHooks(e, map[string]string{
		"posts.js": `
onRecordBeforeCreate((e) => {
  const title = e.record.get("title");
  if (title === "terlarang") {
    $app.db().exec("INSERT INTO hook_log (msg) VALUES ($1)", "sebelum-tolak");
    throw new BadRequestError("Judul tidak boleh dipakai.", { title: "dilarang" });
  }
  e.record.set("title", title.toUpperCase());
  $app.db().exec("INSERT INTO hook_log (msg) VALUES ($1)", "create:" + title);
  e.next();
}, "posts");

onRecordAfterCreate((e) => {
  $app.db().exec("INSERT INTO hook_log (msg) VALUES ($1)", "after:" + e.record.get("title"));
}, "posts");

onRecordBeforeUpdate((e) => {
  if (e.record.get("views") < e.original.get("views")) {
    throw new BadRequestError("Views tidak boleh turun.");
  }
  e.next();
}, "posts");

onRecordBeforeDelete((e) => {
  if (e.record.get("status") === "published") {
    throw new ForbiddenError("Post terbit tidak bisa dihapus.");
  }
  e.next();
}, "posts");

onRecordAfterDelete((e) => {
  $app.db().exec("INSERT INTO hook_log (msg) VALUES ($1)", "deleted:" + e.record.get("title"));
}, "posts");
`,
		"lupa.js": `
onRecordBeforeCreate((e) => { if (e.record.get("title") === "lupa") return; e.next(); });
onRecordBeforeCreate((e) => { if (e.record.get("title") === "rusak") { null.x; } e.next(); });
`,
	})
	logs := func() []string {
		rows, _ := e.pool.Query(context.Background(), `SELECT msg FROM hook_log ORDER BY msg`)
		defer rows.Close()
		var out []string
		for rows.Next() {
			var m string
			_ = rows.Scan(&m)
			out = append(out, m)
		}
		return out
	}

	// Before mengubah field; after melihat hasil yang sudah tersimpan.
	code, rec := e.do("POST", "/api/collections/posts/records", map[string]any{"title": "halo", "status": "draft", "views": 5})
	if code != 200 || rec["title"] != "HALO" {
		t.Fatalf("create: %d %v", code, rec)
	}
	if got := logs(); len(got) != 2 || got[0] != "after:HALO" || got[1] != "create:halo" {
		t.Fatalf("log: %v", got)
	}

	// Error terkontrol → 400 dengan data; tulisan $app.db() di dalam hook ikut di-rollback.
	code, body := e.do("POST", "/api/collections/posts/records", map[string]any{"title": "terlarang"})
	if code != 400 || body["message"] != "Judul tidak boleh dipakai." {
		t.Fatalf("throw: %d %v", code, body)
	}
	if data, _ := body["data"].(map[string]any); data["title"] != "dilarang" {
		t.Fatalf("data: %v", body)
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM posts`).Scan(&n)
	if n != 1 || len(logs()) != 2 {
		t.Fatalf("rollback: posts=%d log=%v", n, logs())
	}

	// Hook yang tidak memanggil e.next() membatalkan operasi; error tak terduga → 500 generik.
	if code, body := e.do("POST", "/api/collections/posts/records", map[string]any{"title": "lupa"}); code != 500 || body["message"] != "Terjadi kesalahan di hook server." {
		t.Fatalf("no next: %d %v", code, body)
	}
	if code, _ := e.do("POST", "/api/collections/posts/records", map[string]any{"title": "rusak"}); code != 500 {
		t.Fatalf("crash: %d", code)
	}

	// Update: original tersedia.
	path := "/api/collections/posts/records/" + rec["id"].(string)
	if code, body := e.do("PATCH", path, map[string]any{"views": 1}); code != 400 {
		t.Fatalf("update guard: %d %v", code, body)
	}
	if code, body := e.do("PATCH", path, map[string]any{"views": 9, "status": "published"}); code != 200 || body["views"].(float64) != 9 {
		t.Fatalf("update: %d %v", code, body)
	}

	// Delete: hook menerima baris yang akan dihapus.
	if code, _ := e.do("DELETE", path, nil); code != 403 {
		t.Fatalf("delete guard: %d", code)
	}
	e.do("PATCH", path, map[string]any{"status": "draft"})
	if code, _ := e.do("DELETE", path, nil); code != 204 && code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if got := logs(); len(got) != 3 || got[2] != "deleted:HALO" {
		t.Fatalf("delete log: %v", got)
	}
}

// Hook before* dan operasi utama satu transaksi: bila rule atau validasi gagal SETELAH hook,
// tulisan $app.db() ikut di-ROLLBACK dan hook after* tidak berjalan.
func TestRecordHooksRollback(t *testing.T) {
	e := newEnv(t)
	alice, bob := seedRead(e)
	if _, err := e.pool.Exec(context.Background(), `CREATE TABLE hook_log (msg text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	e.setRule("posts", "list", "@public")
	e.setRule("posts", "view", "@public")
	e.setRule("posts", "create", `@request.auth.id != "" && owner = @request.auth.id`)
	e.setRule("posts", "update", `owner = @request.auth.id`)
	withHooks(e, map[string]string{
		"tx.js": `
onRecordBeforeCreate((e) => {
  // Error SQL yang ditangkap tidak merusak transaksi (SAVEPOINT per perintah).
  try { $app.db().exec("INSERT INTO tabel_tidak_ada VALUES (1)"); } catch (err) {}
  $app.db().exec("INSERT INTO hook_log (msg) VALUES ($1)", "before-create:" + e.record.get("title"));
  e.next();
}, "posts");
onRecordAfterCreate((e) => {
  $app.db().exec("INSERT INTO hook_log (msg) VALUES ($1)", "after-create:" + e.record.get("title"));
}, "posts");
onRecordBeforeUpdate((e) => {
  $app.db().exec("INSERT INTO hook_log (msg) VALUES ($1)", "before-update");
  if (e.record.get("title") === "status-salah") e.record.set("status", "arsip");
  e.next();
}, "posts");
onRecordAfterUpdate((e) => {
  $app.db().exec("INSERT INTO hook_log (msg) VALUES ($1)", "after-update");
}, "posts");
`,
	})
	logs := func() []string {
		rows, _ := e.pool.Query(context.Background(), `SELECT msg FROM hook_log ORDER BY msg`)
		defer rows.Close()
		var out []string
		for rows.Next() {
			var m string
			_ = rows.Scan(&m)
			out = append(out, m)
		}
		return out
	}
	count := func() (n int) {
		_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM posts`).Scan(&n)
		return n
	}
	before := count()

	// Pre-check: anonim ditolak 401 sebelum hook dijalankan sama sekali.
	if code, _ := e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "anon"}); code != 401 {
		t.Fatalf("anon: %d", code)
	}
	// Rule create gagal setelah hook (owner bukan pemanggil) → 403, insert & log hook di-rollback.
	// bob harus terlihat dulu: relasi ke user yang tidak boleh dilihat sudah ditolak 400.
	e.setRule("users", "view", `@request.auth.id != ""`)
	if code, body := e.as(alice, "POST", "/api/collections/posts/records", map[string]any{"title": "nyamar", "owner": bob}); code != 403 {
		t.Fatalf("rule: %d %v", code, body)
	}
	if count() != before || len(logs()) != 0 {
		t.Fatalf("rollback create: posts=%d log=%v", count(), logs())
	}
	// Berhasil: hook before + after tercatat, meski ada error SQL yang ditangkap.
	code, rec := e.as(alice, "POST", "/api/collections/posts/records", map[string]any{"title": "sah", "owner": alice})
	if code != 200 {
		t.Fatalf("create: %d %v", code, rec)
	}
	if got := logs(); len(got) != 2 || got[0] != "after-create:sah" || got[1] != "before-create:sah" {
		t.Fatalf("log: %v", got)
	}

	// Validasi gagal karena nilai yang diubah hook → 400, log before-update di-rollback, after tidak jalan.
	path := "/api/collections/posts/records/" + rec["id"].(string)
	if code, body := e.as(alice, "PATCH", path, map[string]any{"title": "status-salah"}); code != 400 {
		t.Fatalf("invalid by hook: %d %v", code, body)
	}
	if got := logs(); len(got) != 2 {
		t.Fatalf("rollback update: %v", got)
	}
	_, now := e.do("GET", path, nil)
	if now["title"] != "sah" {
		t.Fatalf("data changed: %v", now)
	}
	// Rule update gagal (bukan pemilik) → hook tidak dijalankan sama sekali.
	if code, _ := e.as(bob, "PATCH", path, map[string]any{"title": "x"}); code != 403 {
		t.Fatalf("not owner: %d", code)
	}
	if got := logs(); len(got) != 2 {
		t.Fatalf("hook ran on denied update: %v", got)
	}
}
