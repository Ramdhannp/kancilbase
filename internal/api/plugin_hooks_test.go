package api_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/hooks"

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

// Semua enam event hook plugin lewat HTTP: urutan, data yang diterima (record, original, auth,
// konteks request), ROLLBACK pada before*, dan after* hanya setelah operasi benar-benar sukses.
func TestPluginHooksAllSixEventsOverHTTP(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	for _, op := range []string{"list", "view", "create", "update", "delete"} {
		e.setRule("posts", op, "@public")
	}
	if _, err := e.pool.Exec(context.Background(), `CREATE TABLE plugin_audit (event text NOT NULL, detail text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	reg := plugins.NewRegistry()
	var hookErr error
	var seenAuth, seenReq []string
	record := func(event string) plugins.Hook {
		return plugins.Hook{Event: event, Collection: "posts", Run: func(ctx context.Context, ev *records.HookEvent) error {
			if hookErr != nil && strings.HasPrefix(event, "onRecordBefore") {
				return hookErr
			}
			detail := fmt.Sprint(ev.Record["title"])
			if ev.Original != nil {
				detail += "|was:" + fmt.Sprint(ev.Original["title"])
			}
			if ev.Auth != nil {
				seenAuth = append(seenAuth, fmt.Sprint(ev.Auth["id"]))
			}
			seenReq = append(seenReq, hooks.MetaFrom(ctx).Actor+"/"+fmt.Sprint(hooks.MetaFrom(ctx).RequestID != ""))
			_, err := ev.DB.Exec(ctx, `INSERT INTO plugin_audit (event, detail) VALUES ($1, $2)`, event, detail)
			return err
		}}
	}
	hs := make([]plugins.Hook, 0, len(plugins.Events))
	for _, ev := range plugins.Events {
		hs = append(hs, record(ev))
	}
	if err := reg.Register("audit", hs...); err != nil {
		t.Fatal(err)
	}
	reg.SetEnabled("audit", true)
	e.api.Records.Hooks = reg
	audit := func() string {
		rows, err := e.pool.Query(context.Background(), `SELECT event || '=' || detail FROM plugin_audit ORDER BY ctid`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			out = append(out, s)
		}
		return strings.Join(out, " ; ")
	}

	code, out := e.as("u-1", "POST", "/api/collections/posts/records", map[string]any{"title": "satu"})
	if code != 200 {
		t.Fatalf("create: %d %v", code, out)
	}
	id := out["id"].(string)
	code, out = e.do("PATCH", "/api/collections/posts/records/"+id, map[string]any{"title": "dua"})
	if code != 200 || out["title"] != "dua" {
		t.Fatalf("update: %d %v", code, out)
	}
	if code, out = e.anon("DELETE", "/api/collections/posts/records/"+id, nil); code != 204 && code != 200 {
		t.Fatalf("delete: %d %v", code, out)
	}
	want := "onRecordBeforeCreate=satu ; onRecordAfterCreate=satu ; " +
		"onRecordBeforeUpdate=dua|was:satu ; onRecordAfterUpdate=dua|was:satu ; " +
		"onRecordBeforeDelete=dua|was:dua ; onRecordAfterDelete=dua|was:dua"
	if got := audit(); got != want {
		t.Fatalf("urutan/isi event salah:\n got %s\nwant %s", got, want)
	}
	if !reflect.DeepEqual(seenAuth, []string{"u-1", "u-1"}) {
		t.Errorf("auth pemanggil sampai ke hook: %v", seenAuth)
	}
	for _, r := range seenReq {
		if !strings.HasSuffix(r, "/true") {
			t.Errorf("id request harus tersedia di context hook: %v", seenReq)
		}
	}
	if len(seenReq) != 6 {
		t.Errorf("6 pemanggilan hook: %v", seenReq)
	}
	if !strings.Contains(strings.Join(seenReq, ","), "superuser/true") || !strings.Contains(strings.Join(seenReq, ","), "anon/true") {
		t.Errorf("pelaku superuser dan anon harus terlihat: %v", seenReq)
	}

	// before update/delete menolak: data utuh, tulisan di transaksi dibatalkan, after tidak jalan.
	_, out = e.do("POST", "/api/collections/posts/records", map[string]any{"title": "tetap"})
	id = out["id"].(string)
	n := strings.Count(audit(), ";") + 1
	hookErr = &records.HookError{Status: 409, Message: "Dikunci plugin."}
	for _, c := range []struct{ method, body string }{{"PATCH", "ubah"}, {"DELETE", ""}} {
		var body any
		if c.body != "" {
			body = map[string]any{"title": c.body}
		}
		if code, out := e.do(c.method, "/api/collections/posts/records/"+id, body); code != 409 || out["message"] != "Dikunci plugin." {
			t.Fatalf("%s ditolak plugin: %d %v", c.method, code, out)
		}
	}
	hookErr = nil
	var title string
	if err := e.pool.QueryRow(context.Background(), `SELECT title FROM posts WHERE id::text = $1`, id).Scan(&title); err != nil || title != "tetap" {
		t.Fatalf("record harus utuh: %q %v", title, err)
	}
	if got := strings.Count(audit(), ";") + 1; got != n {
		t.Errorf("penolakan before tidak boleh meninggalkan jejak after: %d -> %d", n, got)
	}

	// Rule menolak lebih dulu: hook tidak dijalankan untuk update/delete yang tidak berhak.
	e.setRule("posts", "update", "")
	e.setRule("posts", "delete", "")
	before := audit()
	if code, _ := e.anon("PATCH", "/api/collections/posts/records/"+id, map[string]any{"title": "x"}); code < 400 {
		t.Fatalf("update harus ditolak rule: %d", code)
	}
	if code, _ := e.anon("DELETE", "/api/collections/posts/records/"+id, nil); code < 400 {
		t.Fatalf("delete harus ditolak rule: %d", code)
	}
	if audit() != before {
		t.Errorf("hook tidak boleh jalan bila rule menolak: %s", audit())
	}

	// Data tidak valid (ditolak sebelum transaksi): hook tidak jalan.
	if code, _ := e.do("POST", "/api/collections/posts/records", map[string]any{"views": "bukan angka"}); code != 400 {
		t.Fatalf("create tidak valid: %d", code)
	}
	if audit() != before {
		t.Errorf("hook tidak boleh jalan untuk data tidak valid: %s", audit())
	}

	// Simulasi rule create tidak menjalankan hook plugin (efek samping luar database).
	code, sim := e.do("POST", "/api/admin/collections/posts/rules/simulate", map[string]any{
		"op": "create", "caller": map[string]any{"kind": "anon"}, "body": map[string]any{"title": "sim"},
		"rules": map[string]any{"create": "@public"},
	})
	if code != 200 || sim["status"].(float64) != 200 {
		t.Fatalf("simulate: %d %v", code, sim)
	}
	if audit() != before {
		t.Errorf("simulasi tidak boleh menjalankan hook: %s", audit())
	}
}

// Hook plugin yang lambat tidak menggantung request: before* gagal dengan 500 generik dan
// dibatalkan; after* hanya dicatat setelah batas waktu.
func TestPluginHooksTimeoutOverHTTP(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	for _, op := range []string{"list", "view", "create"} {
		e.setRule("posts", op, "@public")
	}
	reg := plugins.NewRegistry()
	reg.Timeout = 50 * time.Millisecond
	slow := func(ctx context.Context, _ *records.HookEvent) error {
		<-ctx.Done()
		return ctx.Err()
	}
	_ = reg.Register("lambat",
		plugins.Hook{Event: "onRecordBeforeCreate", Collection: "posts", Run: func(ctx context.Context, ev *records.HookEvent) error {
			if ev.Record["title"] == "lambat" {
				return slow(ctx, ev)
			}
			return nil
		}},
		plugins.Hook{Event: "onRecordAfterCreate", Collection: "posts", Run: slow},
	)
	reg.SetEnabled("lambat", true)
	e.api.Records.Hooks = reg

	start := time.Now()
	code, out := e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "lambat"})
	if code != 500 || time.Since(start) > 3*time.Second {
		t.Fatalf("before lambat: %d %v (%v)", code, out, time.Since(start))
	}
	if strings.Contains(toJSON(out), "deadline") {
		t.Errorf("detail teknis bocor: %v", out)
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM posts`).Scan(&n)
	if n != 0 {
		t.Fatalf("record harus dibatalkan: %d", n)
	}
	// after lambat: record tersimpan dan respons tetap sukses, tidak menunggu selamanya.
	start = time.Now()
	code, out = e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "cepat"})
	if code != 200 || time.Since(start) > 3*time.Second {
		t.Fatalf("after lambat: %d %v (%v)", code, out, time.Since(start))
	}
}

