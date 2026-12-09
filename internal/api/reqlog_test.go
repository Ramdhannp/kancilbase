package api_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/api"
)

// reqLogEnv: server JWT dengan pencatat log request terpasang (belum berjalan; uji memanggil Flush sendiri).
type reqLogEnv struct {
	*testEnv
	rl    *api.RequestLogger
	su    string // token superuser
	suID  string
	userA string // token pengguna
	uID   string
}

func newReqLogEnv(t *testing.T) *reqLogEnv {
	t.Helper()
	e := newJWTEnv(t)
	suID := seedSuperuser(e, "admin@contoh.id", "kancil12345")
	uID := seedUser(e, "rani@contoh.id", "rahasia123")
	rl := &api.RequestLogger{Pool: e.pool}
	e.api.RequestLog = rl
	e.srv = httptest.NewServer(e.api.Handler())
	t.Cleanup(e.srv.Close)
	r := &reqLogEnv{testEnv: e, rl: rl, suID: suID, uID: uID}
	r.su = login(e, "admin@contoh.id", "kancil12345")["token"].(string)
	r.userA = loginUser(e, "rani@contoh.id", "rahasia123")["token"].(string)
	// Koleksi uji: create terbuka untuk anonim dan pengguna.
	if code, out := e.send("POST", "/api/admin/collections", map[string]any{"name": "catatan"}, bearer(r.su)); code != 201 {
		t.Fatalf("buat collection: %d %v", code, out)
	}
	if code, out := e.send("POST", "/api/admin/collections/catatan/fields", map[string]any{"name": "judul", "type": "text"}, bearer(r.su)); code != 201 {
		t.Fatalf("field: %d %v", code, out)
	}
	for _, op := range []string{"create", "view", "update", "delete", "list"} {
		if code, out := e.send("PATCH", "/api/admin/collections/catatan/rules", map[string]any{"rules": map[string]any{op: "@public"}}, bearer(r.su)); code != 200 {
			t.Fatalf("rule %s: %d %v", op, code, out)
		}
	}
	r.flush()
	r.reset()
	return r
}

func (r *reqLogEnv) flush() { r.rl.Flush(context.Background()) }

// reset menghapus log yang sudah ada supaya uji hanya melihat request yang ia kirim.
func (r *reqLogEnv) reset() {
	r.t.Helper()
	if _, err := r.pool.Exec(context.Background(), `DELETE FROM _logs`); err != nil {
		r.t.Fatal(err)
	}
}

type httpLog struct {
	Level, Message, Kind, Action  string
	ActorColl, ActorID            string
	Method, Path, IP, RequestID   string
	Collection, RecordID, Outcome string
	Status, LatencyMs             int
	At                            time.Time
}

// httpLogs membaca entri log request (data.kind = http) berurutan.
func (r *reqLogEnv) httpLogs() []httpLog {
	r.t.Helper()
	r.flush()
	rows, err := r.pool.Query(context.Background(), `SELECT level, message, data->>'kind', data->>'action',
			coalesce(actor_collection, ''), coalesce(actor_id::text, ''), method, path, coalesce(ip, ''), coalesce(data->>'requestId', ''),
			coalesce(collection, ''), coalesce(record_id::text, ''), coalesce(data->>'outcome', ''), status, latency_ms, created_at
		FROM _logs WHERE data->>'kind' = 'http' ORDER BY id`)
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	var out []httpLog
	for rows.Next() {
		var l httpLog
		if err := rows.Scan(&l.Level, &l.Message, &l.Kind, &l.Action, &l.ActorColl, &l.ActorID, &l.Method, &l.Path, &l.IP, &l.RequestID,
			&l.Collection, &l.RecordID, &l.Outcome, &l.Status, &l.LatencyMs, &l.At); err != nil {
			r.t.Fatal(err)
		}
		out = append(out, l)
	}
	return out
}

func (r *reqLogEnv) dumpLogs() string {
	r.t.Helper()
	r.flush()
	var all string
	if err := r.pool.QueryRow(context.Background(), `SELECT coalesce(string_agg(row_to_json(l)::text, E'\n'), '') FROM _logs l`).Scan(&all); err != nil {
		r.t.Fatal(err)
	}
	return all
}

