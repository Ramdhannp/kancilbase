package api_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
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

// Jaminan transaksi dan akses untuk hook plugin (sepadan dengan TestRecordHooksRollback untuk JS):
// pre-check login sebelum hook, rule menilai data akhir termasuk perubahan hook, kegagalan apa pun
// setelah before* (validasi, rule, unik, foreign key, panic) membatalkan tulisan hook di transaksi
// request, dan kegagalan after* tidak membatalkan apa pun.
func TestPluginHooksRollbackAndAccess(t *testing.T) {
	e := newEnv(t)
	alice, bob := seedRead(e)
	if _, err := e.pool.Exec(context.Background(), `CREATE TABLE plugin_tx_log (msg text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	e.setRule("posts", "list", "@public")
	e.setRule("posts", "view", "@public")
	e.setRule("posts", "create", `@request.auth.id != "" && owner = @request.auth.id`)
	e.setRule("posts", "update", `owner = @request.auth.id`)
	e.setRule("posts", "delete", `owner = @request.auth.id`)
	e.setRule("users", "view", `@request.auth.id != ""`)

	write := func(ctx context.Context, db records.DB, msg string) error {
		_, err := db.Exec(ctx, `INSERT INTO plugin_tx_log (msg) VALUES ($1)`, msg)
		return err
	}
	title := func(ev *records.HookEvent) string { s, _ := ev.Record["title"].(string); return s }
	hook := func(event, collection string, run plugins.Handler) plugins.Hook {
		return plugins.Hook{Event: event, Collection: collection, Run: run}
	}
	reg := plugins.NewRegistry()
	reg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	err := reg.Register("tx",
		hook("onRecordBeforeCreate", "posts", func(ctx context.Context, ev *records.HookEvent) error {
			if err := write(ctx, ev.DB, "before-create:"+title(ev)); err != nil {
				return err
			}
			switch title(ev) {
			case "panik":
				panic("plugin rusak")
			case "kolom-asing":
				ev.Record["bukan_field"] = 1
			case "curi-owner":
				ev.Record["owner"] = bob
			case "savepoint":
				// Perintah gagal di dalam Scope: hanya Scope yang batal, hook dan request lanjut.
				if err := plugins.Scope(ctx, ev.DB, func(d records.DB) error {
					_, _ = d.Exec(ctx, `INSERT INTO plugin_tx_log (msg) VALUES ('dalam-scope')`)
					_, err := d.Exec(ctx, `INSERT INTO tabel_tidak_ada VALUES (1)`)
					return err
				}); err == nil {
					return errors.New("Scope harus mengembalikan error")
				}
			}
			return nil
		}),
		hook("onRecordAfterCreate", "posts", func(ctx context.Context, ev *records.HookEvent) error {
			if err := write(ctx, ev.DB, "after-create:"+title(ev)); err != nil {
				return err
			}
			if title(ev) == "after-gagal" {
				return errors.New("notifikasi gagal")
			}
			return nil
		}),
		hook("onRecordBeforeUpdate", "posts", func(ctx context.Context, ev *records.HookEvent) error {
			if err := write(ctx, ev.DB, "before-update"); err != nil {
				return err
			}
			if title(ev) == "status-salah" {
				ev.Record["status"] = "arsip" // bukan opsi select
			}
			return nil
		}),
		hook("onRecordAfterUpdate", "posts", func(ctx context.Context, ev *records.HookEvent) error {
			return write(ctx, ev.DB, "after-update")
		}),
		hook("onRecordBeforeCreate", "users", func(ctx context.Context, ev *records.HookEvent) error {
			return write(ctx, ev.DB, "before-user")
		}),
		hook("onRecordBeforeDelete", "users", func(ctx context.Context, ev *records.HookEvent) error {
			return write(ctx, ev.DB, "before-delete-user")
		}),
		hook("onRecordAfterDelete", "users", func(ctx context.Context, ev *records.HookEvent) error {
			return write(ctx, ev.DB, "after-delete-user")
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	reg.SetEnabled("tx", true)
	e.api.Records.Hooks = reg

	logs := func() string {
		rows, err := e.pool.Query(context.Background(), `SELECT msg FROM plugin_tx_log ORDER BY msg`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var m string
			_ = rows.Scan(&m)
			out = append(out, m)
		}
		return strings.Join(out, ",")
	}
	posts := func() (n int) {
		_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM posts`).Scan(&n)
		return n
	}
	base := posts()
	create := func(user string, body map[string]any) (int, map[string]any) {
		if user == "" {
			return e.anon("POST", "/api/collections/posts/records", body)
		}
		return e.as(user, "POST", "/api/collections/posts/records", body)
	}
	expect := func(what string, code, want int, out map[string]any, wantLogs string, wantPosts int) {
		t.Helper()
		if code != want {
			t.Fatalf("%s: status %d, harus %d (%v)", what, code, want, out)
		}
		if got := logs(); got != wantLogs {
			t.Fatalf("%s: log %q, harus %q", what, got, wantLogs)
		}
		if got := posts(); got != wantPosts {
			t.Fatalf("%s: jumlah post %d, harus %d", what, got, wantPosts)
		}
	}

	// Pre-check login: anonim ditolak 401 sebelum hook apa pun.
	code, out := create("", map[string]any{"title": "anon"})
	expect("anonim", code, 401, out, "", base)

	// Rule dinilai terhadap data akhir: hook yang mengganti owner ke orang lain ditolak 403 dan
	// seluruh tulisannya (INSERT + log hook) dibatalkan; after* tidak jalan.
	code, out = create(alice, map[string]any{"title": "curi-owner", "owner": alice})
	expect("owner diganti hook", code, 403, out, "", base)

	// Data hasil hook tidak valid: field tak dikenal -> 400, dibatalkan.
	code, out = create(alice, map[string]any{"title": "kolom-asing", "owner": alice})
	expect("field asing dari hook", code, 400, out, "", base)

	// Panic setelah menulis: 500 generik, dibatalkan.
	code, out = create(alice, map[string]any{"title": "panik", "owner": alice})
	expect("panic", code, 500, out, "", base)
	if strings.Contains(toJSON(out), "plugin rusak") {
		t.Errorf("pesan panic bocor ke klien: %v", out)
	}

	// Sukses: before dan after tercatat; Scope yang gagal tidak merusak transaksi dan tidak
	// meninggalkan jejaknya.
	code, out = create(alice, map[string]any{"title": "savepoint", "owner": alice})
	expect("scope", code, 200, out, "after-create:savepoint,before-create:savepoint", base+1)

	// after* gagal: operasi tetap sukses dan tersimpan; tulisan after* yang sudah commit bertahan.
	code, out = create(alice, map[string]any{"title": "after-gagal", "owner": alice})
	expect("after gagal", code, 200, out,
		"after-create:after-gagal,after-create:savepoint,before-create:after-gagal,before-create:savepoint", base+2)
	id := out["id"].(string)

	// Update: nilai tidak valid dari hook -> 400, log before-update dibatalkan dan data utuh.
	path := "/api/collections/posts/records/" + id
	before := logs()
	if code, out := e.as(alice, "PATCH", path, map[string]any{"title": "status-salah"}); code != 400 {
		t.Fatalf("update tidak valid: %d %v", code, out)
	}
	if logs() != before {
		t.Fatalf("rollback update: %q", logs())
	}
	// Pre-check rule update: bukan pemilik -> hook tidak jalan sama sekali.
	if code, _ := e.as(bob, "PATCH", path, map[string]any{"title": "x"}); code != 403 && code != 404 {
		t.Fatalf("bukan pemilik: %d", code)
	}
	if logs() != before {
		t.Fatalf("hook jalan untuk update yang ditolak rule: %q", logs())
	}
	if code, out := e.as(alice, "PATCH", path, map[string]any{"title": "baru"}); code != 200 || out["title"] != "baru" {
		t.Fatalf("update sah: %d %v", code, out)
	}
	if got := logs(); !strings.Contains(got, "after-update") || !strings.Contains(got, "before-update") {
		t.Fatalf("update sah harus mencatat before dan after: %q", got)
	}

	// Unik: email kembar ditolak setelah before* menulis -> tulisan hook batal.
	before = logs()
	dup := map[string]any{"email": "alice@contoh.id", "password": "rahasia123", "passwordConfirm": "rahasia123", "name": "Kembar"}
	if code, out := e.do("POST", "/api/collections/users/records", dup); code != 400 {
		t.Fatalf("email kembar: %d %v", code, out)
	}
	if logs() != before {
		t.Fatalf("rollback unik: %q", logs())
	}
	if code, out := e.do("POST", "/api/collections/users/records", map[string]any{"email": "baru@contoh.id", "password": "rahasia123", "passwordConfirm": "rahasia123", "name": "Baru"}); code != 200 {
		t.Fatalf("user baru: %d %v", code, out)
	}
	if !strings.Contains(logs(), "before-user") {
		t.Fatalf("user baru harus tercatat: %q", logs())
	}

	// Foreign key: alice masih dirujuk post -> hapus ditolak 409 setelah before* menulis -> batal,
	// after* tidak jalan.
	before = logs()
	if code, out := e.do("DELETE", "/api/collections/users/records/"+alice, nil); code != 409 {
		t.Fatalf("hapus user yang dirujuk: %d %v", code, out)
	}
	if logs() != before {
		t.Fatalf("rollback FK: %q", logs())
	}
}

