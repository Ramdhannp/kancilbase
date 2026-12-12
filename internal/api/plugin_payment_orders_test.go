package api_test

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/config"
	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/plugins/midtrans"
	"github.com/Ramdhannp/kancilbase/internal/plugins/paykit"
)

// ordersEnv: collection orders (rule view = milik sendiri) + plugin Midtrans memakai
// amount_source=collection. Mengembalikan id pesanan milik "u1" (total 75000) dan jumlah panggilan Snap.
func ordersEnv(t *testing.T, opts midtrans.Options) (*testEnv, string, *atomic.Int32, *atomic.Value) {
	t.Helper()
	e, reg := newPluginEnv(t)
	var calls atomic.Int32
	var gross atomic.Value
	snap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var in struct {
			TD map[string]any `json:"transaction_details"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		gross.Store(in.TD["gross_amount"])
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"token":"tok-ord","redirect_url":"https://contoh.id/bayar"}`))
	}))
	t.Cleanup(snap.Close)
	opts.SnapURL = snap.URL
	if err := reg.Load(midtrans.New(opts)); err != nil {
		t.Fatal(err)
	}
	t.Setenv(plugins.EnvName("midtrans", "server_key"), "SB-Mid-server-ORDkey1")
	t.Setenv(plugins.EnvName("midtrans", "amount_source"), "collection")
	t.Setenv(plugins.EnvName("midtrans", "order_collection"), "orders")
	t.Setenv(plugins.EnvName("midtrans", "order_amount_field"), "total")
	t.Setenv(plugins.EnvName("midtrans", "order_status_field"), "status")
	e.installPlugin("midtrans", midtrans.Version, `{}`, false)
	if st, out := e.do("PATCH", "/api/admin/plugins/midtrans", map[string]any{"enabled": true}); st != 200 {
		t.Fatalf("aktifkan: %d %v", st, out)
	}

	e.do("POST", "/api/admin/collections", map[string]any{"name": "orders"})
	for _, f := range []map[string]any{
		{"name": "total", "type": "number"},
		{"name": "owner", "type": "text"},
		{"name": "status", "type": "select", "options": []string{"unpaid", "paid", "failed", "expired", "refunded"}},
	} {
		if st, out := e.do("POST", "/api/admin/collections/orders/fields", f); st != 201 {
			t.Fatalf("field %v: %d %v", f["name"], st, out)
		}
	}
	e.setRule("orders", "view", `owner = @request.auth.id`)
	st, rec := e.do("POST", "/api/collections/orders/records", map[string]any{"total": 75000, "owner": "u1", "status": "unpaid"})
	if st != 200 {
		t.Fatalf("buat pesanan: %d %v", st, rec)
	}
	return e, rec["id"].(string), &calls, &gross
}