// Request tulis tercatat dengan aktor yang benar: anonim, pengguna, superuser. GET tidak dicatat.
func TestRequestLogWritesWithActors(t *testing.T) {
	r := newReqLogEnv(t)

	// Anonim, pengguna, superuser membuat catatan; superuser juga mengubah dan menghapus lewat API admin.
	code, anon := r.send("POST", "/api/collections/catatan/records", map[string]any{"judul": "anon"}, nil)
	if code != 200 {
		t.Fatalf("anon create: %d %v", code, anon)
	}
	code, mine := r.send("POST", "/api/collections/catatan/records", map[string]any{"judul": "user"}, bearer(r.userA))
	if code != 200 {
		t.Fatalf("user create: %d %v", code, mine)
	}
	mineID := mine["id"].(string)
	if code, _ := r.send("PATCH", "/api/collections/catatan/records/"+mineID, map[string]any{"judul": "diubah"}, bearer(r.userA)); code != 200 {
		t.Fatalf("user update: %d", code)
	}
	if code, _ := r.send("POST", "/api/admin/collections", map[string]any{"name": "lain"}, bearer(r.su)); code != 201 {
		t.Fatalf("admin create: %d", code)
	}
	// Request yang tidak dicatat: GET biasa.
	r.send("GET", "/api/collections/catatan/records", nil, bearer(r.userA))
	r.send("GET", "/api/health", nil, nil)
	if code, _ := r.send("DELETE", "/api/collections/catatan/records/"+mineID, nil, bearer(r.su)); code != 204 && code != 200 {
		t.Fatalf("superuser delete: %d", code)
	}
	// Gagal 4xx pada request tulis: tetap dicatat, level warn.
	r.send("POST", "/api/collections/tidakada/records", map[string]any{"x": 1}, bearer(r.userA))

	logs := r.httpLogs()
	if len(logs) != 6 {
		t.Fatalf("jumlah log = %d, mau 6: %+v", len(logs), logs)
	}
	want := []struct {
		method, path, coll, id string
		status                 int
		level                  string
		actorColl, actorID     string
	}{
		{"POST", "/api/collections/catatan/records", "", "", 200, "info", "", ""},
		{"POST", "/api/collections/catatan/records", "users", r.uID, 200, "info", "users", r.uID},
		{"PATCH", "/api/collections/catatan/records/" + mineID, "users", r.uID, 200, "info", "users", r.uID},
		{"POST", "/api/admin/collections", "_superusers", r.suID, 201, "info", "_superusers", r.suID},
		{"DELETE", "/api/collections/catatan/records/" + mineID, "_superusers", r.suID, 0, "info", "_superusers", r.suID},
		{"POST", "/api/collections/tidakada/records", "users", r.uID, 404, "warn", "users", r.uID},
	}
	for i, w := range want {
		l := logs[i]
		if l.Method != w.method || l.Path != w.path || l.ActorColl != w.actorColl || l.ActorID != w.actorID || l.Level != w.level {
			t.Errorf("log %d: %+v, mau %+v", i, l, w)
		}
		if w.status != 0 && l.Status != w.status {
			t.Errorf("log %d: status %d, mau %d", i, l.Status, w.status)
		}
		if l.Kind != "http" || l.IP != "127.0.0.1" || l.LatencyMs < 0 || l.RequestID == "" || !strings.Contains(l.Message, w.method+" "+w.path) {
			t.Errorf("log %d: %+v", i, l)
		}
	}
	if logs[0].Action != "http.write" || logs[0].Collection != "catatan" || logs[2].RecordID != mineID {
		t.Errorf("collection/record_id/action: %+v %+v", logs[0], logs[2])
	}
}

// Login berhasil dan gagal tercatat; pelaku login berhasil adalah akun yang masuk, login gagal anonim.
func TestRequestLogLogin(t *testing.T) {
	r := newReqLogEnv(t)
	code, _, _ := r.postRaw(usersLogin, map[string]any{"identity": "rani@contoh.id", "password": "salah-total"})
	if code != 400 {
		t.Fatalf("login gagal: %d", code)
	}
	if code, _, out := r.postRaw(usersLogin, map[string]any{"identity": "rani@contoh.id", "password": "rahasia123"}); code != 200 {
		t.Fatalf("login: %d %v", code, out)
	}
	if code, _, _ := r.postRaw(suLogin, map[string]any{"email": "admin@contoh.id", "password": "kancil12345"}); code != 200 {
		t.Fatal("login superuser")
	}
	logs := r.httpLogs()
	if len(logs) != 3 {
		t.Fatalf("log = %+v", logs)
	}
	fail, ok, su := logs[0], logs[1], logs[2]
	if fail.Action != "auth.login" || fail.Outcome != "failure" || fail.Level != "warn" || fail.Status != 400 || fail.ActorID != "" || fail.Collection != "users" {
		t.Errorf("login gagal: %+v", fail)
	}
	if ok.Action != "auth.login" || ok.Outcome != "success" || ok.Level != "info" || ok.ActorColl != "users" || ok.ActorID != r.uID {
		t.Errorf("login berhasil: %+v", ok)
	}
	if su.Outcome != "success" || su.ActorColl != "_superusers" || su.ActorID != r.suID {
		t.Errorf("login superuser: %+v", su)
	}
}

