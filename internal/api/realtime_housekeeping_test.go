package api_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/housekeeping"
)

// purgeOutbox membersihkan baris outbox dengan id ≤ upTo lewat housekeeping (TTL), sehingga watermark
// pembersihan ikut naik seperti di server sungguhan.
func purgeOutbox(t *testing.T, e *testEnv, upTo int64) housekeeping.Report {
	t.Helper()
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE _realtime_outbox SET created_at = now() - interval '1 hour' WHERE id <= $1`, upTo); err != nil {
		t.Fatal(err)
	}
	rep, err := (&housekeeping.Housekeeper{Pool: e.pool, OutboxTTL: 5 * time.Minute}).Sweep(ctx)
	if err != nil {
		t.Fatalf("housekeeping: %v", err)
	}
	return rep
}

// Setelah outbox dibersihkan (TTL): event baru tetap bisa di-replay, klien dengan id sebelum watermark
// menerima "reset" (setelah sisa event yang ada), dan klien tepat di watermark atau lebih baru tidak.
func TestRealtimeReplayAfterOutboxPurge(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	e.setRule("posts", "view", "@public")
	startRealtime(e)

	probe := e.sse("posts", nil)
	var ids []int64
	for _, title := range []string{"a", "b", "c", "d"} {
		e.do("POST", "/api/collections/posts/records", map[string]any{"title": title})
		ids = append(ids, probe.next().ID)
	}
	a, b, c, d := ids[0], ids[1], ids[2], ids[3]

	rep := purgeOutbox(t, e, b)
	if rep.Counts[housekeeping.StepOutbox] < 2 {
		t.Fatalf("outbox lama tidak terhapus: %v", rep.Counts)
	}
	var left int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _realtime_outbox WHERE id <= $1`, b).Scan(&left); err != nil || left != 0 {
		t.Fatalf("baris lama tersisa: %d %v", left, err)
	}

	// Tepat di watermark: semua setelahnya masih ada, replay lengkap tanpa reset.
	at := e.sse("posts", map[string]string{"Last-Event-ID": strconv.FormatInt(b, 10)})
	for _, want := range []int64{c, d} {
		if ev := at.next(); ev.ID != want || ev.Data["replay"] != true {
			t.Fatalf("replay di watermark: %+v, want id %d", ev, want)
		}
	}
	at.none()

	// Sebelum watermark: sisa event tetap dikirim, lalu reset.
	old := e.sse("posts", map[string]string{"Last-Event-ID": strconv.FormatInt(a, 10)})
	for _, want := range []int64{c, d} {
		if ev := old.next(); ev.ID != want || ev.Data["replay"] != true {
			t.Fatalf("replay sebelum watermark: %+v, want id %d", ev, want)
		}
	}
	if ev := old.next(); ev.Event != "reset" || ev.Data["reason"] != "replay_incomplete" {
		t.Fatalf("seharusnya reset: %+v", ev)
	}

	// Id terbaru: tidak ada yang perlu di-replay, tidak ada reset; event baru tetap live dan replayable.
	cur := e.sse("posts", map[string]string{"Last-Event-ID": strconv.FormatInt(d, 10)})
	cur.none()
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "e"})
	live := cur.next()
	if live.Data["replay"] != nil || live.Data["record"].(map[string]any)["title"] != "e" {
		t.Fatalf("live: %+v", live)
	}
	again := e.sse("posts", map[string]string{"Last-Event-ID": strconv.FormatInt(d, 10)})
	if ev := again.next(); ev.ID != live.ID || ev.Data["replay"] != true {
		t.Fatalf("replay event baru: %+v", ev)
	}
	again.none()

	// Watermark tidak turun: pembersihan kedua yang tidak menghapus apa pun tidak mengubahnya.
	var wm string
	if err := e.pool.QueryRow(context.Background(), `SELECT value #>> '{}' FROM _settings WHERE key = 'realtime.outbox_purged_through'`).Scan(&wm); err != nil || wm != strconv.FormatInt(b, 10) {
		t.Fatalf("watermark = %q (%v), want %d", wm, err, b)
	}
}
