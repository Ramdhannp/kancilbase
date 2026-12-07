package api_test

import (
	"context"
	"testing"
	"time"
)

func TestUpdatePartialWithRule(t *testing.T) {
	e := newEnv(t)
	alice, bob := seedRead(e)
	e.setRule("posts", "list", "@public")
	e.setRule("posts", "view", `status = "published" || owner = @request.auth.id`)
	// Hanya pemilik; status tidak boleh diubah ke nilai selain draft/published oleh body, dan
	// pemilik tidak boleh dipindah ke orang lain.
	e.setRule("posts", "update", `@request.auth.id != "" && owner = @request.auth.id && (@request.body.owner = "" || @request.body.owner = @request.auth.id)`)

	_, all := e.do("GET", listPath("owner = '"+alice+"' && status = 'published'"), nil)
	post := all["items"].([]any)[0].(map[string]any)
	path := "/api/collections/posts/records/" + post["id"].(string)
	before := post["updated_at"].(string)
	time.Sleep(5 * time.Millisecond)

	// Partial: hanya views berubah; title tetap.
	code, rec := e.as(alice, "PATCH", path+"?fields=title,views,updated_at", map[string]any{"views": 99})
	if code != 200 || rec["views"].(float64) != 99 || rec["title"] != post["title"] {
		t.Fatalf("partial update: %d %v", code, rec)
	}
	if rec["updated_at"].(string) == before {
		t.Errorf("updated_at must change")
	}
	if _, ok := rec["status"]; ok {
		t.Errorf("fields= not applied: %v", rec)
	}
	// Nilai hidden tidak tersentuh.
	var secret string
	_ = e.pool.QueryRow(context.Background(), `SELECT secret FROM posts WHERE id = $1`, post["id"]).Scan(&secret)
	if secret != "s1" {
		t.Errorf("hidden field changed: %q", secret)
	}

	// Bob melihat (published) tetapi bukan pemilik → 403; data tidak berubah.
	if code, _ := e.as(bob, "PATCH", path, map[string]any{"title": "dibajak"}); code != 403 {
		t.Fatalf("non-owner: %d", code)
	}
	// Alice mencoba memindahkan kepemilikan ke Bob → @request.body menolak → 403.
	if code, _ := e.as(alice, "PATCH", path, map[string]any{"owner": bob}); code != 403 {
		t.Fatalf("owner transfer: %d", code)
	}
	_, now := e.do("GET", path, nil)
	if now["title"] != post["title"] || now["owner"] != alice {
		t.Fatalf("denied update changed data: %v", now)
	}
	// Draft milik alice: bob tidak bisa melihat → 404.
	_, drafts := e.do("GET", listPath("status = 'draft'"), nil)
	draft := "/api/collections/posts/records/" + drafts["items"].([]any)[0].(map[string]any)["id"].(string)
	if code, _ := e.as(bob, "PATCH", draft, map[string]any{"title": "x"}); code != 404 {
		t.Fatalf("no view: %d", code)
	}
	// Anonim: rule butuh login → 401.
	if code, _ := e.anon("PATCH", path, map[string]any{"title": "x"}); code != 401 {
		t.Fatalf("anon: %d", code)
	}
	// Validasi tetap 400; field tidak dikenal / sistem ditolak.
	for _, body := range []map[string]any{{"views": "banyak"}, {"nope": 1}, {"title": nil}, {"status": "arsip"}} {
		if code, b := e.as(alice, "PATCH", path, body); code != 400 {
			t.Errorf("%v: want 400, got %d %v", body, code, b)
		}
	}
	// Body kosong: tetap 200 (hanya updated_at).
	if code, _ := e.as(alice, "PATCH", path, map[string]any{}); code != 200 {
		t.Errorf("empty body: %d", code)
	}
	// Record tidak ada / id tidak valid → 404.
	if code, _ := e.as(alice, "PATCH", "/api/collections/posts/records/bukan-id", map[string]any{"views": 1}); code != 404 {
		t.Errorf("bad id: %d", code)
	}
	// Superuser selalu boleh, termasuk set null pada field opsional.
	if code, b := e.do("PATCH", path, map[string]any{"views": nil}); code != 200 || b["views"] != nil {
		t.Errorf("superuser null: %d %v", code, b)
	}
}
