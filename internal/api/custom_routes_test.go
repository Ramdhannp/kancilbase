package api_test

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"
)

func TestCustomRoutes(t *testing.T) {
	e := newEnv(t)
	if _, err := e.pool.Exec(context.Background(), `CREATE TABLE notes (body text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	withHooks(e, map[string]string{"routes.js": `
routerAdd("GET", "/api/halo/:nama", (e) => {
  e.json(200, { halo: e.pathParam("nama"), q: e.request.query.q || null, login: e.auth !== null });
});
routerAdd("GET", "/api/saya", (e) => ({ id: e.auth.id }), $apis.requireAuth());
routerAdd("GET", "/api/rahasia", (e) => ({ ok: e.isSuperuser }), $apis.requireSuperuser());
routerAdd("POST", "/api/notes", (e) => {
  const body = e.request.body();
  $app.db().exec("INSERT INTO notes (body) VALUES ($1)", body.text);
  if (body.text === "gagal") throw new BadRequestError("Teks ditolak.", { text: "invalid" });
  const rows = $app.db().query("SELECT count(*)::int AS n FROM notes");
  e.json(201, { total: rows[0].n });
});
routerAdd("GET", "/ping", (e) => { e.setHeader("X-Kancil", "1"); e.string(200, "pong"); });
routerAdd("DELETE", "/api/kosong", (e) => {});
routerAdd("GET", "/api/collections/curang", (e) => e.json(200, { bocor: true }));
`})

	code, body := e.anon("GET", "/api/halo/budi%20s?q=tes", nil)
	if code != 200 || body["halo"] != "budi s" || body["q"] != "tes" || body["login"] != false {
		t.Fatalf("public: %d %v", code, body)
	}
	if code, body := e.as("u1", "GET", "/api/halo/x", nil); code != 200 || body["login"] != true {
		t.Fatalf("public + sesi: %d %v", code, body)
	}

	// requireAuth: anonim 401, token kedaluwarsa 401, login 200 dengan e.auth.
	if code, _ := e.anon("GET", "/api/saya", nil); code != 401 {
		t.Fatalf("auth anon: %d", code)
	}
	if code, _ := e.as("expired", "GET", "/api/saya", nil); code != 401 {
		t.Fatalf("auth expired: %d", code)
	}
	if code, body := e.as("u1", "GET", "/api/saya", nil); code != 200 || body["id"] != "u1" {
		t.Fatalf("auth ok: %d %v", code, body)
	}

	// requireSuperuser: anonim 401, pengguna biasa 403, superuser 200.
	if code, _ := e.anon("GET", "/api/rahasia", nil); code != 401 {
		t.Fatalf("su anon: %d", code)
	}
	if code, _ := e.as("u1", "GET", "/api/rahasia", nil); code != 403 {
		t.Fatalf("su user: %d", code)
	}
	if code, body := e.do("GET", "/api/rahasia", nil); code != 200 || body["ok"] != true {
		t.Fatalf("su ok: %d %v", code, body)
	}

	// Handler satu transaksi: sukses di-commit, throw di-rollback.
	if code, body := e.anon("POST", "/api/notes", map[string]any{"text": "satu"}); code != 201 || body["total"].(float64) != 1 {
		t.Fatalf("notes: %d %v", code, body)
	}
	code, body = e.anon("POST", "/api/notes", map[string]any{"text": "gagal"})
	if code != 400 || body["message"] != "Teks ditolak." || body["data"].(map[string]any)["text"] != "invalid" {
		t.Fatalf("notes gagal: %d %v", code, body)
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM notes`).Scan(&n)
	if n != 1 {
		t.Fatalf("rollback: %d", n)
	}

	// Teks + header, 204 tanpa body, 405, 404, path bawaan tidak bisa ditimpa.
	resp, err := http.Get(e.srv.URL + "/ping")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(b) != "pong" || resp.Header.Get("X-Kancil") != "1" {
		t.Fatalf("ping: %d %q %v", resp.StatusCode, b, resp.Header)
	}
	if code, _ := e.anon("DELETE", "/api/kosong", nil); code != 204 {
		t.Fatalf("kosong: %d", code)
	}
	if code, _ := e.anon("POST", "/api/saya", nil); code != 405 {
		t.Fatalf("405: %d", code)
	}
	if code, _ := e.anon("GET", "/api/tidak-ada", nil); code != 404 {
		t.Fatalf("404: %d", code)
	}
	if code, body := e.anon("GET", "/api/collections/curang", nil); code != 404 || body["bocor"] != nil {
		t.Fatalf("reserved: %d %v", code, body)
	}
}