// Body, token, password, dan query string tidak pernah masuk _logs, di entri mana pun.
func TestRequestLogNeverStoresSecrets(t *testing.T) {
	r := newReqLogEnv(t)
	secrets := []string{"rahasia-sangat-pribadi", "kata-sandi-baru-123", "tokenku-rahasia-xyz", "isi-body-sensitif"}

	r.postRaw(usersLogin, map[string]any{"identity": "rani@contoh.id", "password": secrets[0]})
	r.send("POST", "/api/collections/catatan/records?token="+secrets[2]+"&secret="+secrets[2], map[string]any{"judul": secrets[3]}, bearer(r.userA))
	r.send("POST", "/api/collections/users/request-password-reset", map[string]any{"email": "rani@contoh.id", "password": secrets[1]}, nil)
	r.send("POST", "/api/collections/users/confirm-password-reset", map[string]any{"token": secrets[2], "password": secrets[1], "passwordConfirm": secrets[1]}, nil)
	r.send("GET", "/api/oauth2-redirect?code="+secrets[2]+"&state="+secrets[2], nil, nil)
	r.send("POST", "/api/admin/collections", map[string]any{"name": "rahasia"}, map[string]string{"Authorization": "Bearer " + r.su, "X-Secret": secrets[3]})

	dump := r.dumpLogs()
	if dump == "" {
		t.Fatal("tidak ada log sama sekali")
	}
	for _, s := range secrets {
		if strings.Contains(dump, s) {
			t.Errorf("rahasia %q tersimpan di _logs", s)
		}
	}
	for _, s := range []string{r.su, r.userA, "Bearer"} {
		if strings.Contains(dump, s) {
			t.Errorf("token/header %q tersimpan di _logs", s[:min(len(s), 12)])
		}
	}
	// Callback OAuth2 tercatat tanpa query-nya.
	var found bool
	for _, l := range r.httpLogs() {
		if l.Action == "auth.oauth_callback" {
			found = true
			if l.Path != "/api/oauth2-redirect" || l.Method != "GET" {
				t.Errorf("callback: %+v", l)
			}
		}
	}
	if !found {
		t.Error("callback OAuth2 tidak tercatat")
	}
}

// Respons 5xx dicatat di path dan metode mana pun, level error.
func TestRequestLogRecords5xx(t *testing.T) {
	r := newReqLogEnv(t)
	if code, _ := r.send("POST", "/api/admin/collections", map[string]any{"name": "rusak"}, bearer(r.su)); code != 201 {
		t.Fatal("buat collection rusak")
	}
	if _, err := r.pool.Exec(context.Background(), `DROP TABLE rusak`); err != nil {
		t.Fatal(err)
	}
	r.reset()
	code, out := r.send("GET", "/api/admin/collections/rusak", nil, bearer(r.su))
	_ = out
	code2, out2 := r.send("GET", "/api/collections/rusak/records", nil, bearer(r.su))
	if code < 500 && code2 < 500 {
		t.Skipf("tidak bisa memicu 5xx lewat tabel yang dihapus: %d %d %v", code, code2, out2)
	}
	var n5xx int
	for _, l := range r.httpLogs() {
		if l.Status >= 500 {
			n5xx++
			if l.Level != "error" || l.Method != "GET" || l.ActorColl != "_superusers" {
				t.Errorf("log 5xx: %+v", l)
			}
		}
	}
	if n5xx == 0 {
		t.Fatalf("5xx (%d/%d) tidak tercatat", code, code2)
	}
}

