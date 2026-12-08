package api_test

import (
	"context"
	"testing"
)

// Tabel plugin dan log-nya adalah tabel sistem: tidak muncul sebagai collection dan tidak bisa dibaca atau ditulis
// lewat API collection/record (konfigurasi plugin hanya lewat API admin plugin), bahkan oleh
// superuser, dan collection bernama sama tidak bisa dibuat.
func TestPluginsTableIsNotACollection(t *testing.T) {
	e := newEnv(t)
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO _plugins (name, version, config) VALUES ('midtrans', '0.5.0', '{"server_key": "rahasia-123"}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO _payment_transactions (plugin, order_id, amount, method) VALUES ('midtrans', 'INV-1', 1000, 'QRIS')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO _otp_logs (provider, phone_masked, phone_hash, purpose) VALUES ('fonnte', '+62857****2681', repeat('a', 64), 'login')`); err != nil {
		t.Fatal(err)
	}

	code, body := e.do("GET", "/api/admin/collections", nil)
	if code != 200 {
		t.Fatalf("list: %d %v", code, body)
	}
	tables := []string{"_plugins", "_otp_logs", "_payment_transactions"}
	for _, c := range body["items"].([]any) {
		for _, name := range tables {
			if c.(map[string]any)["name"] == name {
				t.Errorf("%s tidak boleh terdaftar sebagai collection", name)
			}
		}
	}

	for _, name := range tables {
		for _, req := range []struct{ method, path string }{
			{"GET", "/api/collections/" + name + "/records"},
			{"GET", "/api/admin/collections/" + name},
		} {
			if code, body := e.do(req.method, req.path, nil); code != 404 {
				t.Errorf("%s %s: %d %v, harus 404", req.method, req.path, code, body)
			}
		}
		if code, _ := e.do("POST", "/api/collections/"+name+"/records", map[string]any{"name": "x", "version": "1.0.0"}); code != 404 {
			t.Errorf("tulis lewat API record %s: %d, harus 404", name, code)
		}
		var n int
		if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM `+name).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: baris tidak boleh berubah: %d %v", name, n, err)
		}

		// Nama collection yang bertabrakan dengan tabel sistem ditolak.
		code, body := e.do("POST", "/api/admin/collections", map[string]any{"name": name, "type": "base"})
		if code < 400 || code >= 500 {
			t.Errorf("buat collection %s: %d %v, harus ditolak", name, code, body)
		}
		var cols int
		if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _collections WHERE name = $1`, name).Scan(&cols); err != nil || cols != 0 {
			t.Errorf("_collections tidak boleh memuat %s: %d %v", name, cols, err)
		}
	}
}
