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

	// Bob berlangganan record itu saja; terima event setelah dipublikasi.
	bobRec := e.sse("posts/"+id, map[string]string{userHeader: bob})
	if code, _ := e.as(alice, "PATCH", "/api/collections/posts/records/"+id, map[string]any{"status": "published"}); code != 200 {
		t.Fatal("publish")
	}
	for name, c := range map[string]*sseConn{"anon": anon, "alice": al, "superuser": su, "bob": bobRec} {
		if ev := c.next(); ev.Data["action"] != "update" || ev.Data["record"].(map[string]any)["status"] != "published" {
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
	// Event post lain tidak sampai ke langganan per record.
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "lain", "status": "published"})
	bobRec.none()

	// Heartbeat & cermin koneksi di database.
	select {
	case <-anon.pings:
	case <-time.After(2 * time.Second):
		t.Fatal("tidak ada heartbeat")
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _realtime_connections WHERE instance = 'test-1'`).Scan(&n)
	if n != 4 {
		t.Fatalf("koneksi tercatat: %d", n)
	}
	var authRows int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _realtime_connections WHERE auth_id::text = $1 AND topics = ARRAY['posts']`, alice).Scan(&authRows)
	if authRows != 1 {
		t.Fatalf("koneksi alice: %d", authRows)
	}
	bobRec.resp.Body.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _realtime_connections`).Scan(&n)
		if n == 3 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n != 3 {
		t.Fatalf("koneksi tertutup belum dihapus: %d", n)
	}
}

func TestRealtimeCollectionSubscription(t *testing.T) {
	e := newEnv(t)
	alice, _ := seedRead(e)
	e.setRule("posts", "view", `owner = @request.auth.id`)
	e.setRule("posts", "create", `owner = @request.auth.id`)
	e.setRule("users", "view", `@request.auth.id != ""`)
	e.setRule("users", "list", "")
	startRealtime(e)

	// Rule view menolak tanpa syarat data → langganan ditolak di depan, bukan stream yang sepi.
	if code, body := e.anon("GET", "/api/realtime?topics=users", nil); code != 401 {
		t.Fatalf("users anon: %d %v", code, body)
	}
	e.setRule("users", "view", "")
	if code, _ := e.as(alice, "GET", "/api/realtime?topics=users", nil); code != 403 {
		t.Fatalf("users rule kosong: %d", code)
	}
	if code, _ := e.do("GET", "/api/realtime?topics=users", nil); code != 200 {
		t.Fatalf("superuser: %d", code)
	}

	// EventSource tidak bisa mengirim header: token lewat ?token= dan saran retry di awal stream.
	resp, err := http.Get(e.srv.URL + "/api/realtime?topics=posts&token=" + alice)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Scan()
	if resp.StatusCode != 200 || sc.Text() != "retry: 3000" || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream: %d %q %v", resp.StatusCode, sc.Text(), resp.Header)
	}
	for sc.Scan() && sc.Text() != "" { // lewati event connect
	}
	e.as(alice, "POST", "/api/collections/posts/records", map[string]any{"title": "milik alice", "owner": alice})
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "milik orang lain"})
	var lines []string
	for sc.Scan() && sc.Text() != "" {
		lines = append(lines, sc.Text())
	}
	if len(lines) != 3 || lines[1] != "event: posts" || !strings.Contains(lines[2], `"title":"milik alice"`) {
		t.Fatalf("event alice: %v", lines)
	}
	// Event berikutnya yang sampai adalah heartbeat, bukan post milik orang lain.
	done := make(chan string, 1)
	go func() {
		for sc.Scan() {
			if l := sc.Text(); l != "" {
				done <- l
				return
			}
		}
	}()
	select {
	case l := <-done:
		if l != ": ping" {
			t.Fatalf("baris tak terduga: %q", l)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("tidak ada heartbeat")
	}
}
