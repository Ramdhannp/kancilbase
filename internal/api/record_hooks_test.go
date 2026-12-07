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
	e.api.Hooks = store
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
