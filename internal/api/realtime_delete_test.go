package api_test

import (
	"encoding/json"
	"reflect"
	"testing"
)

// Event delete membawa isi terakhir persis seperti yang REST kembalikan sebelum record dihapus:
// semua tipe field (teks, select, angka, bool, json, tanggal, relasi), tanpa field hidden, dan
// untuk event update isi barunya juga sama dengan REST.
func TestRealtimeDeleteMatchesLastRESTRecord(t *testing.T) {
	e := newEnv(t)
	alice, _ := seedRead(e)
	e.setRule("posts", "list", "@public")
	e.setRule("posts", "view", "@public")
	startRealtime(e)

	// Broker menyalurkan outbox secara asinkron (LISTEN/NOTIFY). Langganan ke record baru bisa kalah
	// balapan dengan penyaluran event create-nya sendiri, sehingga event pertama yang diterima adalah
	// create. Pagar: satu langganan koleksi yang sudah aktif sebelum record dibuat; begitu ia menerima
	// create, broker pasti sudah selesai memilih penerima event itu dan langganan record di bawah
	// tidak akan ikut menerimanya.
	barrier := e.sse("posts", nil)

	code, created := e.do("POST", "/api/collections/posts/records", map[string]any{
		"title": "Lengkap", "status": "published", "views": 12.5, "featured": true,
		"meta": map[string]any{"tags": []any{"a", "b"}, "n": 1}, "published_at": "2026-03-04T05:06:07.123456Z",
		"owner": alice, "secret": "rahasia",
	})
	if code != 200 && code != 201 {
		t.Fatalf("create: %d %v", code, created)
	}
	id := created["id"].(string)
	path := "/api/collections/posts/records/" + id
	if ev := barrier.next(); ev.Data["action"] != "create" || ev.Data["record"].(map[string]any)["id"] != id {
		t.Fatalf("event create untuk pagar: %+v", ev)
	}
	c := e.sse("posts/"+id, nil)

	if code, b := e.do("PATCH", path, map[string]any{"views": 13, "secret": "baru"}); code != 200 {
		t.Fatalf("update: %d %v", code, b)
	}
	_, afterUpdate := e.do("GET", path, nil)
	upd := c.next()
	if upd.Data["action"] != "update" || !sameJSON(upd.Data["record"], afterUpdate) {
		t.Fatalf("update != REST:\n event %v\n rest  %v", upd.Data["record"], afterUpdate)
	}

	_, last := e.do("GET", path, nil)
	if code, _ := e.do("DELETE", path, nil); code != 204 {
		t.Fatal("delete")
	}
	del := c.next()
	if del.Data["action"] != "delete" || !sameJSON(del.Data["record"], last) {
		t.Fatalf("delete != REST terakhir:\n event %v\n rest  %v", del.Data["record"], last)
	}
	if _, ok := last["secret"]; ok {
		t.Fatalf("REST membawa field hidden: %v", last)
	}
	if rec := del.Data["record"].(map[string]any); rec["secret"] != nil {
		t.Fatalf("delete membawa field hidden: %v", rec)
	}
	c.wantDisconnect("record_deleted")
}

// sameJSON membandingkan dua nilai setelah dinormalisasi lewat JSON (angka, waktu, map).
func sameJSON(a, b any) bool {
	norm := func(v any) any {
		raw, _ := json.Marshal(v)
		var out any
		_ = json.Unmarshal(raw, &out)
		return out
	}
	return reflect.DeepEqual(norm(a), norm(b))
}

// Hapus yang gagal tidak meninggalkan event: ditolak karena masih dirujuk (409), ditolak hook
// before (transaksi dibatalkan), atau ditolak rule. Tidak ada baris outbox dan tidak ada SSE;
// hapus berikutnya yang berhasil tetap menyiarkan isi terakhirnya.
func TestRealtimeFailedDeleteEmitsNothing(t *testing.T) {
	e := newEnv(t)
	alice, _ := seedRead(e) // alice dirujuk post (owner)
	e.setRule("posts", "view", "@public")
	e.setRule("users", "view", "@public")
	withHooks(e, map[string]string{"block.js": `
onRecordBeforeDelete("posts", (e) => {
  if (e.record.get("title") === "Halo Go") { throw new Error("tidak boleh"); }
  e.next();
});
`})
	startRealtime(e)
	posts := e.sse("posts", nil)
	users := e.sse("users", nil)
	before := len(e.outbox("posts")) + len(e.outbox("users"))

	if code, _ := e.do("DELETE", "/api/collections/users/records/"+alice, nil); code != 409 {
		t.Fatalf("masih dirujuk: %d", code)
	}
	_, list := e.do("GET", listPath(`title = "Halo Go"`), nil)
	blocked := list["items"].([]any)[0].(map[string]any)["id"].(string)
	if code, _ := e.do("DELETE", "/api/collections/posts/records/"+blocked, nil); code == 204 {
		t.Fatal("hook before harus menolak")
	}
	if n := len(e.outbox("posts")) + len(e.outbox("users")); n != before {
		t.Fatalf("hapus gagal menulis outbox: %d → %d", before, n)
	}
	posts.none()
	users.none()

	// Yang berhasil sesudahnya tetap menyiarkan isi terakhir.
	_, other := e.do("GET", listPath(`title != "Halo Go"`), nil)
	ok := other["items"].([]any)[0].(map[string]any)
	if code, _ := e.do("DELETE", "/api/collections/posts/records/"+ok["id"].(string), nil); code != 204 {
		t.Fatal("delete")
	}
	ev := posts.next()
	if ev.Data["action"] != "delete" || ev.Data["record"].(map[string]any)["title"] != ok["title"] {
		t.Fatalf("delete: %+v", ev)
	}
}