// Job plugin memakai riwayat _cron_runs yang sama dengan job JS, jadi muncul di daftar hooks admin
// dengan nama lengkapnya.
func TestPluginJobRunsAppearInHooksList(t *testing.T) {
	e := newEnv(t)
	withHooks(e, map[string]string{"jobs.js": `cronAdd("bersih", "0 3 * * *", (e) => {});`})
	reg := plugins.NewRegistry()
	_ = reg.RegisterJobs("midtrans", plugins.Job{Name: "cek-pembayaran", Schedule: "* * * * *", Run: func(_ context.Context, j *plugins.JobContext) error {
		j.Log("memeriksa")
		return nil
	}})
	reg.SetEnabled("midtrans", true)
	s := &plugins.Scheduler{Registry: reg, Pool: e.pool, Instance: "node-1"}
	if res := s.Tick(context.Background(), time.Now()); len(res) != 1 || res[0].Status != "ok" {
		t.Fatalf("tick: %+v", res)
	}
	code, body := e.do("GET", "/api/admin/hooks", nil)
	if code != 200 {
		t.Fatalf("%d %v", code, body)
	}
	runs := body["cronRuns"].(map[string]any)
	last, ok := runs["plugin:midtrans/cek-pembayaran"].(map[string]any)
	if !ok || last["status"] != "ok" || last["instance"] != "node-1" {
		t.Fatalf("cronRuns: %v", runs)
	}
}
