package api_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/records"
)

// Hook plugin ikut siklus request record: before* di transaksi (bisa mengubah data, menolak dengan
// status sendiri, ROLLBACK), after* setelah COMMIT, hanya untuk plugin aktif, dan bersama JS hooks.
func TestPluginHooksAroundRecordCRUD(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	for _, op := range []string{"list", "view", "create", "delete"} {
		e.setRule("posts", op, "@public")
	}
	if _, err := e.pool.Exec(context.Background(), `CREATE TABLE plugin_log (msg text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	logMsg := func(ctx context.Context, ev *records.HookEvent, msg string) error {
		_, err := ev.DB.Exec(ctx, `INSERT INTO plugin_log (msg) VALUES ($1)`, msg)
		return err
	}
	reg := plugins.NewRegistry()
	err := reg.Register("slack-notify",
		plugins.Hook{Event: "onRecordBeforeCreate", Collection: "posts", Run: func(ctx context.Context, ev *records.HookEvent) error {
			title, _ := ev.Record["title"].(string)
			if title == "terlarang" {
				// Ditulis di transaksi request lalu ditolak: harus ikut ROLLBACK.
				_ = logMsg(ctx, ev, "sebelum-tolak")
				return &records.HookError{Status: 422, Message: "Judul dilarang plugin.", Data: map[string]any{"code": "dilarang"}}
			}
			if title == "meledak" {
				return errors.New("koneksi ke 10.1.2.3 gagal, api_key=RAHASIA")
			}
			ev.Record["title"] = strings.ToUpper(title)
			return logMsg(ctx, ev, "before:"+title)
		}},
		plugins.Hook{Event: "onRecordAfterCreate", Collection: plugins.AllCollections, Run: func(ctx context.Context, ev *records.HookEvent) error {
			return logMsg(ctx, ev, "after:"+ev.Record["title"].(string))
		}},
		plugins.Hook{Event: "onRecordAfterDelete", Collection: "posts", Run: func(ctx context.Context, ev *records.HookEvent) error {
			return logMsg(ctx, ev, "deleted:"+ev.Record["title"].(string))
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	e.api.Records.Hooks = reg
	logs := func() []string {
		rows, err := e.pool.Query(context.Background(), `SELECT msg FROM plugin_log ORDER BY ctid`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var m string
			if err := rows.Scan(&m); err != nil {
				t.Fatal(err)
			}
			out = append(out, m)
		}
		return out
	}

	// Plugin nonaktif: tidak ada hook yang jalan.
	if code, out := e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "senyap"}); code != 200 || out["title"] != "senyap" {
		t.Fatalf("plugin nonaktif: %d %v", code, out)
	}
	if got := logs(); len(got) != 0 {
		t.Fatalf("plugin nonaktif tidak boleh menulis: %v", got)
	}

	reg.SetEnabled("slack-notify", true)

	code, out := e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "halo"})
	if code != 200 || out["title"] != "HALO" {
		t.Fatalf("before mengubah data: %d %v", code, out)
	}
	if got := strings.Join(logs(), ","); got != "before:halo,after:HALO" {
		t.Fatalf("log = %s", got)
	}

	// Penolakan: status dan pesan plugin sampai ke klien, tulisan di transaksi dibatalkan, tidak ada record.
	code, out = e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "terlarang"})
	if code != 422 || out["message"] != "Judul dilarang plugin." {
		t.Fatalf("penolakan: %d %v", code, out)
	}
	if got := strings.Join(logs(), ","); got != "before:halo,after:HALO" {
		t.Fatalf("ROLLBACK: log = %s", got)
	}

	// Error tak terduga: 500 generik, detail tidak bocor.
	code, out = e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "meledak"})
	if code != 500 {
		t.Fatalf("error plugin: %d %v", code, out)
	}
	if raw := toJSON(out); strings.Contains(raw, "RAHASIA") || strings.Contains(raw, "10.1.2.3") {
		t.Fatalf("detail bocor ke klien: %s", raw)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM posts WHERE title IN ('terlarang','MELEDAK','meledak')`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("record tidak boleh tersimpan: %d %v", n, err)
	}

	// after* delete berjalan setelah COMMIT.
	id := ""
	_ = e.pool.QueryRow(context.Background(), `SELECT id::text FROM posts WHERE title = 'HALO'`).Scan(&id)
	if code, out := e.anon("DELETE", "/api/collections/posts/records/"+id, nil); code != 204 && code != 200 {
		t.Fatalf("delete: %d %v", code, out)
	}
	if got := strings.Join(logs(), ","); got != "before:halo,after:HALO,deleted:HALO" {
		t.Fatalf("log akhir = %s", got)
	}

	// Dinonaktifkan lagi: kembali senyap.
	reg.SetEnabled("slack-notify", false)
	if code, out := e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "lagi"}); code != 200 || out["title"] != "lagi" {
		t.Fatalf("setelah nonaktif: %d %v", code, out)
	}
	if got := len(logs()); got != 3 {
		t.Fatalf("setelah nonaktif log bertambah: %d", got)
	}
}

// Hook plugin berjalan sebelum JS hooks lewat plugins.Chain; penolakan plugin menghentikan
// rantai sehingga JS hook tidak berjalan.
func TestPluginHooksChainWithJSHooks(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	for _, op := range []string{"list", "view", "create", "delete"} {
		e.setRule("posts", op, "@public")
	}
	withHooks(e, map[string]string{"posts.js": `
onRecordBeforeCreate((e) => { e.record.set("title", e.record.get("title") + "-js"); e.next(); }, "posts");
`})
	js := e.api.Records.Hooks
	reg := plugins.NewRegistry()
	_ = reg.Register("midtrans", plugins.Hook{Event: "onRecordBeforeCreate", Collection: "posts", Run: func(_ context.Context, ev *records.HookEvent) error {
		title := ev.Record["title"].(string)
		if title == "tolak" {
			return &records.HookError{Status: 403, Message: "Ditolak plugin."}
		}
		ev.Record["title"] = title + "-plugin"
		return nil
	}})
	reg.SetEnabled("midtrans", true)
	e.api.Records.Hooks = plugins.Chain(reg, js)

	code, out := e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "x"})
	if code != 200 || out["title"] != "x-plugin-js" {
		t.Fatalf("plugin lalu JS: %d %v", code, out)
	}
	code, out = e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "tolak"})
	if code != 403 || out["message"] != "Ditolak plugin." {
		t.Fatalf("penolakan plugin: %d %v", code, out)
	}
}