// Antrean terbatas: yang melebihi kapasitas dibuang dan dihitung, request tidak pernah menunggu.
func TestRequestLogQueueDropsWhenFull(t *testing.T) {
	r := newReqLogEnv(t)
	small := &api.RequestLogger{Pool: r.pool, QueueSize: 3}
	r.api.RequestLog = small
	r.srv = httptest.NewServer(r.api.Handler())
	t.Cleanup(r.srv.Close)
	r.rl = small

	for range 8 {
		if code, _ := r.send("POST", "/api/collections/catatan/records", map[string]any{"judul": "x"}, nil); code != 200 {
			t.Fatalf("create: %d", code)
		}
	}
	if d := small.Dropped(); d != 5 {
		t.Fatalf("dibuang = %d, mau 5", d)
	}
	if n := len(r.httpLogs()); n != 3 {
		t.Fatalf("tertulis = %d, mau 3", n)
	}
	if small.Dropped() != 0 {
		t.Errorf("hitungan tidak direset setelah dilaporkan: %d", small.Dropped())
	}
}

// Run menulis sisa antrean sebelum kembali saat dibatalkan.
func TestRequestLogRunDrainsOnShutdown(t *testing.T) {
	r := newReqLogEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.rl.Run(ctx); close(done) }()
	for range 5 {
		r.send("POST", "/api/collections/catatan/records", map[string]any{"judul": "x"}, nil)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run tidak berhenti")
	}
	var n int
	if err := r.pool.QueryRow(context.Background(), `SELECT count(*) FROM _logs WHERE data->>'kind' = 'http'`).Scan(&n); err != nil || n != 5 {
		t.Fatalf("tertulis = %d err=%v, mau 5", n, err)
	}
}

