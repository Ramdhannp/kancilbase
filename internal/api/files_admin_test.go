package api_test

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestAdminListFiles(t *testing.T) {
	e := newAttachEnv(t)
	ctx := context.Background()

	// a: attached (dipasang ke record products), b: pending, c: pending_delete via update record.
	a := e.uploadAs(asUser(userA))
	code, rec := e.as(userA, "POST", "/api/collections/products/records", map[string]any{"title": "Kopi", "foto": a})
	if code != 200 {
		t.Fatalf("record: %d %v", code, rec)
	}
	b := e.uploadAs(asUser(userB))
	c := e.uploadAs(asUser(userA))
	if code, out := e.as(userA, "POST", "/api/collections/products/records", map[string]any{"title": "Teh", "foto": c}); code != 200 {
		t.Fatalf("record c: %d %v", code, out)
	}
	if code, out := e.as(userA, "DELETE", "/api/collections/products/records/"+firstID(t, e, "Teh"), nil); code != 200 && code != 204 {
		t.Fatalf("hapus record: %d %v", code, out)
	}
	e.wantState(c, "pending_delete")
	// Ubah satu berkas jadi driver postgres supaya ringkasan per driver terlihat.
	if _, err := e.pool.Exec(ctx, `UPDATE _files SET storage_driver = 'postgres', storage_key = NULL WHERE id = $1`, b); err != nil {
		t.Fatal(err)
	}

	list := func(qs url.Values) map[string]any {
		t.Helper()
		code, body := e.do("GET", "/api/admin/files?"+qs.Encode(), nil)
		if code != 200 {
			t.Fatalf("%v: %d %v", qs, code, body)
		}
		return body
	}
	ids := func(body map[string]any) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, it := range body["items"].([]any) {
			m := it.(map[string]any)
			out[m["id"].(string)] = m
		}
		return out
	}
	body := list(nil)
	got := ids(body)
	if len(got) != 3 || body["totalItems"] != float64(3) || body["page"] != float64(1) || body["perPage"] != float64(20) {
		t.Fatalf("semua: %v", body)
	}
	fa := got[a]
	if fa["status"] != "attached" || fa["driver"] != "local" || fa["mimeType"] != "image/png" || fa["sizeBytes"] != float64(len(pngBytes)) ||
		fa["targetCollection"] != "products" || fa["targetField"] != "foto" || fa["originalName"] == "" || fa["createdAt"] == nil || fa["attachedAt"] == nil {
		t.Errorf("metadata: %v", fa)
	}
	if o, _ := fa["record"].(map[string]any); o == nil || o["collection"] != "products" || o["field"] != "foto" || o["id"] != rec["id"] {
		t.Errorf("record pemilik: %v", fa["record"])
	}
	if up, _ := fa["uploadedBy"].(map[string]any); up == nil || up["id"] != userA {
		t.Errorf("uploadedBy: %v", fa["uploadedBy"])
	}
	if got[b]["record"] != nil || got[b]["status"] != "pending" || got[c]["record"] != nil || got[c]["deleteRequestedAt"] == nil {
		t.Errorf("pending/pending_delete tanpa pemilik: %v %v", got[b], got[c])
	}

	// Tidak ada storage key, nama tersimpan, atau URL di daftar.
	raw, _ := json.Marshal(body)
	for _, bad := range []string{"storage_key", "storageKey", "storedName", "stored_name", "signature", "expires", "/api/files/"} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("daftar memuat %q: %s", bad, raw)
		}
	}
	var storedKey string
	_ = e.pool.QueryRow(ctx, `SELECT storage_key FROM _files WHERE id = $1`, a).Scan(&storedKey)
	if storedKey == "" || strings.Contains(string(raw), storedKey) {
		t.Errorf("storage key bocor (%q)", storedKey)
	}

	// Ringkasan: per status dan driver (jumlah + ukuran), saringan selain status.
	sum := body["summary"].(map[string]any)
	st := sum["byStatus"].(map[string]any)
	dr := sum["byDriver"].(map[string]any)
	n := float64(len(pngBytes))
	if sum["total"].(map[string]any)["count"] != float64(3) || sum["total"].(map[string]any)["bytes"] != 3*n ||
		st["attached"].(map[string]any)["count"] != float64(1) || st["pending"].(map[string]any)["bytes"] != n || st["deleted"].(map[string]any)["count"] != float64(0) ||
		dr["local"].(map[string]any)["count"] != float64(2) || dr["postgres"].(map[string]any)["bytes"] != n || dr["s3"].(map[string]any)["count"] != float64(0) {
		t.Errorf("summary: %v", sum)
	}

	// Saringan.
	if b := list(url.Values{"status": {"attached"}}); b["totalItems"] != float64(1) || ids(b)[a] == nil {
		t.Errorf("status: %v", b["items"])
	} else if s := b["summary"].(map[string]any)["total"].(map[string]any)["count"]; s != float64(3) {
		t.Errorf("summary tidak boleh ikut saringan status: %v", s)
	}
	if r := list(url.Values{"driver": {"postgres"}}); r["totalItems"] != float64(1) || b2s(r) != b {
		t.Errorf("driver: %v", r["items"])
	}
	if b := list(url.Values{"collection": {"products"}, "field": {"foto"}}); b["totalItems"] != float64(3) {
		t.Errorf("collection+field: %v", b["totalItems"])
	}
	if b := list(url.Values{"collection": {"lain"}}); b["totalItems"] != float64(0) || len(b["items"].([]any)) != 0 || b["totalPages"] != float64(0) {
		t.Errorf("collection tak ada: %v", b)
	}
	if r := list(url.Values{"uploader": {userB}}); r["totalItems"] != float64(1) || b2s(r) != b {
		t.Errorf("uploader: %v", r["items"])
	}
	if b := list(url.Values{"uploader": {"users:" + userA}}); b["totalItems"] != float64(2) {
		t.Errorf("uploader collection:id: %v", b["totalItems"])
	}
	name := fa["originalName"].(string)
	if b := list(url.Values{"q": {strings.ToUpper(name[:3])}}); b["totalItems"] == float64(0) {
		t.Errorf("q: %v", b["totalItems"])
	}
	if b := list(url.Values{"q": {"%"}}); b["totalItems"] != float64(0) {
		t.Errorf("q harus literal: %v", b["totalItems"])
	}
	// Paginasi.
	p1, p2, p3 := list(url.Values{"perPage": {"2"}}), list(url.Values{"perPage": {"2"}, "page": {"2"}}), list(url.Values{"perPage": {"2"}, "page": {"3"}})
	if len(p1["items"].([]any)) != 2 || len(p2["items"].([]any)) != 1 || len(p3["items"].([]any)) != 0 || p1["totalPages"] != float64(2) || p1["totalItems"] != float64(3) {
		t.Errorf("paginasi: %v %v %v", p1, p2, p3)
	}
	for _, qs := range []string{"status=x", "driver=ftp", "uploader=bukan-uuid", "uploader=:" + userA, "page=0", "perPage=500"} {
		if code, _ := e.do("GET", "/api/admin/files?"+qs, nil); code != 400 {
			t.Errorf("%s: %d", qs, code)
		}
	}
	if code, _ := e.anon("GET", "/api/admin/files", nil); code != 401 {
		t.Errorf("anon: %d", code)
	}
	if code, _ := e.as(userA, "GET", "/api/admin/files", nil); code != 401 && code != 403 {
		t.Errorf("pengguna biasa: %d", code)
	}
}

// b2s mengambil id item pertama.
func b2s(body map[string]any) string {
	return body["items"].([]any)[0].(map[string]any)["id"].(string)
}

func firstID(t *testing.T, e *filesEnv, title string) string {
	t.Helper()
	var id string
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM products WHERE title = $1`, title).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
