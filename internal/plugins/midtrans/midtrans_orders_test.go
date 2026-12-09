package midtrans_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/plugins/midtrans"
	"github.com/Ramdhannp/kancilbase/internal/plugins/paykit"
)

// ordersFake menggantikan plugins.RecordAccess: satu collection "orders" dengan total dan status.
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

func collectionEnv(t *testing.T, opts midtrans.Options) (*env, *ordersFake) {
	e := newEnv(t, opts)
	t.Setenv(plugins.EnvName("midtrans", "amount_source"), "collection")
	t.Setenv(plugins.EnvName("midtrans", "order_collection"), "orders")
	t.Setenv(plugins.EnvName("midtrans", "order_amount_field"), "total")
	t.Setenv(plugins.EnvName("midtrans", "order_status_field"), "status")
	f := &ordersFake{orders: map[string]map[string]any{
		orderID1: {"total": float64(75000), "status": "unpaid"},
	}}
	e.records = f
	return e, f
}

func TestCheckoutAmountFromServerIgnoresClient(t *testing.T) {
	e, _ := collectionEnv(t, midtrans.Options{})
	e.prod = true // di production nominal klien tidak pernah dipercaya
	st, out := e.call("checkout", map[string]any{"order_id": orderID1, "amount": 1})
	if st != 201 || out["amount"] != float64(75000) {
		t.Fatalf("%d %v", st, out)
	}
	id := out["id"].(string)
	if r := e.row(id); r.amount != 75000 {
		t.Fatalf("baris amount = %d", r.amount)
	}
	// Yang dikirim ke Midtrans juga nominal server.
	td := e.fake.last["transaction_details"].(map[string]any)
	if td["gross_amount"] != float64(75000) {
		t.Fatalf("gross_amount = %v", td["gross_amount"])
	}
	// Tanpa amount dari klien pun berhasil.
	if st, out := e.call("checkout", map[string]any{"order_id": orderID1}); st != 201 || out["amount"] != float64(75000) {
		t.Fatalf("tanpa amount: %d %v", st, out)
	}
	// Pesanan yang tidak terlihat/tidak ada: 404, tidak ada baris baru, Midtrans tidak dipanggil.
	before, calls := e.rows(), e.fake.calls.Load()
	st, out = e.call("checkout", map[string]any{"order_id": "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", "amount": 75000})
	if st != 404 || out["data"].(map[string]any)["code"] != "order_not_found" || e.rows() != before || e.fake.calls.Load() != calls {
		t.Fatalf("pesanan lain: %d %v", st, out)
	}
}

func TestCheckoutRefusesPaidOrder(t *testing.T) {
	e, f := collectionEnv(t, midtrans.Options{})
	f.orders[orderID1]["status"] = "paid"
	st, out := e.call("checkout", map[string]any{"order_id": orderID1})
	if st != 409 || out["data"].(map[string]any)["code"] != "order_already_paid" || e.rows() != 0 {
		t.Fatalf("%d %v rows=%d", st, out, e.rows())
	}
}

func TestCheckoutClientSourceOnlyInDev(t *testing.T) {
	e := newEnv(t, midtrans.Options{}) // amount_source=client dari harness
	if st, out := e.call("checkout", map[string]any{"order_id": "INV-1", "amount": 5000}); st != 201 {
		t.Fatalf("dev: %d %v", st, out)
	}
	e.prod = true
	before := e.rows()
	st, out := e.call("checkout", map[string]any{"order_id": "INV-2", "amount": 5000})
	d, _ := out["data"].(map[string]any)
	if st != 503 || d["code"] != "payment_not_configured" || !strings.Contains(fmt.Sprint(out["message"]), "KANCIL_ENV=dev") || e.rows() != before {
		t.Fatalf("production: %d %v", st, out)
	}
}

func TestCheckoutWithoutAmountSourceIs503(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	t.Setenv(plugins.EnvName("midtrans", "amount_source"), "")
	for _, prod := range []bool{false, true} {
		e.prod = prod
		st, out := e.call("checkout", map[string]any{"order_id": "INV-1", "amount": 5000})
		d, _ := out["data"].(map[string]any)
		if st != 503 || d["code"] != "payment_not_configured" || !strings.Contains(fmt.Sprint(out["message"]), "amount_source") || e.rows() != 0 || e.fake.calls.Load() != 0 {
			t.Fatalf("prod=%v: %d %v", prod, st, out)
		}
	}
	// amount_source=collection tanpa collection/field.
	t.Setenv(plugins.EnvName("midtrans", "amount_source"), "collection")
	if st, out := e.call("checkout", map[string]any{"order_id": "INV-1"}); st != 503 || out["data"].(map[string]any)["code"] != "payment_not_configured" {
		t.Fatalf("collection tak lengkap: %d %v", st, out)
	}
}

