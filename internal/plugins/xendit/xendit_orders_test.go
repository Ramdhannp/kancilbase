package xendit_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/plugins/paykit"
	"github.com/Ramdhannp/kancilbase/internal/plugins/xendit"
)

type ordersFake struct {
	orders map[string]map[string]any
	sets   []map[string]any
	setErr error
}

func (f *ordersFake) View(_ context.Context, coll, id string, fields []string) (map[string]any, error) {
	if coll != "orders" {
		return nil, plugins.ErrBadCollection
	}
	r, ok := f.orders[id]
	if !ok {
		return nil, plugins.ErrRecordNotFound
	}
	out := map[string]any{}
	for _, k := range fields {
		out[k] = r[k]
	}
	return out, nil
}

func (f *ordersFake) SetFields(_ context.Context, _, id string, v map[string]any) error {
	if f.setErr != nil {
		return f.setErr
	}
	f.sets = append(f.sets, map[string]any{"id": id, "v": v})
	return nil
}

const orderID1 = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"

func collectionEnv(t *testing.T, opts xendit.Options) (*env, *ordersFake) {
	e := newEnv(t, opts)
	t.Setenv(plugins.EnvName("xendit", "amount_source"), "collection")
	t.Setenv(plugins.EnvName("xendit", "order_collection"), "orders")
	t.Setenv(plugins.EnvName("xendit", "order_amount_field"), "total")
	t.Setenv(plugins.EnvName("xendit", "order_status_field"), "status")
	f := &ordersFake{orders: map[string]map[string]any{orderID1: {"total": float64(75000), "status": "unpaid"}}}
	e.records = f
	return e, f
}

func TestInvoiceAmountFromServerIgnoresClient(t *testing.T) {
	e, f := collectionEnv(t, xendit.Options{})
	e.prod = true
	st, out := e.call("invoice", map[string]any{"order_id": orderID1, "amount": 1}, nil)
	if st != 201 || out["amount"] != float64(75000) || e.fake.last["amount"] != float64(75000) {
		t.Fatalf("%d %v kirim=%v", st, out, e.fake.last["amount"])
	}
	if r := e.row(out["id"].(string)); r.amount != 75000 {
		t.Fatalf("baris amount = %d", r.amount)
	}
	// Pesanan tak terlihat: 404 tanpa menyentuh Xendit atau database.
	before, calls := e.rows(), e.fake.calls.Load()
	st, out = e.call("invoice", map[string]any{"order_id": "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", "amount": 75000}, nil)
	if st != 404 || out["data"].(map[string]any)["code"] != "order_not_found" || e.rows() != before || e.fake.calls.Load() != calls {
		t.Fatalf("%d %v", st, out)
	}
	f.orders[orderID1]["status"] = "paid"
	if st, out := e.call("invoice", map[string]any{"order_id": orderID1}, nil); st != 409 || out["data"].(map[string]any)["code"] != "order_already_paid" {
		t.Fatalf("sudah dibayar: %d %v", st, out)
	}
}

func TestInvoiceClientSourceOnlyInDev(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	if st, _ := e.call("invoice", map[string]any{"order_id": "INV-1", "amount": 5000}, nil); st != 201 {
		t.Fatalf("dev = %d", st)
	}
	e.prod = true
	before := e.rows()
	st, out := e.call("invoice", map[string]any{"order_id": "INV-2", "amount": 5000}, nil)
	if st != 503 || out["data"].(map[string]any)["code"] != "payment_not_configured" || !strings.Contains(fmt.Sprint(out["message"]), "KANCIL_ENV=dev") || e.rows() != before {
		t.Fatalf("production: %d %v", st, out)
	}
	t.Setenv(plugins.EnvName("xendit", "amount_source"), "")
	for _, prod := range []bool{false, true} {
		e.prod = prod
		st, out := e.call("invoice", map[string]any{"order_id": "INV-3", "amount": 5000}, nil)
		if st != 503 || out["data"].(map[string]any)["code"] != "payment_not_configured" || !strings.Contains(fmt.Sprint(out["message"]), "amount_source") {
			t.Fatalf("tanpa amount_source prod=%v: %d %v", prod, st, out)
		}
	}
}