func (e *testEnv) orderStatus(id string) string {
	e.t.Helper()
	var s string
	if err := e.pool.QueryRow(context.Background(), `SELECT status FROM orders WHERE id = $1::uuid`, id).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

func TestPaymentCheckoutReadsAmountAsCallerWithViewRule(t *testing.T) {
	e, orderID, calls, gross := ordersEnv(t, midtrans.Options{})
	e.api.Config = &config.Config{Env: "production"}
	body := []byte(fmt.Sprintf(`{"order_id":%q,"amount":1}`, orderID))
	const url = "/api/plugins/midtrans/checkout"

	if st, _, _ := e.pluginReq("POST", url, body, nil); st != 401 {
		t.Fatalf("anonim = %d", st)
	}
	// Pemilik: ditagih nominal record (75000), bukan amount=1 dari klien, juga di production.
	st, _, out := e.pluginReq("POST", url, body, map[string]string{userHeader: "u1"})
	if st != 201 || !strings.Contains(out, `"amount":75000`) || gross.Load() != float64(75000) {
		t.Fatalf("pemilik: %d %s gross=%v", st, out, gross.Load())
	}
	// Pengguna lain tidak boleh melihat pesanan itu, jadi tidak bisa menagihnya: 404 seperti REST.
	n := calls.Load()
	st, _, out = e.pluginReq("POST", url, body, map[string]string{userHeader: "u2"})
	if st != 404 || !strings.Contains(out, "order_not_found") || calls.Load() != n {
		t.Fatalf("bukan pemilik: %d %s", st, out)
	}
	// Superuser melihat semuanya.
	if st, _, _ := e.pluginReq("POST", url, body, map[string]string{superuserHeader: "1"}); st != 201 {
		t.Fatalf("superuser = %d", st)
	}
	// Tidak ada pesanan, dan id bukan UUID.
	for _, id := range []string{"bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", "bukan-uuid"} {
		b := []byte(fmt.Sprintf(`{"order_id":%q}`, id))
		if st, _, _ := e.pluginReq("POST", url, b, map[string]string{userHeader: "u1"}); st != 404 {
			t.Fatalf("%s = %d", id, st)
		}
	}
}

func TestPaymentClientAmountRejectedInProduction(t *testing.T) {
	e, _, calls, _ := ordersEnv(t, midtrans.Options{})
	t.Setenv(plugins.EnvName("midtrans", "amount_source"), "client")
	body := []byte(`{"order_id":"INV-1","amount":5000}`)
	hdr := map[string]string{userHeader: "u1"}

	e.api.Config = &config.Config{Env: "production"}
	st, _, out := e.pluginReq("POST", "/api/plugins/midtrans/checkout", body, hdr)
	if st != 503 || !strings.Contains(out, "payment_not_configured") || !strings.Contains(out, "KANCIL_ENV=dev") || calls.Load() != 0 {
		t.Fatalf("production: %d %s", st, out)
	}
	e.api.Config = &config.Config{Env: "dev"}
	if st, _, out := e.pluginReq("POST", "/api/plugins/midtrans/checkout", body, hdr); st != 201 {
		t.Fatalf("dev: %d %s", st, out)
	}
}

func TestPaymentCallbackUpdatesOrderThroughRecordPath(t *testing.T) {
	e, orderID, _, _ := ordersEnv(t, midtrans.Options{})
	hdr := map[string]string{userHeader: "u1"}
	st, _, out := e.pluginReq("POST", "/api/plugins/midtrans/checkout", []byte(fmt.Sprintf(`{"order_id":%q}`, orderID)), hdr)
	if st != 201 {
		t.Fatalf("checkout: %d %s", st, out)
	}
	var txID string
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM _payment_transactions WHERE order_id=$1`, orderID).Scan(&txID); err != nil {
		t.Fatal(err)
	}
	sum := sha512.Sum512([]byte(txID + "200" + "75000.00" + "SB-Mid-server-ORDkey1"))
	n := fmt.Sprintf(`{"order_id":%q,"status_code":"200","gross_amount":"75000.00","transaction_status":"settlement","payment_type":"qris","transaction_id":"tx-ord","signature_key":%q}`, txID, hex.EncodeToString(sum[:]))
	before := len(e.outbox("orders"))

	if st, _, o := e.pluginReq("POST", "/api/plugins/midtrans/callback", []byte(n), nil); st != 200 || !strings.Contains(o, `"status":"paid"`) {
		t.Fatalf("callback: %d %s", st, o)
	}
	if got := e.orderStatus(orderID); got != "paid" {
		t.Fatalf("status pesanan = %s", got)
	}
	// Lewat jalur update record: event realtime tertulis di outbox.
	ob := e.outbox("orders")
	if len(ob) != before+1 || ob[len(ob)-1].Action != "update" || ob[len(ob)-1].RecordID != orderID {
		t.Fatalf("outbox = %+v", ob)
	}
	// Callback berulang: tidak ada update kedua.
	if st, _, _ := e.pluginReq("POST", "/api/plugins/midtrans/callback", []byte(n), nil); st != 200 || len(e.outbox("orders")) != before+1 {
		t.Fatalf("callback berulang menulis lagi: %d", st)
	}
	// Pesanan yang sudah paid tidak bisa dibayar lagi.
	st, _, out = e.pluginReq("POST", "/api/plugins/midtrans/checkout", []byte(fmt.Sprintf(`{"order_id":%q}`, orderID)), hdr)
	if st != 409 || !strings.Contains(out, "order_already_paid") {
		t.Fatalf("bayar ulang: %d %s", st, out)
	}
}

func TestPaymentCallbackRateLimitOverHTTP(t *testing.T) {
	e, _, _, _ := ordersEnv(t, midtrans.Options{Limits: paykit.Limits{Max: 2, Window: time.Minute}})
	url := "/api/plugins/midtrans/callback"
	for i := 0; i < 2; i++ {
		if st, _, _ := e.pluginReq("POST", url, []byte(`{}`), nil); st != 400 {
			t.Fatalf("hit %d = %d", i, st) // body kosong: 400, tetapi dihitung
		}
	}
	st, h, out := e.pluginReq("POST", url, []byte(`{}`), nil)
	if st != 429 || !strings.Contains(out, "rate_limited") || h.Get("Retry-After") == "" {
		t.Fatalf("setelah batas: %d %v %s", st, h, out)
	}
}

// Pembatas callback memakai IP klien dari clientip.From: tanpa proxy tepercaya, X-Forwarded-For
// palsu tidak memberi bucket baru; di belakang proxy tepercaya, klien berbeda tidak saling mengunci.
func TestPaymentCallbackRateLimitUsesClientIP(t *testing.T) {
	url := "/api/plugins/midtrans/callback"
	spoof := func(ip string) map[string]string { return map[string]string{"X-Forwarded-For": ip} }

	e, _, _, _ := ordersEnv(t, midtrans.Options{Limits: paykit.Limits{Max: 2, Window: time.Minute}})
	for i, ip := range []string{"198.51.100.1", "198.51.100.2"} {
		if st, _, _ := e.pluginReq("POST", url, []byte(`{}`), spoof(ip)); st != 400 {
			t.Fatalf("hit %d = %d", i, st)
		}
	}
	if st, _, out := e.pluginReq("POST", url, []byte(`{}`), spoof("198.51.100.3")); st != 429 {
		t.Fatalf("X-Forwarded-For dari klien langsung harus diabaikan: %d %s", st, out)
	}

	e, _, _, _ = ordersEnv(t, midtrans.Options{Limits: paykit.Limits{Max: 2, Window: time.Minute}})
	e.behindProxy("127.0.0.0/8,::1/128")
	for i := 0; i < 2; i++ {
		if st, _, _ := e.pluginReq("POST", url, []byte(`{}`), spoof("198.51.100.1")); st != 400 {
			t.Fatalf("klien A hit %d = %d", i, st)
		}
	}
	if st, _, _ := e.pluginReq("POST", url, []byte(`{}`), spoof("198.51.100.1")); st != 429 {
		t.Fatalf("klien A seharusnya dibatasi: %d", st)
	}
	if st, _, out := e.pluginReq("POST", url, []byte(`{}`), spoof("198.51.100.2")); st != 400 {
		t.Fatalf("klien B ikut dibatasi: %d %s", st, out)
	}
}
