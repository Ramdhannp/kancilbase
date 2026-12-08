package api_test

import (
	"context"
	"testing"
)

// _plugins adalah tabel sistem: tidak muncul sebagai collection dan tidak bisa dibaca atau ditulis
// lewat API collection/record (konfigurasi plugin hanya lewat API admin plugin), bahkan oleh
// superuser, dan collection bernama sama tidak bisa dibuat.
func TestPluginsTableIsNotACollection(t *testing.T) {
	e := newEnv(t)
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO _plugins (name, version, config) VALUES ('midtrans', '0.5.0', '{"server_key": "rahasia-123"}')`); err != nil {
		t.Fatal(err)
	}

	code, body := e.do("GET", "/api/admin/collections", nil)
	if code != 200 {
		t.Fatalf("list: %d %v", code, body)
	}
	for _, c := range body["items"].([]any) {
		if c.(map[string]any)["name"] == "_plugins" {
			t.Error("_plugins tidak boleh terdaftar sebagai collection")
		}
	}

	for _, req := range []struct{ method, path string }{
		{"GET", "/api/collections/_plugins/records"},
		{"GET", "/api/admin/collections/_plugins"},
	} {
		if code, body := e.do(req.method, req.path, nil); code != 404 {
			t.Errorf("%s %s: %d %v, harus 404", req.method, req.path, code, body)
		}
	}
	if code, _ := e.do("POST", "/api/collections/_plugins/records", map[string]any{"name": "x", "version": "1.0.0"}); code != 404 {
		t.Errorf("tulis lewat API record: %d, harus 404", code)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _plugins`).Scan(&n); err != nil || n != 1 {
		t.Errorf("baris tidak boleh berubah: %d %v", n, err)
	}

	// Nama collection yang bertabrakan dengan tabel sistem ditolak.
	code, body = e.do("POST", "/api/admin/collections", map[string]any{"name": "_plugins", "type": "base"})
	if code < 400 || code >= 500 {
		t.Errorf("buat collection _plugins: %d %v, harus ditolak", code, body)
	}
	var cols int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _collections WHERE name = '_plugins'`).Scan(&cols); err != nil || cols != 0 {
		t.Errorf("_collections tidak boleh memuat _plugins: %d %v", cols, err)
	}
}
