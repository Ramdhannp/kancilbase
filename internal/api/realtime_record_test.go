package api_test

import (
	"context"
	"strconv"
	"testing"
	"time"
)

// Record dihapus selagi klien terputus: sambung ulang dengan Last-Event-ID tetap diterima (bukan 404),
// event delete dikirim ulang, lalu stream ditutup "record_deleted". Klien yang tidak boleh melihat
// record itu tetap mendapat 404 (keberadaannya tidak bocor).
func TestRealtimeReconnectToRecordDeletedWhileAway(t *testing.T) {
	e := newEnv(t)
	alice, bob := seedRead(e)
	e.setRule("posts", "view", `status = "published" || owner = @request.auth.id`)
	startRealtime(e)

	_, list := e.do("GET", listPath(`title = "Draft Alice"`), nil)
	id := list["items"].([]any)[0].(map[string]any)["id"].(string)
	topic := "posts/" + id
	asAlice := func(lastID int64) map[string]string {
		h := map[string]string{userHeader: alice}
		if lastID > 0 {
			h["Last-Event-ID"] = strconv.FormatInt(lastID, 10)
		}
		return h
	}

	c := e.sse(topic, asAlice(0))
	if code, _ := e.do("PATCH", "/api/collections/posts/records/"+id, map[string]any{"views": 4}); code != 200 {
		t.Fatal("update")
	}
	last := c.next()
	if last.Data["action"] != "update" || last.ID == 0 {
		t.Fatalf("update: %+v", last)
	}
	c.resp.Body.Close() // klien terputus
	if code, _ := e.do("DELETE", "/api/collections/posts/records/"+id, nil); code != 204 && code != 200 {
		t.Fatal("hapus")
	}
	var delID int64
	if err := e.pool.QueryRow(context.Background(), `SELECT max(id) FROM _realtime_outbox WHERE action = 'delete' AND record_id = $1`, id).Scan(&delID); err != nil || delID <= last.ID {
		t.Fatalf("id delete: %d (%v)", delID, err)
	}

	// Tanpa Last-Event-ID, atau sudah menerima delete-nya: record memang tidak ada → 404.
	for name, h := range map[string]map[string]string{"tanpa id": asAlice(0), "sudah lihat delete": asAlice(delID)} {
		if code, _ := e.send("GET", "/api/realtime?topics="+topic, nil, h); code != 404 {
			t.Fatalf("%s: %d", name, code)
		}
	}
	// Yang tidak boleh melihat draft itu: 404 walau Last-Event-ID dikirim (snapshot ditolak rule view).
	for name, h := range map[string]map[string]string{
		"bob": {userHeader: bob, "Last-Event-ID": strconv.FormatInt(last.ID, 10)}, "anonim": {"Last-Event-ID": strconv.FormatInt(last.ID, 10)},
	} {
		if code, _ := e.send("GET", "/api/realtime?topics="+topic, nil, h); code != 404 {
			t.Fatalf("%s: %d", name, code)
		}
	}

	// Alice menyambung ulang: event delete dikirim ulang, lalu stream ditutup.
	back := e.sse(topic, asAlice(last.ID))
	ev := back.next()
	if ev.Event != "posts" || ev.Data["action"] != "delete" || ev.Data["replay"] != true || ev.ID != delID ||
		ev.Data["record"].(map[string]any)["id"] != id {
		t.Fatalf("replay delete: %+v", ev)
	}
	back.wantDisconnect("record_deleted")

	// Dengan topik collection juga: delete dikirim sekali, topik record dilepas, stream tetap jalan.
	mixed := e.sse("posts,"+topic, asAlice(last.ID))
	if ev := mixed.next(); ev.Data["action"] != "delete" || ev.ID != delID {
		t.Fatalf("mixed replay: %+v", ev)
	}
	if code, _ := e.do("POST", "/api/collections/posts/records", map[string]any{"title": "Baru", "status": "published", "owner": alice}); code != 200 {
		t.Fatal("buat baru")
	}
	if ev := mixed.next(); ev.Data["action"] != "create" || ev.Data["replay"] == true {
		t.Fatalf("event live setelah replay: %+v", ev)
	}
	var n int
	for i := 0; i < 100; i++ {
		_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _realtime_connections WHERE topics = ARRAY['posts']`).Scan(&n)
		if n == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n != 1 {
		t.Fatalf("koneksi dengan topik tersisa hanya posts: %d", n)
	}
}
