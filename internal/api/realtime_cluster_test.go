package api_test

import (
	"context"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/api"
	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/records"
)

// peer instance kedua yang memakai database yang sama (server, service, dan broker sendiri).
func (e *testEnv) peer() *testEnv {
	e.t.Helper()
	svc := &collections.Service{Pool: e.pool, AllowSchemaChanges: true}
	s := &api.Server{Pool: e.pool, Collections: svc, Records: &records.Service{Pool: e.pool}, IsSuperuser: isSuperuser, AuthRecord: authRecord}
	srv := httptest.NewServer(s.Handler())
	e.t.Cleanup(srv.Close)
	return &testEnv{t: e.t, pool: e.pool, srv: srv, svc: svc, api: s}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("menunggu %s: habis waktu", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func connCount(e *testEnv, where string, args ...any) int {
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _realtime_connections WHERE `+where, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// Perubahan lewat instance mana pun sampai ke pelanggan di semua instance, karena tiap instance
// punya satu LISTEN sendiri ke Postgres.
func TestRealtimeCrossInstance(t *testing.T) {
	a := newEnv(t)
	setupPosts(a)
	a.setRule("posts", "view", "@public")
	b := a.peer()
	startRealtimeAs(a, "inst-a")
	startRealtimeAs(b, "inst-b")

	onA, onB := a.sse("posts", nil), b.sse("posts", nil)
	if connCount(a, "instance = 'inst-a'") != 1 || connCount(a, "instance = 'inst-b'") != 1 {
		t.Fatal("cermin koneksi per instance tidak tercatat")
	}

	_, rec := a.do("POST", "/api/collections/posts/records", map[string]any{"title": "dari A"})
	id := rec["id"].(string)
	for name, c := range map[string]*sseConn{"A": onA, "B": onB} {
		if ev := c.next(); ev.Data["action"] != "create" || ev.Data["record"].(map[string]any)["id"] != id {
			t.Fatalf("%s: %+v", name, ev)
		}
	}
	b.do("PATCH", "/api/collections/posts/records/"+id, map[string]any{"title": "dari B"})
	var ids [2]int64
	for i, c := range []*sseConn{onA, onB} {
		ev := c.next()
		if ev.Data["action"] != "update" || ev.Data["record"].(map[string]any)["title"] != "dari B" {
			t.Fatalf("update %d: %+v", i, ev)
		}
		ids[i] = ev.ID
	}
	if ids[0] != ids[1] {
		t.Fatalf("id event harus sama di semua instance (untuk Last-Event-ID lintas instance): %v", ids)
	}

	// Langganan per record di B berakhir saat record dihapus lewat A.
	rc := b.sse("posts/"+id, nil)
	a.do("DELETE", "/api/collections/posts/records/"+id, nil)
	if ev := rc.next(); ev.Data["action"] != "delete" {
		t.Fatalf("delete lintas instance: %+v", ev)
	}
	if ev := rc.next(); ev.Event != "disconnect" || ev.Data["reason"] != "record_deleted" {
		t.Fatalf("disconnect: %+v", ev)
	}

	// Klien yang pindah instance bisa melanjutkan dengan Last-Event-ID dari instance lama.
	a.do("POST", "/api/collections/posts/records", map[string]any{"title": "terlewat"})
	resumed := a.sse("posts", map[string]string{"Last-Event-ID": strconv.FormatInt(ids[1], 10)})
	for _, want := range []string{"delete", "create"} {
		if ev := resumed.next(); ev.Data["action"] != want || ev.Data["replay"] != true {
			t.Fatalf("replay %s: %+v", want, ev)
		}
	}
}

// Koneksi LISTEN yang diputus (failover, restart pgbouncer, dsb.) tersambung ulang sendiri, dan
// event yang COMMIT selama terputus dikirim lewat catch-up dari outbox.
func TestRealtimeListenReconnect(t *testing.T) {
	a := newEnv(t)
	setupPosts(a)
	a.setRule("posts", "view", "@public")
	b := a.peer()
	brA := startRealtimeAs(a, "inst-a")
	onA := a.sse("posts", nil)

	pid := brA.ListenPID()
	if pid == 0 {
		t.Fatal("pid LISTEN tidak tercatat")
	}
	ctx := context.Background()
	if _, err := a.pool.Exec(ctx, `SELECT pg_terminate_backend($1)`, int32(pid)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "koneksi LISTEN putus", func() bool { return brA.ListenPID() != pid })
	// Ditulis lewat instance lain saat A mungkin belum LISTEN lagi.
	b.do("POST", "/api/collections/posts/records", map[string]any{"title": "saat putus"})
	if ev := onA.next(); ev.Data["record"].(map[string]any)["title"] != "saat putus" {
		t.Fatalf("catch-up: %+v", ev)
	}
	waitFor(t, "LISTEN aktif lagi", func() bool { p := brA.ListenPID(); return p != 0 && p != pid })
	a.do("POST", "/api/collections/posts/records", map[string]any{"title": "setelah"})
	if ev := onA.next(); ev.Data["record"].(map[string]any)["title"] != "setelah" {
		t.Fatalf("setelah reconnect: %+v", ev)
	}
	onA.none()
}

// Baris koneksi milik instance yang mati (heartbeat basi) dibersihkan oleh instance lain; baris
// klien yang masih hidup dicatat ulang bila sempat hilang.
func TestRealtimeStaleConnections(t *testing.T) {
	a := newEnv(t)
	setupPosts(a)
	a.setRule("posts", "view", "@public")
	ctx := context.Background()
	if _, err := a.pool.Exec(ctx, `INSERT INTO _realtime_connections (id, instance, topics, last_heartbeat_at)
		VALUES ('rt_mati', 'inst-mati', '{posts}', now() - interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	startRealtimeAs(a, "inst-a")
	c := a.sse("posts", nil)
	waitFor(t, "baris basi dihapus", func() bool { return connCount(a, "instance = 'inst-mati'") == 0 })

	if _, err := a.pool.Exec(ctx, `DELETE FROM _realtime_connections WHERE instance = 'inst-a'`); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "baris klien hidup dicatat ulang", func() bool { return connCount(a, "instance = 'inst-a' AND topics = '{posts}'") == 1 })
	_ = c
}
