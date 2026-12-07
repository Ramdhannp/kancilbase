package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/realtime"
)

type sseEvent struct {
	ID    int64
	Event string
	Data  map[string]any
}

type sseConn struct {
	t      *testing.T
	resp   *http.Response
	events chan sseEvent
	pings  chan struct{}
}

// startRealtime menjalankan broker untuk server test.
func startRealtime(e *testEnv) *realtime.Broker {
	e.t.Helper()
	b := e.api.NewRealtimeBroker()
	b.Heartbeat = 150 * time.Millisecond
	b.MaxTopics = 3
	b.Instance = "test-1"
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = b.Run(ctx); close(done) }()
	e.t.Cleanup(func() { cancel(); <-done })
	select {
	case <-b.Ready():
	case <-time.After(3 * time.Second):
		e.t.Fatal("broker tidak siap")
	}
	e.api.Realtime = b
	return b
}

func (e *testEnv) sse(topics string, headers map[string]string) *sseConn {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/realtime?topics="+topics, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		e.t.Fatalf("sse %s: %d", topics, resp.StatusCode)
	}
	c := &sseConn{t: e.t, resp: resp, events: make(chan sseEvent, 64), pings: make(chan struct{}, 64)}
	e.t.Cleanup(func() { resp.Body.Close() })
	go func() {
		sc := bufio.NewScanner(resp.Body)
		var cur sseEvent
		var data strings.Builder
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == ": ping":
				select {
				case c.pings <- struct{}{}:
				default:
				}
			case strings.HasPrefix(line, "id: "):
				cur.ID, _ = strconv.ParseInt(line[4:], 10, 64)
			case strings.HasPrefix(line, "event: "):
				cur.Event = line[7:]
			case strings.HasPrefix(line, "data: "):
				data.WriteString(line[6:])
			case line == "":
				if cur.Event != "" {
					_ = json.Unmarshal([]byte(data.String()), &cur.Data)
					c.events <- cur
				}
				cur, data = sseEvent{}, strings.Builder{}
			}
		}
		close(c.events)
	}()
	if ev := c.next(); ev.Event != "connect" || ev.Data["clientId"] == nil {
		e.t.Fatalf("connect: %+v", ev)
	}
	return c
}

func (c *sseConn) next() sseEvent {
	c.t.Helper()
	select {
	case ev, ok := <-c.events:
		if !ok {
			c.t.Fatal("stream tertutup")
		}
		return ev
	case <-time.After(3 * time.Second):
		c.t.Fatal("tidak ada event")
	}
	return sseEvent{}
}