func TestHooksListIncludesCronRuns(t *testing.T) {
	e := newEnv(t)
	withHooks(e, map[string]string{"jobs.js": `cronAdd("bersih", "0 3 * * *", (e) => {}); cronAdd("salah", "0 25 * * *", (e) => {});`})
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO _cron_runs (job, scheduled_at, instance, status, duration_ms) VALUES
		('bersih', '2026-12-06T03:00:00Z', 'a', 'ok', 12), ('bersih', '2026-12-07T03:00:00Z', 'b', 'error', 3)`); err != nil {
		t.Fatal(err)
	}
	code, body := e.do("GET", "/api/admin/hooks", nil)
	if code != 200 {
		t.Fatalf("%d %v", code, body)
	}
	last := body["cronRuns"].(map[string]any)["bersih"].(map[string]any)
	if last["status"] != "error" || last["instance"] != "b" {
		t.Fatalf("last run: %v", last)
	}
	regs := body["files"].([]any)[0].(map[string]any)["registrations"].([]any)
	if regs[1].(map[string]any)["scheduleError"] == nil {
		t.Fatalf("scheduleError: %v", regs)
	}
}

func TestCronRunNowAndHistory(t *testing.T) {
	e := newEnv(t)
	withHooks(e, map[string]string{"jobs.js": `
cronAdd("cepat", "0 3 * * *", (e) => { console.log("jalan token=abc12345"); });
cronAdd("lambat", "0 4 * * *", (e) => { $app.db().query("SELECT pg_sleep(0.4)"); });
`})
	for i := 0; i < 2; i++ {
		code, body := e.do("POST", "/api/admin/hooks/cron/cepat/run", nil)
		if code != 200 || body["status"] != "ok" || body["trigger"] != "manual" || body["output"].([]any)[0] != "jalan token=••••••" {
			t.Fatalf("run now: %d %v", code, body)
		}
	}
	if code, _ := e.do("POST", "/api/admin/hooks/cron/hilang/run", nil); code != 404 {
		t.Fatalf("unknown: %d", code)
	}
	if code, _ := e.anon("POST", "/api/admin/hooks/cron/cepat/run", nil); code != 401 {
		t.Fatalf("anon: %d", code)
	}

	// Klik saat job masih berjalan → 409.
	done := make(chan int)
	go func() { code, _ := e.do("POST", "/api/admin/hooks/cron/lambat/run", nil); done <- code }()
	time.Sleep(150 * time.Millisecond)
	if code, _ := e.do("POST", "/api/admin/hooks/cron/lambat/run", nil); code != 409 {
		t.Fatalf("overlap: %d", code)
	}
	if code := <-done; code != 200 {
		t.Fatalf("lambat: %d", code)
	}

	_, body := e.do("GET", "/api/admin/hooks/cron/lambat/runs", nil)
	items := body["items"].([]any)
	st := body["stats"].(map[string]any)
	if len(items) != 2 || st["runs"].(float64) != 2 || st["ok"].(float64) != 1 || st["skipped"].(float64) != 1 || st["maxMs"].(float64) < 350 {
		t.Fatalf("history: %v", body)
	}
	if items[0].(map[string]any)["trigger"] != "manual" {
		t.Fatalf("trigger: %v", items[0])
	}
	_, body = e.do("GET", "/api/admin/hooks/cron/cepat/runs?limit=1", nil)
	if len(body["items"].([]any)) != 1 || body["stats"].(map[string]any)["runs"].(float64) != 1 {
		t.Fatalf("limit: %v", body)
	}
}