// Callback "PAID" hanya dipercaya setelah Xendit sendiri mengonfirmasi.
func TestCallbackReverifiesWithProvider(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	inv := e.invoice("A", 1000)

	// Penyedia setuju: lunas, dan Xendit dipanggil dengan secret key yang benar.
	if st, out := e.cb(notif(inv, "PAID", 1000, nil)); st != 200 || out["status"] != "paid" {
		t.Fatalf("setuju: %d %v", st, out)
	}
	if e.fake.gets.Load() != 1 {
		t.Fatalf("GET konfirmasi = %d", e.fake.gets.Load())
	}
	// Callback berulang: duplikat tidak memanggil Xendit lagi dan tidak mengubah apa pun.
	if st, out := e.cb(notif(inv, "PAID", 1000, nil)); st != 200 || out["status"] != "paid" {
		t.Fatalf("duplikat: %d %v", st, out)
	}
	if e.fake.gets.Load() != 1 {
		t.Fatalf("duplikat memanggil Xendit lagi: %d", e.fake.gets.Load())
	}
}

func TestCallbackProviderDisagreesIsRejected(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	inv := e.invoice("A", 1000)

	// Penyedia bilang masih PENDING padahal callback bilang PAID: callback bertoken tapi dusta.
	e.fake.remote = "PENDING"
	st, out := e.cb(notif(inv, "PAID", 1000, nil))
	if st != 409 || out["data"].(map[string]any)["code"] != "provider_mismatch" {
		t.Fatalf("status beda: %d %v", st, out)
	}
	if r := e.row(inv.id); r.status != "pending" || r.paidAt != nil {
		t.Fatalf("tidak boleh lunas: %+v", r)
	}
	// Nominal di penyedia berbeda dari tagihan kita.
	e.fake.remote = ""
	e.fake.mu.Lock()
	e.fake.invs[inv.invoiceID] = fakeInvoice{externalID: inv.id, amount: 999}
	e.fake.mu.Unlock()
	if st, out := e.cb(notif(inv, "PAID", 1000, nil)); st != 409 {
		t.Fatalf("nominal beda: %d %v", st, out)
	}
	// external_id di penyedia milik transaksi lain.
	e.fake.mu.Lock()
	e.fake.invs[inv.invoiceID] = fakeInvoice{externalID: "cccccccc-cccc-4ccc-8ccc-cccccccccccc", amount: 1000}
	e.fake.mu.Unlock()
	if st, _ := e.cb(notif(inv, "PAID", 1000, nil)); st != 409 {
		t.Fatalf("external_id beda = %d", st)
	}
	// Invoice tidak dikenal Xendit (404).
	e.fake.mu.Lock()
	delete(e.fake.invs, inv.invoiceID)
	e.fake.mu.Unlock()
	if st, _ := e.cb(notif(inv, "PAID", 1000, nil)); st != 409 {
		t.Fatalf("invoice hilang = %d", st)
	}
	if r := e.row(inv.id); r.status != "pending" {
		t.Fatalf("status = %s", r.status)
	}
}

func TestCallbackProviderUnavailableAsksForRetry(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	inv := e.invoice("A", 1000)
	for _, code := range []int{500, 401, 429} {
		e.fake.remoteCode = code
		st, out := e.cb(notif(inv, "PAID", 1000, nil))
		if st != 503 || out["data"].(map[string]any)["code"] != "provider_unavailable" {
			t.Fatalf("GET %d: %d %v", code, st, out)
		}
		if r := e.row(inv.id); r.status != "pending" {
			t.Fatalf("status = %s", r.status)
		}
	}
	// Setelah Xendit pulih, kiriman ulang berhasil.
	e.fake.remoteCode = 0
	if st, out := e.cb(notif(inv, "PAID", 1000, nil)); st != 200 || out["status"] != "paid" {
		t.Fatalf("ulang: %d %v", st, out)
	}
}