func (c *sseConn) none() {
	c.t.Helper()
	select {
	case ev := <-c.events:
		c.t.Fatalf("event tak terduga: %+v", ev)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestRealtimeSSE(t *testing.T) {
	e := newEnv(t)
	alice, bob := seedRead(e)
	e.setRule("posts", "view", `status = "published" || owner = @request.auth.id`)
	e.setRule("posts", "create", `owner = @request.auth.id`)
	e.setRule("posts", "update", `owner = @request.auth.id`)

	// Tanpa broker → 404.
	if code, _ := e.anon("GET", "/api/realtime?topics=posts", nil); code != 404 {
		t.Fatalf("tanpa broker: %d", code)
	}
	startRealtime(e)

	for _, bad := range []string{"", "posts/123", "orders", "posts,users,posts/00000000-0000-0000-0000-000000000001,posts/00000000-0000-0000-0000-000000000002"} {
		if code, _ := e.anon("GET", "/api/realtime?topics="+bad, nil); code != 400 {
			t.Fatalf("topik %q: %d", bad, code)
		}
	}
	if code, _ := e.as("expired", "GET", "/api/realtime?topics=posts", nil); code != 401 {
		t.Fatalf("token kedaluwarsa: %d", code)
	}

	anon := e.sse("posts", nil)
	al := e.sse("posts", map[string]string{userHeader: alice})
	su := e.sse("posts", map[string]string{superuserHeader: "1"})

	// Draft milik alice: hanya alice & superuser.
	_, rec := e.as(alice, "POST", "/api/collections/posts/records", map[string]any{"title": "rahasia", "status": "draft", "owner": alice, "secret": "s9"})
	id := rec["id"].(string)
	for name, c := range map[string]*sseConn{"alice": al, "superuser": su} {
		ev := c.next()
		r := ev.Data["record"].(map[string]any)
		if ev.Event != "posts" || ev.Data["action"] != "create" || r["id"] != id || ev.ID == 0 {
			t.Fatalf("%s: %+v", name, ev)
		}
		if _, ok := r["secret"]; ok {
			t.Fatalf("%s: field hidden bocor: %v", name, r)
		}
	}
	anon.none()

	// Bob tidak bisa berlangganan draft yang tidak terlihat olehnya (404, sama dengan GET record).
	if code, _ := e.as(bob, "GET", "/api/realtime?topics=posts/"+id, nil); code != 404 {
		t.Fatalf("langganan draft orang lain: %d", code)
	}
	if code, _ := e.as(alice, "PATCH", "/api/collections/posts/records/"+id, map[string]any{"status": "published"}); code != 200 {
		t.Fatal("publish")
	}
	for name, c := range map[string]*sseConn{"anon": anon, "alice": al, "superuser": su} {
		if ev := c.next(); ev.Data["action"] != "update" || ev.Data["record"].(map[string]any)["status"] != "published" {
			t.Fatalf("%s publish: %+v", name, ev)
		}
	}
	// Setelah terbit, bob berlangganan record itu saja.
	bobRec := e.sse("posts/"+id, map[string]string{userHeader: bob})
	if code, _ := e.as(alice, "PATCH", "/api/collections/posts/records/"+id, map[string]any{"views": 10}); code != 200 {
		t.Fatal("update views")
	}
	for name, c := range map[string]*sseConn{"anon": anon, "alice": al, "superuser": su, "bob": bobRec} {
		if ev := c.next(); ev.Data["action"] != "update" || ev.Data["record"].(map[string]any)["views"].(float64) != 10 {
			t.Fatalf("%s update: %+v", name, ev)
		}
	}

	// Delete: dievaluasi terhadap snapshot (published) → semua menerima.
	e.do("DELETE", "/api/collections/posts/records/"+id, nil)
	for name, c := range map[string]*sseConn{"anon": anon, "bob": bobRec} {
		if ev := c.next(); ev.Data["action"] != "delete" || ev.Data["record"].(map[string]any)["title"] != "rahasia" {
			t.Fatalf("%s delete: %+v", name, ev)
		}
	}
	// Langganan bob hanya ke record yang dihapus → stream diakhiri dengan alasan record_deleted.
	if ev := bobRec.next(); ev.Event != "disconnect" || ev.Data["reason"] != "record_deleted" {
		t.Fatalf("bob disconnect: %+v", ev)
	}

	// Heartbeat & cermin koneksi di database.
	select {
	case <-anon.pings:
	case <-time.After(2 * time.Second):
		t.Fatal("tidak ada heartbeat")
	}
	countConns := func(want int) int {
		var n int
		deadline := time.Now().Add(2 * time.Second)
		for {
			_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _realtime_connections WHERE instance = 'test-1'`).Scan(&n)
			if n == want || time.Now().After(deadline) {
				return n
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if n := countConns(3); n != 3 { // bob sudah diputus setelah record-nya dihapus
		t.Fatalf("koneksi tercatat: %d", n)
	}
	var authRows int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _realtime_connections WHERE auth_id::text = $1 AND topics = ARRAY['posts']`, alice).Scan(&authRows)
	if authRows != 1 {
		t.Fatalf("koneksi alice: %d", authRows)
	}
	al.resp.Body.Close()
	if n := countConns(2); n != 2 {
		t.Fatalf("koneksi tertutup belum dihapus: %d", n)
	}
}

// Langganan per record dengan topik lain: topik record yang dihapus dilepas, koneksi tetap jalan.
func TestRealtimeRecordTopicEndsOnDelete(t *testing.T) {
	e := newEnv(t)
	seedRead(e)
	e.setRule("posts", "view", "@public")
	startRealtime(e)
	_, list := e.do("GET", listPath("status = 'published'"), nil)
	items := list["items"].([]any)
	a, b := items[0].(map[string]any)["id"].(string), items[1].(map[string]any)["id"].(string)
	if code, _ := e.anon("GET", "/api/realtime?topics=posts/00000000-0000-0000-0000-000000000000", nil); code != 404 {
		t.Fatalf("record tidak ada: %d", code)
	}
	c := e.sse("posts/"+a+",posts/"+b, nil)
	e.do("DELETE", "/api/collections/posts/records/"+a, nil)
	if ev := c.next(); ev.Data["action"] != "delete" || ev.Data["record"].(map[string]any)["id"] != a {
		t.Fatalf("delete a: %+v", ev)
	}
	var topics []string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_ = e.pool.QueryRow(context.Background(), `SELECT topics FROM _realtime_connections`).Scan(&topics)
		if len(topics) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(topics) != 1 || topics[0] != "posts/"+b {
		t.Fatalf("topik tersisa: %v", topics)
	}
	e.do("PATCH", "/api/collections/posts/records/"+b, map[string]any{"views": 1})
	if ev := c.next(); ev.Data["action"] != "update" || ev.Data["record"].(map[string]any)["id"] != b {
		t.Fatalf("update b: %+v", ev)
	}
}

// Saring field saat kirim: snapshot lama yang memuat field (kini) hidden tetap disaring, dan
// rule yang menelusuri relasi dinilai lewat query (di luar cakupan evaluator memori).
func TestRealtimeFiltersFieldsAndTraversalRules(t *testing.T) {
	e := newEnv(t)
	alice, bob := seedRead(e)
	e.setRule("posts", "view", `owner.name = "Alice"`)
	startRealtime(e)
	anon := e.sse("posts", nil)
	su := e.sse("posts", map[string]string{superuserHeader: "1"})

	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "punya bob", "owner": bob})
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "punya alice", "owner": alice})
	if ev := anon.next(); ev.Data["record"].(map[string]any)["title"] != "punya alice" {
		t.Fatalf("anon (rule relasi): %+v", ev)
	}
	su.next()
	su.next()

	// Event lama (mis. ditulis sebelum field ditandai hidden) yang masih memuat nilai rahasia.
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO _realtime_outbox (collection, record_id, action, data)
		VALUES ('posts', gen_random_uuid(), 'update', jsonb_build_object('title', 'lama', 'owner', $1::text, 'secret', 'bocor', 'kolom_hilang', 1))`, alice); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]*sseConn{"anon": anon, "superuser": su} {
		r := c.next().Data["record"].(map[string]any)
		if r["title"] != "lama" || r["secret"] != nil || r["kolom_hilang"] != nil {
			t.Fatalf("%s: field tidak disaring: %v", name, r)
		}
	}
}

// Event delete membawa data TERAKHIR: perubahan hook before* di transaksi yang sama ikut, hook
// after* menerima data yang sama, dan record auth tidak membawa password_hash.
func TestRealtimeDeleteCarriesLastData(t *testing.T) {
	e := newEnv(t)
	alice, bob := seedRead(e)
	e.setRule("posts", "view", "@public")
	e.setRule("users", "view", "@public")
	if _, err := e.pool.Exec(context.Background(), `CREATE TABLE after_log (title text)`); err != nil {
		t.Fatal(err)
	}
	withHooks(e, map[string]string{"del.js": `