// Rule create dinilai terhadap baris baru di transaksi yang sama, jadi before* sempat berjalan lalu
// ROLLBACK; after* tidak pernah jalan. Rule null (terkunci) menolak sebelum hook apa pun.
func TestPluginHooksWhenCreateRuleDenies(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	if _, err := e.pool.Exec(context.Background(), `CREATE TABLE plugin_seen (event text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	reg := plugins.NewRegistry()
	mark := func(event string) plugins.Hook {
		return plugins.Hook{Event: event, Collection: "posts", Run: func(ctx context.Context, ev *records.HookEvent) error {
			if event == "onRecordBeforeCreate" {
				// Di transaksi request: ikut ROLLBACK bersama INSERT.
				_, err := ev.DB.Exec(ctx, `INSERT INTO plugin_seen VALUES ($1)`, event)
				return err
			}
			_, err := e.pool.Exec(ctx, `INSERT INTO plugin_seen VALUES ($1)`, event)
			return err
		}}
	}
	_ = reg.Register("pantau", mark("onRecordBeforeCreate"), mark("onRecordAfterCreate"))
	reg.SetEnabled("pantau", true)
	e.api.Records.Hooks = reg
	count := func() int {
		var n int
		if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM plugin_seen`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Rule bergantung pada isi baris baru: dinilai setelah INSERT, di transaksi yang sama.
	e.setRule("posts", "create", `status = "published"`)
	if code, out := e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "x", "status": "draft"}); code != 403 {
		t.Fatalf("rule menolak baris baru: %d %v", code, out)
	}
	if count() != 0 {
		t.Fatalf("tulisan before* harus ikut ROLLBACK, after* tidak jalan: %d", count())
	}
	if code, out := e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "x", "status": "published"}); code != 200 {
		t.Fatalf("lolos rule: %d %v", code, out)
	}
	if count() != 2 {
		t.Fatalf("lolos rule: before dan after tercatat: %d", count())
	}

	e.setRule("posts", "create", "")
	if code, _ := e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "y", "status": "published"}); code != 403 {
		t.Fatalf("rule null: %d", code)
	}
	if count() != 2 {
		t.Fatalf("rule null tidak boleh memanggil hook: %d", count())
	}
}