func TestCallbackPendingAndForgedTokenSkipProvider(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	inv := e.invoice("A", 1000)
	if st, _ := e.cb(notif(inv, "PENDING", 1000, nil)); st != 200 {
		t.Fatalf("pending = %d", st)
	}
	if st, _ := e.call("callback", notif(inv, "PAID", 1000, nil), tokenHeader("salah-salah-salah")); st != 401 {
		t.Fatalf("token palsu = %d", st)
	}
	if e.fake.gets.Load() != 0 {
		t.Fatalf("Xendit dipanggil %d kali untuk callback pending/palsu", e.fake.gets.Load())
	}
	// Status akhir lain (expired, failed) juga dikonfirmasi.
	e.fake.remote = "EXPIRED"
	if st, out := e.cb(notif(inv, "EXPIRED", 1000, nil)); st != 200 || out["status"] != "expired" || e.fake.gets.Load() != 1 {
		t.Fatalf("expired: %d %v gets=%d", st, out, e.fake.gets.Load())
	}
}

func TestCallbackUpdatesOrderStatus(t *testing.T) {
	e, f := collectionEnv(t, xendit.Options{})
	_, out := e.call("invoice", map[string]any{"order_id": orderID1}, nil)
	inv := invoice{id: out["id"].(string), invoiceID: out["invoice_id"].(string)}

	e.fake.remote = ""
	if st, _ := e.cb(notif(inv, "PAID", 75000, nil)); st != 200 {
		t.Fatalf("callback = %d", st)
	}
	if len(f.sets) != 1 || f.sets[0]["id"] != orderID1 || f.sets[0]["v"].(map[string]any)["status"] != "paid" {
		t.Fatalf("sets = %v", f.sets)
	}
	if st, _ := e.cb(notif(inv, "PAID", 75000, nil)); st != 200 || len(f.sets) != 1 {
		t.Fatalf("duplikat menulis lagi: %v", f.sets)
	}

	// Gagal menulis pesanan membatalkan callback agar Xendit mengulang.
	_, out = e.call("invoice", map[string]any{"order_id": orderID1}, nil)
	f.orders[orderID1]["status"] = "unpaid"
	inv2 := invoice{id: out["id"].(string), invoiceID: out["invoice_id"].(string)}
	f.setErr = errors.New("db pesanan mati")
	if st, _ := e.cb(notif(inv2, "PAID", 75000, nil)); st != 500 {
		t.Fatalf("sinkron gagal = %d", st)
	}
	if r := e.row(inv2.id); r.status != "pending" {
		t.Fatalf("transaksi harus batal ikut: %+v", r)
	}
	f.setErr = nil
	if st, _ := e.cb(notif(inv2, "PAID", 75000, nil)); st != 200 || len(f.sets) != 2 {
		t.Fatalf("ulang: %d sets=%v", st, f.sets)
	}
}

func TestCallbackRateLimitedPerIP(t *testing.T) {
	e := newEnv(t, xendit.Options{Limits: paykit.Limits{Max: 3, Window: time.Minute, InvalidMax: 2, Invalid: time.Minute}})
	e.ip = "203.0.113.7"
	inv := e.invoice("A", 1000)
	for i := 0; i < 3; i++ {
		if st, _ := e.cb(notif(inv, "PENDING", 1000, nil)); st != 200 {
			t.Fatalf("hit %d = %d", i, st)
		}
	}
	if st, out := e.cb(notif(inv, "PENDING", 1000, nil)); st != 429 || out["data"].(map[string]any)["code"] != "rate_limited" {
		t.Fatalf("setelah batas: %d %v", st, out)
	}
	e.ip = "203.0.113.8"
	if st, _ := e.cb(notif(inv, "PENDING", 1000, nil)); st != 200 {
		t.Fatalf("IP lain = %d", st)
	}
	e.ip = "203.0.113.9"
	for i := 0; i < 2; i++ {
		if st, _ := e.call("callback", notif(inv, "PAID", 1000, nil), tokenHeader("token-salah-1234")); st != 401 {
			t.Fatalf("palsu %d = %d", i, st)
		}
	}
	if st, _ := e.cb(notif(inv, "PENDING", 1000, nil)); st != 429 {
		t.Fatalf("setelah callback palsu berulang = %d", st)
	}
}