onRecordBeforeDelete("posts", (e) => {
  $app.db().exec("UPDATE posts SET title = 'diarsipkan: ' || title WHERE id = $1", e.record.get("id"));
  e.next();
});
onRecordAfterDelete("posts", (e) => {
  $app.db().exec("INSERT INTO after_log (title) VALUES ($1)", e.record.get("title"));
});
`})
	startRealtime(e)
	posts := e.sse("posts", nil)
	users := e.sse("users", nil)

	_, list := e.do("GET", listPath("owner = '"+alice+"' && status = 'published'"), nil)
	p := list["items"].([]any)[0].(map[string]any)
	if code, _ := e.do("DELETE", "/api/collections/posts/records/"+p["id"].(string), nil); code != 204 {
		t.Fatal("delete")
	}
	ev := posts.next()
	r := ev.Data["record"].(map[string]any)
	if ev.Data["action"] != "delete" || r["title"] != "diarsipkan: Halo Go" || r["views"].(float64) != 50 || r["owner"] != alice {
		t.Fatalf("delete harus membawa data terakhir: %+v", ev)
	}
	var afterTitle string
	_ = e.pool.QueryRow(context.Background(), `SELECT title FROM after_log`).Scan(&afterTitle)
	if afterTitle != "diarsipkan: Halo Go" {
		t.Fatalf("hook after menerima data lama: %q", afterTitle)
	}

	// Record auth: snapshot delete lengkap tanpa password_hash.
	_, bl := e.do("GET", listPath("owner = '"+bob+"'"), nil)
	for _, it := range bl["items"].([]any) {
		e.do("DELETE", "/api/collections/posts/records/"+it.(map[string]any)["id"].(string), nil)
		posts.next()
	}
	if code, b := e.do("DELETE", "/api/collections/users/records/"+bob, nil); code != 204 {
		t.Fatalf("hapus user: %d %v", code, b)
	}
	ev = users.next()
	u := ev.Data["record"].(map[string]any)
	if ev.Data["action"] != "delete" || u["email"] != "bob@contoh.id" || u["name"] != "Bob" {
		t.Fatalf("delete user: %+v", ev)
	}
	if _, ok := u["password_hash"]; ok {
		t.Fatal("password_hash bocor di event delete")
	}
}
