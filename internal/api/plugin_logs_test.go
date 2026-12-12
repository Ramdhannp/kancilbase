package api_test

import (
	"context"
	"fmt"
	"net/url"
	"testing"
	"time"
)

func seedPayments(t *testing.T, e *testEnv) {
	t.Helper()
	ctx := context.Background()
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	rows := []struct {
		plugin, order, status, check string
		amount                       int
		ref                          any
		day                          int
	}{
		{"midtrans", "INV-001", "paid", "verified", 150000, "mt-1", 0},
		{"midtrans", "INV-002", "pending", "none", 90000, nil, 1},
		{"midtrans", "INV-003", "failed", "invalid_signature", 70000, "mt-3", 2},
		{"xendit", "INV-004", "paid", "verified", 250000, "xd-4", 3},
		{"xendit", "INV-005", "expired", "none", 10000, "xd-5", 4},
		{"xendit", "ORD_50%", "pending", "invalid_signature", 20000, nil, 5},
	}
	for _, r := range rows {
		paid := any(nil)
		if r.status == "paid" {
			paid = base.AddDate(0, 0, r.day)
		}
		if _, err := e.pool.Exec(ctx, `INSERT INTO _payment_transactions (plugin, order_id, amount, method, status, callback_check, provider_ref, created_at, updated_at, paid_at, message)
			VALUES ($1,$2,$3,'QRIS',$4,$5,$6,$7,$7,$8,'kode 123456789 dicoba')`, r.plugin, r.order, r.amount, r.status, r.check, r.ref, base.AddDate(0, 0, r.day), paid); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPaymentLogs(t *testing.T) {
	e := newEnv(t)
	seedPayments(t, e)
	get := func(qs url.Values) map[string]any {
		t.Helper()
		code, body := e.do("GET", "/api/admin/plugins/logs/payments?"+qs.Encode(), nil)
		if code != 200 {
			t.Fatalf("%v: %d %v", qs, code, body)
		}
		return body
	}
	body := get(nil)
	items := body["items"].([]any)
	if len(items) != 6 || body["totalItems"] != float64(6) || body["page"] != float64(1) || body["perPage"] != float64(20) || body["totalPages"] != float64(1) {
		t.Fatalf("semua: %v", body)
	}
	if first := items[0].(map[string]any); first["orderId"] != "ORD_50%" || first["rejected"] != true {
		t.Errorf("urut terbaru dulu + ditandai ditolak: %v", first)
	}
	if msg := items[0].(map[string]any)["message"]; msg != "kode *** dicoba" {
		t.Errorf("angka panjang harus disamarkan: %v", msg)
	}
	sum := body["summary"].(map[string]any)
	by := sum["byStatus"].(map[string]any)
	if sum["total"] != float64(6) || sum["rejectedCallbacks"] != float64(2) || by["paid"] != float64(2) || by["pending"] != float64(2) || by["refunded"] != float64(0) {
		t.Errorf("summary: %v", sum)
	}

	// Saringan provider + status: summary memakai saringan selain status.
	body = get(url.Values{"provider": {"xendit"}, "status": {"paid"}})
	if body["totalItems"] != float64(1) || body["items"].([]any)[0].(map[string]any)["orderId"] != "INV-004" {
		t.Errorf("provider+status: %v", body)
	}
	if s := body["summary"].(map[string]any); s["total"] != float64(3) || s["byStatus"].(map[string]any)["expired"] != float64(1) {
		t.Errorf("summary tidak ikut saringan status: %v", s)
	}
	// Rentang waktu: tanggal "to" inklusif sepanjang hari.
	body = get(url.Values{"from": {"2026-12-02"}, "to": {"2026-12-03"}})
	if body["totalItems"] != float64(2) {
		t.Errorf("rentang: %v", body["totalItems"])
	}
	body = get(url.Values{"from": {"2026-12-02T00:00:00Z"}, "to": {"2026-12-02T10:00:00Z"}})
	if body["totalItems"] != float64(1) {
		t.Errorf("rentang RFC3339: %v", body["totalItems"])
	}
	// q: nomor pesanan atau id penyedia; wildcard LIKE milik pengguna tidak berlaku.
	if b := get(url.Values{"q": {"mt-"}}); b["totalItems"] != float64(2) {
		t.Errorf("q provider_ref: %v", b["totalItems"])
	}
	if b := get(url.Values{"q": {"%"}}); b["totalItems"] != float64(1) {
		t.Errorf("q harus literal: %v", b["totalItems"])
	}
	if b := get(url.Values{"q": {"inv-00"}}); b["totalItems"] != float64(5) {
		t.Errorf("q tidak peka huruf: %v", b["totalItems"])
	}
	// Paginasi sisi server.
	b1 := get(url.Values{"perPage": {"4"}})
	b2 := get(url.Values{"perPage": {"4"}, "page": {"2"}})
	b3 := get(url.Values{"perPage": {"4"}, "page": {"3"}})
	if len(b1["items"].([]any)) != 4 || len(b2["items"].([]any)) != 2 || len(b3["items"].([]any)) != 0 || b1["totalPages"] != float64(2) {
		t.Errorf("paginasi: %v %v %v", len(b1["items"].([]any)), len(b2["items"].([]any)), len(b3["items"].([]any)))
	}
	if b1["items"].([]any)[3].(map[string]any)["id"] == b2["items"].([]any)[0].(map[string]any)["id"] {
		t.Error("halaman tumpang tindih")
	}
	for _, qs := range []string{"status=hilang", "provider=Bad%20Name", "from=kemarin", "page=0", "perPage=101", "perPage=abc", "to=2026-13-01"} {
		if code, _ := e.do("GET", "/api/admin/plugins/logs/payments?"+qs, nil); code != 400 {
			t.Errorf("%s: %d", qs, code)
		}
	}
	// Tidak ada kunci atau data rahasia di respons.
	for _, k := range []string{"serverKey", "server_key", "signature", "secret", "token"} {
		for key := range items[0].(map[string]any) {
			if key == k {
				t.Errorf("field terlarang %s", k)
			}
		}
	}
	if code, _ := e.anon("GET", "/api/admin/plugins/logs/payments", nil); code != 401 {
		t.Errorf("anon: %d", code)
	}
}

func TestOTPLogs(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	hash := func(i int) string { return fmt.Sprintf("%064x", i+1) }
	type row struct {
		provider, masked, purpose, status, msg string
		attempts                               int
	}
	rows := []row{
		{"fonnte", "+62857****2681", "login", "verified", "", 1},
		{"fonnte", "+62812****0099", "register", "sent", "", 0},
		{"wablas", "+62857****2681", "reset", "failed", "Kode salah 3 kali", 3},
		{"wablas", "+62811****1234", "login", "rate_limited", "Terlalu sering meminta kode 998877", 0},
		{"twilio", "+62899****5555", "login", "send_failed", "Provider menolak", 0},
	}
	for i, r := range rows {
		fin := any(base.AddDate(0, 0, i))
		if r.status == "sent" {
			fin = nil
		}
		msg := any(nil)
		if r.msg != "" {
			msg = r.msg
		}
		if _, err := e.pool.Exec(ctx, `INSERT INTO _otp_logs (provider, phone_masked, phone_hash, purpose, status, attempts, message, created_at, finished_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, r.provider, r.masked, hash(i), r.purpose, r.status, r.attempts, msg, base.AddDate(0, 0, i), fin); err != nil {
			t.Fatal(err)
		}
	}
	get := func(qs url.Values) map[string]any {
		t.Helper()
		code, body := e.do("GET", "/api/admin/plugins/logs/otp?"+qs.Encode(), nil)
		if code != 200 {
			t.Fatalf("%v: %d %v", qs, code, body)
		}
		return body
	}
	body := get(nil)
	items := body["items"].([]any)
	if len(items) != 5 || body["totalItems"] != float64(5) {
		t.Fatalf("semua: %v", body)
	}
	for _, it := range items {
		m := it.(map[string]any)
		for _, bad := range []string{"code", "otp", "codeHash", "phoneHash", "phone_hash", "phone"} {
			if _, ok := m[bad]; ok {
				t.Errorf("field terlarang %s: %v", bad, m)
			}
		}
		if p := m["phoneMasked"].(string); len(p) < 10 || p[6:10] != "****" {
			t.Errorf("nomor tidak tersamar: %v", p)
		}
	}
	if msg := items[1].(map[string]any)["message"]; msg != "Terlalu sering meminta kode ***" {
		t.Errorf("pesan: %v", msg)
	}
	sum := body["summary"].(map[string]any)
	by := sum["byStatus"].(map[string]any)
	if sum["total"] != float64(5) || by["sent"] != float64(1) || by["expired"] != float64(0) || by["rate_limited"] != float64(1) {
		t.Errorf("summary: %v", sum)
	}
	if b := get(url.Values{"provider": {"wablas"}}); b["totalItems"] != float64(2) {
		t.Errorf("provider: %v", b["totalItems"])
	}
	if b := get(url.Values{"status": {"failed"}, "provider": {"wablas"}}); b["totalItems"] != float64(1) {
		t.Errorf("status: %v", b["totalItems"])
	}
	if b := get(url.Values{"purpose": {"login"}}); b["totalItems"] != float64(3) {
		t.Errorf("purpose: %v", b["totalItems"])
	}
	if b := get(url.Values{"q": {"2681"}}); b["totalItems"] != float64(2) {
		t.Errorf("q: %v", b["totalItems"])
	}
	if b := get(url.Values{"from": {"2026-12-03"}}); b["totalItems"] != float64(3) {
		t.Errorf("from: %v", b["totalItems"])
	}
	b1 := get(url.Values{"perPage": {"2"}, "page": {"3"}})
	if len(b1["items"].([]any)) != 1 || b1["totalPages"] != float64(3) {
		t.Errorf("paginasi: %v", b1)
	}
	for _, qs := range []string{"status=x", "purpose=x", "perPage=0"} {
		if code, _ := e.do("GET", "/api/admin/plugins/logs/otp?"+qs, nil); code != 400 {
			t.Errorf("%s: %d", qs, code)
		}
	}
	if code, _ := e.anon("GET", "/api/admin/plugins/logs/otp", nil); code != 401 {
		t.Errorf("anon: %d", code)
	}
}