// Tanpa RequestLog terpasang tidak ada log request sama sekali (perilaku bawaan embedding/uji).
func TestRequestLogDisabledWhenNil(t *testing.T) {
	e := newJWTEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	su := login(e, "admin@contoh.id", "kancil12345")["token"].(string)
	e.send("POST", "/api/admin/collections", map[string]any{"name": "catatan"}, bearer(su))
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _logs WHERE data->>'kind' = 'http'`).Scan(&n)
	if n != 0 {
		t.Fatalf("log request tanpa pencatat: %d", n)
	}
}

// ---- GET /api/admin/logs ----

type seedLog struct {
	level, message, collection, actorColl, actorID, method, path, ip string
	status                                                           int
	data                                                             map[string]any
	at                                                               time.Time
}

func (r *reqLogEnv) seedLogs(rows ...seedLog) {
	r.t.Helper()
	r.reset()
	for _, l := range rows {
		data, _ := json.Marshal(l.data)
		if _, err := r.pool.Exec(context.Background(), `INSERT INTO _logs (created_at, level, message, collection, actor_collection, actor_id, method, path, status, ip, data)
			VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, ''), NULLIF($6, '')::uuid, NULLIF($7, ''), NULLIF($8, ''), NULLIF($9, 0), NULLIF($10, ''), $11)`,
			l.at, l.level, l.message, l.collection, l.actorColl, l.actorID, l.method, l.path, l.status, l.ip, data); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r *reqLogEnv) logsAPI(query string) (int, map[string]any) {
	r.t.Helper()
	return r.send("GET", "/api/admin/logs"+query, nil, bearer(r.su))
}

func ids64(out map[string]any) []string {
	var msgs []string
	for _, it := range out["items"].([]any) {
		msgs = append(msgs, it.(map[string]any)["message"].(string))
	}
	return msgs
}

func TestAdminLogsFiltersAndPagination(t *testing.T) {
	r := newReqLogEnv(t)
	base := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	a, b := r.uID, r.suID
	r.seedLogs(
		seedLog{level: "info", message: "m1", collection: "catatan", actorColl: "users", actorID: a, method: "POST", path: "/api/collections/catatan/records", status: 200, ip: "10.0.0.1",
			data: map[string]any{"kind": "http", "action": "http.write", "requestId": "req-aaa"}, at: base},
		seedLog{level: "warn", message: "m2", actorColl: "users", actorID: a, method: "POST", path: "/api/collections/users/auth-with-password", status: 400, ip: "10.0.0.2",
			data: map[string]any{"kind": "http", "action": "auth.login", "outcome": "failure", "requestId": "req-bbb"}, at: base.Add(1 * time.Hour)},
		seedLog{level: "error", message: "m3", actorColl: "_superusers", actorID: b, method: "GET", path: "/api/admin/x", status: 500, ip: "10.0.0.3",
			data: map[string]any{"kind": "http", "action": "http.error"}, at: base.Add(2 * time.Hour)},
		seedLog{level: "info", message: "m4", actorColl: "_superusers", actorID: b, data: map[string]any{"kind": "admin", "action": "settings.logs.update"}, at: base.Add(3 * time.Hour)},
		seedLog{level: "info", message: "m5 Kunci skema diubah", collection: "x", data: map[string]any{"kind": "schema_lock_change"}, at: base.Add(4 * time.Hour)},
		seedLog{level: "warn", message: "m6", data: map[string]any{"kind": "hook_exec"}, at: base.Add(5 * time.Hour)},
		seedLog{level: "info", message: "m7 tanpa data", at: base.Add(6 * time.Hour)},
		seedLog{level: "warn", message: "m8", method: "DELETE", path: "/api/files/abc", status: 404, ip: "10.0.0.9", data: map[string]any{"kind": "http", "action": "http.write"}, at: base.Add(7 * time.Hour)},
	)

	// Tanpa saringan: semua, terbaru dulu, bentuk respons.
	code, out := r.logsAPI("")
	if code != 200 || out["totalItems"] != float64(8) || out["page"] != float64(1) || out["perPage"] != float64(50) || out["totalPages"] != float64(1) {
		t.Fatalf("tanpa saringan: %d %v", code, out)
	}
	if got := ids64(out); got[0] != "m8" || got[7] != "m1" {
		t.Fatalf("urutan = %v", got)
	}
	first := out["items"].([]any)[7].(map[string]any)
	if first["kind"] != "http" || first["action"] != "http.write" || first["actorCollection"] != "users" || first["actorId"] != a ||
		first["status"] != float64(200) || first["ip"] != "10.0.0.1" || first["requestId"] != "req-aaa" || first["method"] != "POST" ||
		first["collection"] != "catatan" || first["data"].(map[string]any)["kind"] != "http" {
		t.Fatalf("bentuk item: %v", first)
	}
	items := out["items"].([]any)
	if tanpaData := items[1].(map[string]any); tanpaData["message"] != "m7 tanpa data" || tanpaData["data"] != nil || tanpaData["kind"] != "" || tanpaData["status"] != nil {
		t.Fatalf("entri tanpa data: %v", tanpaData)
	}
	// Entri lama tanpa data.action dipetakan dari kind-nya.
	if rc := items[3].(map[string]any); rc["action"] != "schema.lock.change" {
		t.Fatalf("schema_lock_change: %v", rc)
	}
	if he := items[2].(map[string]any); he["action"] != "hook.exec" {
		t.Fatalf("hook_exec: %v", he)
	}

	cases := []struct {
		query string
		want  []string
	}{
		{"?level=warn", []string{"m8", "m6", "m2"}},
		{"?level=warn,error", []string{"m8", "m6", "m3", "m2"}},
		{"?kind=http", []string{"m8", "m3", "m2", "m1"}},
		{"?kind=admin,schema_lock_change", []string{"m5 Kunci skema diubah", "m4"}},
		{"?actor=" + a, []string{"m2", "m1"}},
		{"?actor=_superusers", []string{"m4", "m3"}},
		{"?actor=users:" + a, []string{"m2", "m1"}},
		{"?actor=users:" + b, nil},
		{"?status=404", []string{"m8"}},
		{"?status=4xx", []string{"m8", "m2"}},
		{"?status=5xx,404", []string{"m8", "m3"}},
		{"?from=2026-03-10T14:00:00Z", []string{"m8", "m7 tanpa data", "m6", "m5 Kunci skema diubah", "m4", "m3"}},
		{"?to=2026-03-10T13:00:00Z", []string{"m2", "m1"}},
		{"?from=2026-03-10T13:00:00Z&to=2026-03-10T15:00:00Z", []string{"m4", "m3", "m2"}},
		{"?from=2026-03-10&to=2026-03-10", []string{"m8", "m7 tanpa data", "m6", "m5 Kunci skema diubah", "m4", "m3", "m2", "m1"}},
		{"?from=2026-03-11", nil},
		{"?q=req-bbb", []string{"m2"}},
		{"?q=KUNCI%20SKEMA", []string{"m5 Kunci skema diubah"}},
		{"?q=10.0.0.9", []string{"m8"}},
		{"?q=/api/files", []string{"m8"}},
		{"?q=auth.login", []string{"m2"}},
		{"?q=%25", nil}, // % dicari apa adanya, bukan wildcard
		{"?q=m_", nil},  // _ bukan wildcard
		{"?level=warn&kind=http&status=4xx&actor=users", []string{"m2"}},
	}
	for _, c := range cases {
		code, out := r.logsAPI(c.query)
		if code != 200 {
			t.Errorf("%s: %d %v", c.query, code, out)
			continue
		}
		got := ids64(out)
		if strings.Join(got, "|") != strings.Join(c.want, "|") || out["totalItems"] != float64(len(c.want)) {
			t.Errorf("%s: %v (total %v), mau %v", c.query, got, out["totalItems"], c.want)
		}
	}

	// Paginasi.
	code, out = r.logsAPI("?perPage=3&page=2")
	if code != 200 || out["totalItems"] != float64(8) || out["totalPages"] != float64(3) || out["perPage"] != float64(3) || out["page"] != float64(2) {
		t.Fatalf("halaman 2: %d %v", code, out)
	}
	if got := strings.Join(ids64(out), "|"); got != "m5 Kunci skema diubah|m4|m3" {
		t.Fatalf("isi halaman 2: %s", got)
	}
	if _, out = r.logsAPI("?perPage=3&page=3"); strings.Join(ids64(out), "|") != "m2|m1" {
		t.Fatalf("halaman 3: %v", ids64(out))
	}
	if _, out = r.logsAPI("?perPage=3&page=9"); len(out["items"].([]any)) != 0 || out["totalItems"] != float64(8) {
		t.Fatalf("halaman kosong: %v", out)
	}
	if _, out = r.logsAPI("?perPage=100000"); out["perPage"] != float64(200) {
		t.Fatalf("perPage dibatasi: %v", out["perPage"])
	}

	// Saringan tidak valid → 400 dengan nama field.
	for q, field := range map[string]string{
		"?level=fatal": "level", "?status=abc": "status", "?status=999": "status", "?actor=a%20b": "actor",
		"?actor=users:bukan-uuid": "actor", "?from=kemarin": "from", "?to=besok": "to",
		"?from=2026-03-11&to=2026-03-10": "to", "?page=0": "page", "?perPage=abc": "perPage",
		"?q=" + strings.Repeat("x", 201): "q",
	} {
		code, out := r.logsAPI(q)
		if code != 400 {
			t.Errorf("%s: %d %v", q, code, out)
			continue
		}
		if data, _ := out["data"].(map[string]any); data[field] == nil {
			t.Errorf("%s: field %q tidak disebut: %v", q, field, out)
		}
	}

	// Hanya superuser: anonim 401, pengguna biasa 403.
	if code, _ := r.send("GET", "/api/admin/logs", nil, nil); code != 401 {
		t.Errorf("anonim: %d", code)
	}
	if code, _ := r.send("GET", "/api/admin/logs", nil, bearer(r.userA)); code != 403 {
		t.Errorf("pengguna: %d", code)
	}
}

// Entri baru dari penulis lama membawa data.action (kind lama tidak berubah).
func TestLegacyLogKindsCarryAction(t *testing.T) {
	r := newReqLogEnv(t)
	// Perubahan rule lewat API → entri rule_change.
	if code, out := r.send("PATCH", "/api/admin/collections/catatan/rules", map[string]any{"rules": map[string]any{"list": `@request.auth.id != ""`}}, bearer(r.su)); code != 200 {
		t.Fatalf("ubah rule: %d %v", code, out)
	}
	var kind, action string
	if err := r.pool.QueryRow(context.Background(), `SELECT data->>'kind', data->>'action' FROM _logs WHERE data->>'kind' = 'rule_change' ORDER BY id DESC LIMIT 1`).Scan(&kind, &action); err != nil {
		t.Fatal(err)
	}
	if kind != "rule_change" || action != "rule.change" {
		t.Fatalf("kind=%q action=%q", kind, action)
	}
	// Dan endpoint melaporkannya dengan kind/action yang sama.
	code, out := r.logsAPI("?kind=rule_change&perPage=1")
	if code != 200 || out["totalItems"].(float64) < 1 || out["items"].([]any)[0].(map[string]any)["action"] != "rule.change" {
		t.Fatalf("endpoint: %d %v", code, out)
	}
}