func TestResolveOptionOverridesAmountSource(t *testing.T) {
	e := newEnv(t, midtrans.Options{Resolve: func(_ context.Context, _ *plugins.Request, orderID string, requested int64) (int64, error) {
		if requested != 1 {
			return 0, errors.New("requested harus diteruskan")
		}
		return 42000, nil
	}})
	t.Setenv(plugins.EnvName("midtrans", "amount_source"), "")
	e.prod = true
	if st, out := e.call("checkout", map[string]any{"order_id": "INV-1", "amount": 1}); st != 201 || out["amount"] != float64(42000) {
		t.Fatalf("%d %v", st, out)
	}
}

func TestCallbackUpdatesOrderStatusOnce(t *testing.T) {
	e, f := collectionEnv(t, midtrans.Options{})
	_, out := e.call("checkout", map[string]any{"order_id": orderID1})
	id := out["id"].(string)

	// pending tidak menulis status pesanan.
	if st, _ := e.call("callback", notif(id, "pending", "201", "75000.00", nil)); st != 200 || len(f.sets) != 0 {
		t.Fatalf("pending: %d sets=%v", st, f.sets)
	}
	if st, _ := e.call("callback", notif(id, "settlement", "200", "75000.00", nil)); st != 200 {
		t.Fatalf("settlement = %d", st)
	}
	if len(f.sets) != 1 || f.sets[0]["id"] != orderID1 || f.sets[0]["v"].(map[string]any)["status"] != "paid" {
		t.Fatalf("sets = %v", f.sets)
	}
	// Callback berulang tidak menulis lagi.
	if st, o := e.call("callback", notif(id, "settlement", "200", "75000.00", nil)); st != 200 || len(f.sets) != 1 {
		t.Fatalf("duplikat: %d %v sets=%v", st, o, f.sets)
	}
	// Tanda tangan palsu ditolak dan tidak menyentuh pesanan.
	bad := notif(id, "refund", "200", "75000.00", nil)
	bad["signature_key"] = strings.Repeat("0", 128)
	if st, _ := e.call("callback", bad); st != 401 || len(f.sets) != 1 {
		t.Fatalf("palsu: %d sets=%v", st, f.sets)
	}
}

func TestCallbackOrderSyncFailureRollsBackForRetry(t *testing.T) {
	e, f := collectionEnv(t, midtrans.Options{})
	_, out := e.call("checkout", map[string]any{"order_id": orderID1})
	id := out["id"].(string)
	f.setErr = errors.New("db pesanan mati")
	if st, _ := e.call("callback", notif(id, "settlement", "200", "75000.00", nil)); st != 500 {
		t.Fatalf("galat sinkron pesanan harus 500 agar Midtrans mengulang: %d", st)
	}
	if r := e.row(id); r.status != "pending" || r.check == "verified" {
		t.Fatalf("transaksi harus batal ikut: %+v", r)
	}
	// Pengiriman ulang setelah pesanan pulih: lunas dan pesanan diperbarui tepat sekali.
	f.setErr = nil
	if st, _ := e.call("callback", notif(id, "settlement", "200", "75000.00", nil)); st != 200 {
		t.Fatalf("ulang = %d", st)
	}
	if r := e.row(id); r.status != "paid" || len(f.sets) != 1 {
		t.Fatalf("setelah ulang: %+v sets=%v", r, f.sets)
	}
}

func TestCallbackRateLimitedPerIP(t *testing.T) {
	e := newEnv(t, midtrans.Options{Limits: paykit.Limits{Max: 3, Window: time.Minute, InvalidMax: 2, Invalid: time.Minute}})
	e.ip = "203.0.113.7"
	id := e.checkout("INV-1", 1000)
	for i := 0; i < 3; i++ {
		if st, _ := e.call("callback", notif(id, "pending", "201", "1000.00", nil)); st != 200 {
			t.Fatalf("hit %d = %d", i, st)
		}
	}
	st, out := e.call("callback", notif(id, "pending", "201", "1000.00", nil))
	if st != 429 || out["data"].(map[string]any)["code"] != "rate_limited" {
		t.Fatalf("setelah batas: %d %v", st, out)
	}
	// IP lain tidak terkena.
	e.ip = "203.0.113.8"
	if st, _ := e.call("callback", notif(id, "pending", "201", "1000.00", nil)); st != 200 {
		t.Fatalf("IP lain = %d", st)
	}
	// Callback palsu berulang dari satu IP memicu batas sendiri, juga untuk callback yang sah.
	e.ip = "203.0.113.9"
	bad := notif(id, "settlement", "200", "1000.00", nil)
	bad["signature_key"] = strings.Repeat("a", 128)
	for i := 0; i < 2; i++ {
		if st, _ := e.call("callback", bad); st != 401 {
			t.Fatalf("palsu %d = %d", i, st)
		}
	}
	if st, _ := e.call("callback", notif(id, "pending", "201", "1000.00", nil)); st != 429 {
		t.Fatalf("setelah callback palsu berulang = %d", st)
	}
	if r := e.row(id); r.status != "pending" {
		t.Fatalf("status berubah: %s", r.status)
	}
}
