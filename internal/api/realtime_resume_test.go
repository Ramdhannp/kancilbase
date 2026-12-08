package api_test

import (
	"bufio"
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Petunjuk jeda sambung ulang (retry:) disebar acak ±50% dari 3 detik: setelah server restart
// ribuan klien tidak kembali serentak.
func TestRealtimeRetryHintIsJittered(t *testing.T) {
	e := newEnv(t)
	seedRead(e)
	startRealtime(e)
	seen := map[int]bool{}
	for i := 0; i < 25; i++ {
		req, _ := http.NewRequest("GET", e.srv.URL+"/api/realtime?topics=posts", nil)
		req.Header.Set(superuserHeader, "1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("sambung: %v %v", err, resp)
		}
		line, err := bufio.NewReader(resp.Body).ReadString('\n')
		resp.Body.Close()
		ms, convErr := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "retry: ")))
		if err != nil || convErr != nil || !strings.HasPrefix(line, "retry: ") || ms < 1500 || ms >= 4500 {
			t.Fatalf("retry di luar 1500–4499 ms: %q (%v %v)", line, err, convErr)
		}
		seen[ms] = true
	}
	if len(seen) < 5 {
		t.Fatalf("retry tidak tersebar: %d nilai berbeda dari 25 koneksi", len(seen))
	}
}

// Server restart: broker berhenti dan memutus klien dengan "shutdown"; tulisan selama mati tetap
// masuk outbox; setelah broker baru menyala, klien menyambung ulang dengan URL dan Last-Event-ID
// yang sama dan menerima semua yang terlewat (tersaring rule), lalu lanjut live tanpa reset.
func TestRealtimeResumeAfterServerRestart(t *testing.T) {
	e := newEnv(t)
	alice, _ := seedRead(e)
	e.setRule("posts", "view", `status = "published"`)

	ctx, stop := context.WithCancel(context.Background())
	old := e.api.NewRealtimeBroker()
	old.Heartbeat, old.Instance = 150*time.Millisecond, "sebelum"
	stopped := make(chan struct{})
	go func() { _ = old.Run(ctx); close(stopped) }()
	<-old.Ready()
	e.api.Realtime = old

	c := e.sse("posts", nil)
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "satu", "status": "published"})
	last := c.next()
	if last.Data["record"].(map[string]any)["title"] != "satu" {
		t.Fatalf("event awal: %+v", last)
	}

	stop()
	<-stopped
	if ev := c.next(); ev.Event != "disconnect" || ev.Data["reason"] != "shutdown" {
		t.Fatalf("klien harus diberi tahu: %+v", ev)
	}

	// Server "mati": broker lama sudah berhenti, REST tetap menulis outbox.
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "dua", "status": "published"})
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "draf", "status": "draft", "owner": alice})
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "tiga", "status": "published"})

	startRealtimeAs(e, "sesudah")
	again := e.sse("posts", map[string]string{"Last-Event-ID": strconv.FormatInt(last.ID, 10)})
	var got []string
	prev := last.ID
	for i := 0; i < 2; i++ {
		ev := again.next()
		if ev.Event == "reset" || ev.Data["replay"] != true || ev.ID <= prev {
			t.Fatalf("replay %d: %+v", i, ev)
		}
		prev = ev.ID
		got = append(got, ev.Data["record"].(map[string]any)["title"].(string))
	}
	if strings.Join(got, ",") != "dua,tiga" {
		t.Fatalf("yang terlewat: %v", got)
	}
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "empat", "status": "published"})
	if ev := again.next(); ev.Data["replay"] != nil || ev.Data["record"].(map[string]any)["title"] != "empat" {
		t.Fatalf("live setelah replay: %+v", ev)
	}
	again.none()
}

// Last-Event-ID yang tidak dikenal server (lebih besar dari semua id, mis. outbox dipulihkan dari
// cadangan) tidak memutar ulang apa pun dan memberi tahu klien untuk memuat ulang, lalu stream
// tetap hidup.
func TestRealtimeUnknownCursorAsksReset(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	e.setRule("posts", "view", "@public")
	startRealtime(e)
	probe := e.sse("posts", nil) // menunggu broker selesai membagikan event lama
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "lama"})
	probe.next()

	c := e.sse("posts", map[string]string{"Last-Event-ID": "999999999999"})
	if ev := c.next(); ev.Event != "reset" || ev.Data["reason"] != "replay_incomplete" {
		t.Fatalf("reset: %+v", ev)
	}
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "baru"})
	if ev := c.next(); ev.Data["replay"] != nil || ev.Data["record"].(map[string]any)["title"] != "baru" {
		t.Fatalf("live setelah reset: %+v", ev)
	}
	c.none()
}

// Terlewat lebih dari batas replay: klien menerima sebanyak batas, lalu reset; menyambung lagi dari
// id terakhir yang diterima mengantar sisanya tanpa reset (replay bisa dicicil).
func TestRealtimeReplayCap(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	e.setRule("posts", "view", "@public")
	b := startRealtime(e)
	b.MaxReplay = 3

	first := e.sse("posts", nil)
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "jangkar"})
	anchor := first.next()
	first.resp.Body.Close()
	probe := e.sse("posts", nil) // menunggu broker selesai membagikan semua event sebelum menyambung
	for i := 1; i <= 5; i++ {
		e.do("POST", "/api/collections/posts/records", map[string]any{"title": "p" + strconv.Itoa(i)})
		probe.next()
	}

	c := e.sse("posts", map[string]string{"Last-Event-ID": strconv.FormatInt(anchor.ID, 10)})
	var titles []string
	var lastID int64
	for i := 0; i < 3; i++ {
		ev := c.next()
		lastID = ev.ID
		titles = append(titles, ev.Data["record"].(map[string]any)["title"].(string))
	}
	if ev := c.next(); ev.Event != "reset" || ev.Data["reason"] != "replay_incomplete" {
		t.Fatalf("setelah batas: %+v", ev)
	}
	if strings.Join(titles, ",") != "p1,p2,p3" {
		t.Fatalf("tiga pertama: %v", titles)
	}
	c.none()
	c.resp.Body.Close()

	rest := e.sse("posts", map[string]string{"Last-Event-ID": strconv.FormatInt(lastID, 10)})
	for _, want := range []string{"p4", "p5"} {
		if ev := rest.next(); ev.Event == "reset" || ev.Data["record"].(map[string]any)["title"] != want {
			t.Fatalf("sisa %s: %+v", want, ev)
		}
	}
	rest.none()
}
