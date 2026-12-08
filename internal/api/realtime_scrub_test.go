package api_test

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// Nilai field di baris outbox lama harus ikut aturan skema terkini: field yang kemudian
// di-hidden atau dihapus tidak boleh tersisa (di database maupun lewat replay), field yang
// di-rename ikut nama baru, dan field yang tidak disentuh tidak berubah.
func TestOutboxScrubsFieldOnSchemaChange(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	if code, b := e.do("POST", "/api/collections/posts/records", map[string]any{
		"title": "judul", "status": "draft", "views": 7,
	}); code != 200 && code != 201 {
		t.Fatalf("create: %d %v", code, b)
	}
	data := func() map[string]any {
		t.Helper()
		rows := e.outbox("posts")
		if len(rows) != 1 {
			t.Fatalf("outbox: %+v", rows)
		}
		return rows[0].Data
	}
	if data()["title"] != "judul" || data()["views"] == nil {
		t.Fatalf("awal: %v", data())
	}

	// 1. Field menjadi hidden → nilainya hilang dari outbox, field lain utuh.
	if code, b := e.do("PATCH", "/api/admin/collections/posts/fields/title", map[string]any{"name": "title", "type": "text", "required": true, "hidden": true}); code != 200 {
		t.Fatalf("hide: %d %v", code, b)
	}
	if _, ok := data()["title"]; ok || data()["views"] == nil || data()["status"] != "draft" {
		t.Fatalf("setelah hidden: %v", data())
	}
	if strings.Contains(e.outboxDump(), "judul") {
		t.Fatal("nilai field hidden masih ada di outbox")
	}

	// 2. Rename field → kunci di outbox ikut nama baru.
	if code, b := e.do("PATCH", "/api/admin/collections/posts/fields/views", map[string]any{"name": "dilihat", "type": "number"}); code != 200 {
		t.Fatalf("rename: %d %v", code, b)
	}
	if _, ok := data()["views"]; ok || data()["dilihat"] == nil {
		t.Fatalf("setelah rename: %v", data())
	}

	// 3. Hapus field → nilainya hilang dari outbox.
	if code, b := e.do("DELETE", "/api/admin/collections/posts/fields/status?confirm=posts", nil); code != 200 && code != 204 {
		t.Fatalf("drop: %d %v", code, b)
	}
	if _, ok := data()["status"]; ok || data()["dilihat"] == nil {
		t.Fatalf("setelah drop: %v", data())
	}

	// 4. Nama field yang sama dipakai lagi tidak menghidupkan nilai lama.
	if code, b := e.do("POST", "/api/admin/collections/posts/fields", map[string]any{"name": "status", "type": "text"}); code != 201 {
		t.Fatalf("re-add: %d %v", code, b)
	}
	if _, ok := data()["status"]; ok {
		t.Fatalf("nilai lama hidup lagi: %v", data())
	}
}

// Replay lewat SSE memakai baris outbox yang sama: setelah field di-hidden, event lama yang
// dikirim ulang tidak lagi membawa nilainya; field yang di-rename muncul dengan nama baru.
func TestRealtimeReplayAfterFieldHidden(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	startRealtime(e)
	// Event pertama hanya jangkar Last-Event-ID (id harus ada di outbox).
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "jangkar"})
	if code, b := e.do("POST", "/api/collections/posts/records", map[string]any{"title": "rahasia-lama", "views": 3}); code != 200 && code != 201 {
		t.Fatalf("create: %d %v", code, b)
	}
	var anchor int64
	var id string
	if err := e.pool.QueryRow(context.Background(), `SELECT min(id) FROM _realtime_outbox WHERE collection = 'posts'`).Scan(&anchor); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(context.Background(), `SELECT record_id::text FROM _realtime_outbox WHERE collection = 'posts' AND id > $1`, anchor).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if code, b := e.do("PATCH", "/api/admin/collections/posts/fields/title", map[string]any{"name": "title", "type": "text", "required": true, "hidden": true}); code != 200 {
		t.Fatalf("hide: %d %v", code, b)
	}
	if code, b := e.do("PATCH", "/api/admin/collections/posts/fields/views", map[string]any{"name": "dilihat", "type": "number"}); code != 200 {
		t.Fatalf("rename: %d %v", code, b)
	}
	// Sambung ulang dari jangkar: replay membawa data terbaru (tanpa title).
	c := e.sse("posts/"+id, map[string]string{"X-Test-Superuser": "1", "Last-Event-ID": strconv.FormatInt(anchor, 10)})
	ev := c.next()
	rec, _ := ev.Data["record"].(map[string]any)
	if rec == nil {
		t.Fatalf("replay: %+v", ev)
	}
	if _, ok := rec["title"]; ok || rec["dilihat"] == nil {
		t.Fatalf("replay setelah skema berubah: %v", rec)
	}
	if strings.Contains(fmt.Sprint(ev.Data), "rahasia-lama") {
		t.Fatal("nilai field hidden terkirim lewat replay")
	}
}

// Satu PATCH yang sekaligus menyembunyikan dan me-rename field membuang nilainya (bukan
// memindahkannya ke nama baru). Dry-run tidak menyentuh outbox; collection lain tidak ikut.
func TestOutboxScrubScope(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	e.do("POST", "/api/admin/collections", map[string]any{"name": "notes"})
	e.do("POST", "/api/admin/collections/notes/fields", map[string]any{"name": "title", "type": "text"})
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "p"})
	e.do("POST", "/api/collections/notes/records", map[string]any{"title": "n"})

	// Dry-run: tidak ada perubahan.
	if code, b := e.do("PATCH", "/api/admin/collections/posts/fields/title?dryRun=true", map[string]any{"name": "title", "type": "text", "required": true, "hidden": true}); code != 200 {
		t.Fatalf("dry-run: %d %v", code, b)
	}
	if e.outbox("posts")[0].Data["title"] != "p" {
		t.Fatal("dry-run menyentuh outbox")
	}

	// Hidden + rename sekaligus → nilai dibuang, tidak muncul di nama baru.
	if code, b := e.do("PATCH", "/api/admin/collections/posts/fields/title", map[string]any{"name": "judul", "type": "text", "required": true, "hidden": true}); code != 200 {
		t.Fatalf("hide+rename: %d %v", code, b)
	}
	d := e.outbox("posts")[0].Data
	if _, ok := d["title"]; ok {
		t.Fatalf("kunci lama tersisa: %v", d)
	}
	if _, ok := d["judul"]; ok {
		t.Fatalf("nilai hidden pindah ke nama baru: %v", d)
	}
	// Collection lain dengan nama field sama tidak tersentuh.
	if e.outbox("notes")[0].Data["title"] != "n" {
		t.Fatal("outbox collection lain ikut berubah")
	}
}
