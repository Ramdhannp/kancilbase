package midtrans_test

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/plugins/midtrans"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

const (
	serverKey = "SB-Mid-server-RAHASIAxyz123"
	clientKey = "SB-Mid-client-abc123"
)

type fake struct {
	srv    *httptest.Server
	calls  atomic.Int32
	status int
	body   string
	mu     sync.Mutex
	last   map[string]any
	auth   string
}

func newFake(t *testing.T) *fake {
	f := &fake{status: 201, body: `{"token":"snap-token-1","redirect_url":"https://app.sandbox.midtrans.com/snap/v4/redirection/snap-token-1"}`}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.last = map[string]any{}
		_ = json.Unmarshal(b, &f.last)
		f.auth = r.Header.Get("Authorization")
		st, body := f.status, f.body
		f.mu.Unlock()
		w.WriteHeader(st)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

type env struct {
	t       *testing.T
	pool    *pgxpool.Pool
	reg     *plugins.Registry
	fake    *fake
	ip      string
	prod    bool
	records plugins.RecordAccess
}

func newEnv(t *testing.T, opts midtrans.Options) *env {
	t.Helper()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(context.Background(), pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	f := newFake(t)
	opts.SnapURL = f.srv.URL
	opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	reg := plugins.NewRegistry()
	reg.Logger = opts.Logger
	if err := reg.Load(midtrans.New(opts)); err != nil {
		t.Fatal(err)
	}
	reg.SetEnabled("midtrans", true)
	t.Setenv(plugins.EnvName("midtrans", "server_key"), serverKey)
	t.Setenv(plugins.EnvName("midtrans", "client_key"), clientKey)
	t.Setenv(plugins.EnvName("midtrans", "amount_source"), "client") // tes memakai nominal klien (mode dev)
	return &env{t: t, pool: pool, reg: reg, fake: f}
}

// call memanggil endpoint lewat registri (pencocokan route + batas waktu + penanganan error).
func (e *env) call(path string, body any) (int, map[string]any) {
	e.t.Helper()
	var raw []byte
	switch b := body.(type) {
	case string:
		raw = []byte(b)
	default:
		raw, _ = json.Marshal(b)
	}
	rt, params, found, allowed, _ := e.reg.Match("POST", "midtrans", path)
	if !found || !allowed {
		e.t.Fatalf("route %s tidak ada", path)
	}
	resp, err := e.reg.Serve(context.Background(), "midtrans", rt, &plugins.Request{Method: "POST", Path: path, Params: params, Body: raw, DB: e.pool, Env: e.envName(), RemoteIP: e.ip, Records: e.records})
	if err != nil {
		var pe *plugins.Error
		if errors.As(err, &pe) {
			return pe.Status, map[string]any{"message": pe.Message, "data": pe.Data}
		}
		e.t.Fatalf("galat tak terduga: %v", err)
	}
	out := map[string]any{}
	b, _ := json.Marshal(resp.JSON)
	_ = json.Unmarshal(b, &out)
	st := resp.Status
	if st == 0 {
		st = 200
	}
	return st, out
}

func (e *env) checkout(orderID string, amount int64) string {
	e.t.Helper()
	st, out := e.call("checkout", map[string]any{"order_id": orderID, "amount": amount})
	if st != 201 {
		e.t.Fatalf("checkout %d %v", st, out)
	}
	return out["id"].(string)
}

type row struct {
	status, check, method string
	ref, message          *string
	paidAt                *string
	amount                int64
}

func (e *env) row(id string) row {
	e.t.Helper()
	var r row
	err := e.pool.QueryRow(context.Background(), `SELECT status, callback_check, method, provider_ref, message, paid_at::text, amount
		FROM _payment_transactions WHERE id = $1::uuid`, id).Scan(&r.status, &r.check, &r.method, &r.ref, &r.message, &r.paidAt, &r.amount)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *env) rows() int {
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _payment_transactions`).Scan(&n)
	return n
}

func sign(orderID, code, gross, key string) string {
	s := sha512.Sum512([]byte(orderID + code + gross + key))
	return hex.EncodeToString(s[:])
}

func notif(id, status, code, gross string, extra map[string]any) map[string]any {
	n := map[string]any{
		"order_id": id, "status_code": code, "gross_amount": gross, "transaction_status": status,
		"signature_key": sign(id, code, gross, serverKey), "transaction_id": "mid-tx-" + id[:8], "payment_type": "qris",
	}
	for k, v := range extra {
		n[k] = v
	}
	return n
}

func TestCheckoutCreatesPendingTransactionAndSnapToken(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	st, out := e.call("checkout", map[string]any{"order_id": "INV-001", "amount": 150000, "customer": map[string]any{"name": "Budi", "email": "budi@contoh.id", "phone": "08123456789"}})
	if st != 201 || out["token"] != "snap-token-1" || out["status"] != "pending" || out["client_key"] != clientKey || out["order_id"] != "INV-001" || out["amount"] != float64(150000) {
		t.Fatalf("%d %v", st, out)
	}
	id := out["id"].(string)
	r := e.row(id)
	if r.status != "pending" || r.check != "none" || r.method != "snap" || r.ref != nil || r.amount != 150000 || r.paidAt != nil {
		t.Fatalf("baris: %+v", r)
	}
	// Midtrans menerima id baris sebagai order_id, nomor pesanan sebagai custom_field1, dan server key lewat Basic auth.
	td := e.fake.last["transaction_details"].(map[string]any)
	if td["order_id"] != id || td["gross_amount"] != float64(150000) || e.fake.last["custom_field1"] != "INV-001" {
		t.Fatalf("payload: %v", e.fake.last)
	}
	if !strings.HasPrefix(e.fake.auth, "Basic ") {
		t.Fatalf("auth: %q", e.fake.auth)
	}
	cd := e.fake.last["customer_details"].(map[string]any)
	if cd["first_name"] != "Budi" || cd["email"] != "budi@contoh.id" {
		t.Fatalf("customer: %v", cd)
	}
	// Pesanan yang sama boleh dicoba lagi: transaksi baru dengan id baru.
	id2 := e.checkout("INV-001", 150000)
	if id2 == id || e.rows() != 2 {
		t.Fatalf("percobaan ulang: %s %s rows=%d", id, id2, e.rows())
	}
}

func TestCheckoutValidation(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	long := strings.Repeat("a", 101)
	for name, body := range map[string]any{
		"tanpa order":    map[string]any{"amount": 1000},
		"order kosong":   map[string]any{"order_id": "", "amount": 1000},
		"order panjang":  map[string]any{"order_id": long, "amount": 1000},
		"order kontrol":  map[string]any{"order_id": "a\nb", "amount": 1000},
		"order spasi":    map[string]any{"order_id": " a", "amount": 1000},
		"tanpa amount":   map[string]any{"order_id": "A"},
		"amount nol":     map[string]any{"order_id": "A", "amount": 0},
		"amount negatif": map[string]any{"order_id": "A", "amount": -5},
		"amount pecahan": `{"order_id":"A","amount":10.5}`,
		"amount teks":    `{"order_id":"A","amount":"1000"}`,
		"amount raksasa": map[string]any{"order_id": "A", "amount": 100_000_000_000},
		"field asing":    map[string]any{"order_id": "A", "amount": 1000, "enabled_payments": []string{"gopay"}},
		"email salah":    map[string]any{"order_id": "A", "amount": 1000, "customer": map[string]any{"email": "bukan-email"}},
		"email nama":     map[string]any{"order_id": "A", "amount": 1000, "customer": map[string]any{"email": "Budi <b@c.id>"}},
		"telepon":        map[string]any{"order_id": "A", "amount": 1000, "customer": map[string]any{"phone": strings.Repeat("1", 20)}},
		"bukan json":     "{",
		"dua nilai":      `{"order_id":"A","amount":1000}{}`,
		"array":          `[1]`,
	} {
		if st, out := e.call("checkout", body); st != 400 {
			t.Errorf("%s = %d %v", name, st, out)
		}
	}
	if e.rows() != 0 || e.fake.calls.Load() != 0 {
		t.Fatalf("validasi gagal tidak boleh menyentuh database/Midtrans: rows=%d calls=%d", e.rows(), e.fake.calls.Load())
	}
}

func TestCheckoutNotConfigured(t *testing.T) {
	for name, set := range map[string]map[string]string{
		"kosong":             {"server_key": " "},
		"format salah":       {"server_key": "bukan-kunci"},
		"client salah":       {"client_key": "bukan-client"},
		"sandbox+production": {"production": "true"},
		"production+sandbox": {"server_key": "Mid-server-prod123"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, midtrans.Options{})
			for k, v := range set {
				t.Setenv(plugins.EnvName("midtrans", k), v)
			}
			st, out := e.call("checkout", map[string]any{"order_id": "A", "amount": 1000})
			if st != 503 || out["data"].(map[string]any)["code"] != "plugin_not_configured" {
				t.Fatalf("%d %v", st, out)
			}
			if strings.Contains(fmt.Sprint(out), "Mid-server") || e.rows() != 0 || e.fake.calls.Load() != 0 {
				t.Fatalf("tidak boleh bocor/menyentuh apa pun: %v rows=%d", out, e.rows())
			}
			// Callback juga menolak (Midtrans mencoba lagi nanti).
			id := "11111111-1111-4111-8111-111111111111"
			if st, _ := e.call("callback", notif(id, "settlement", "200", "1000.00", nil)); st != 503 {
				t.Fatalf("callback = %d", st)
			}
		})
	}
}

func TestSettingsFromPluginConfigAndProductionMode(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	t.Setenv(plugins.EnvName("midtrans", "server_key"), "")
	t.Setenv(plugins.EnvName("midtrans", "client_key"), "")
	// Pengaturan non-rahasia boleh dari database; rahasia (server_key) hanya dari env, jadi yang
	// tersimpan di database diabaikan.
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO _plugins (name, version, config) VALUES ('midtrans','0.5.0',$1::jsonb)`,
		`{"server_key":"Mid-server-PRODkey1","client_key":"Mid-client-prod1","production":true}`); err != nil {
		t.Fatal(err)
	}
	if st, out := e.call("checkout", map[string]any{"order_id": "A", "amount": 1000}); st != 503 || out["data"].(map[string]any)["code"] != "plugin_not_configured" {
		t.Fatalf("rahasia di database harus diabaikan: %d %v", st, out)
	}
	t.Setenv(plugins.EnvName("midtrans", "server_key"), "Mid-server-ENVkey2")
	st, out := e.call("checkout", map[string]any{"order_id": "A", "amount": 1000})
	if st != 201 || out["client_key"] != "Mid-client-prod1" {
		t.Fatalf("%d %v", st, out)
	}
	// Variabel lingkungan juga mengalahkan database untuk pengaturan non-rahasia.
	t.Setenv(plugins.EnvName("midtrans", "client_key"), "Mid-client-env9")
	if st, out := e.call("checkout", map[string]any{"order_id": "B", "amount": 1000}); st != 201 || out["client_key"] != "Mid-client-env9" {
		t.Fatal(st, out)
	}
	want := "Basic "
	if !strings.HasPrefix(e.fake.auth, want) {
		t.Fatal(e.fake.auth)
	}
}

func TestCheckoutProviderFailuresLeaveNoTransaction(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	check := func(name string, status int, body string, wantStatus int) {
		t.Helper()
		e.fake.mu.Lock()
		e.fake.status, e.fake.body = status, body
		e.fake.mu.Unlock()
		st, out := e.call("checkout", map[string]any{"order_id": "A", "amount": 1000})
		if st != wantStatus {
			t.Fatalf("%s: %d %v", name, st, out)
		}
		if e.rows() != 0 {
			t.Fatalf("%s: baris yatim tersisa", name)
		}
		if s := fmt.Sprint(out); strings.Contains(s, "RAHASIA") || strings.Contains(s, serverKey) {
			t.Fatalf("%s: bocor: %s", name, s)
		}
	}
	check("data ditolak", 400, `{"error_messages":["customer_details.email format is invalid","api_key=RAHASIA"]}`, 422)
	check("server key salah", 401, `{"error_messages":["Access denied due to unauthorized transaction, please check client or server key"]}`, 500)
	check("5xx", 503, `<html>maaf</html>`, 500)
	check("sukses tanpa token", 201, `{}`, 500)
	check("redirect tidak diikuti", 302, ``, 500)
	// Pesan penolakan disamarkan dan dibatasi.
	e.fake.mu.Lock()
	e.fake.status, e.fake.body = 400, `{"error_messages":["a api_key=RAHASIA b","`+strings.Repeat("x", 300)+`","3","4","5","6","7"]}`
	e.fake.mu.Unlock()
	_, out := e.call("checkout", map[string]any{"order_id": "A", "amount": 1000})
	errs := out["data"].(map[string]any)["errors"].([]string)
	if len(errs) != 5 || strings.Contains(errs[0], "RAHASIA") || len(errs[1]) != 200 {
		t.Fatalf("errors: %v", errs)
	}
}

func TestCheckoutServerDown(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	e.fake.srv.Close()
	if st, _ := e.call("checkout", map[string]any{"order_id": "A", "amount": 1000}); st != 500 || e.rows() != 0 {
		t.Fatalf("%d rows=%d", st, e.rows())
	}
}

func TestCheckoutResolveOverridesAmount(t *testing.T) {
	e := newEnv(t, midtrans.Options{Resolve: func(_ context.Context, _ *plugins.Request, orderID string, requested int64) (int64, error) {
		switch orderID {
		case "MURAH":
			return requested, nil
		case "TAK-ADA":
			return 0, &plugins.Error{Status: 404, Message: "Pesanan tidak ditemukan."}
		case "RUSAK":
			return 0, nil
		}
		return 99000, nil
	}})
	st, out := e.call("checkout", map[string]any{"order_id": "INV-9", "amount": 1})
	if st != 201 || out["amount"] != float64(99000) {
		t.Fatalf("%d %v", st, out)
	}
	if r := e.row(out["id"].(string)); r.amount != 99000 {
		t.Fatalf("baris memakai nominal klien: %+v", r)
	}
	if td := e.fake.last["transaction_details"].(map[string]any); td["gross_amount"] != float64(99000) {
		t.Fatalf("Midtrans menerima nominal klien: %v", td)
	}
	if st, _ := e.call("checkout", map[string]any{"order_id": "TAK-ADA", "amount": 5}); st != 404 {
		t.Fatalf("Resolve 404 = %d", st)
	}
	if st, _ := e.call("checkout", map[string]any{"order_id": "RUSAK", "amount": 5}); st != 500 {
		t.Fatalf("Resolve nominal 0 = %d", st)
	}
	if e.rows() != 1 {
		t.Fatalf("rows=%d", e.rows())
	}
}

func TestCallbackSettlementMarksPaidOnceAndIsIdempotent(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	id := e.checkout("INV-1", 150000)
	n := notif(id, "settlement", "200", "150000.00", map[string]any{"payment_type": "gopay"})
	st, out := e.call("callback", n)
	if st != 200 || out["status"] != "paid" {
		t.Fatalf("%d %v", st, out)
	}
	r := e.row(id)
	if r.status != "paid" || r.check != "verified" || r.method != "gopay" || r.ref == nil || *r.ref != "mid-tx-"+id[:8] || r.paidAt == nil {
		t.Fatalf("baris: %+v", r)
	}
	paidAt := *r.paidAt
	// Midtrans mengirim ulang: tidak ada perubahan, tetap 200.
	for i := 0; i < 3; i++ {
		if st, out := e.call("callback", n); st != 200 || out["status"] != "paid" {
			t.Fatalf("ulang %d %v", st, out)
		}
	}
	if r2 := e.row(id); *r2.paidAt != paidAt || e.rows() != 1 {
		t.Fatal("paid_at atau jumlah baris berubah")
	}
	// Notifikasi pending terlambat tidak menurunkan status.
	st, out = e.call("callback", notif(id, "pending", "201", "150000.00", nil))
	if st != 200 || out["status"] != "paid" || out["ignored"] != true || e.row(id).status != "paid" {
		t.Fatalf("mundur: %d %v", st, out)
	}
	// Refund setelah paid: boleh, paid_at tetap.
	st, out = e.call("callback", notif(id, "refund", "200", "150000.00", nil))
	if st != 200 || out["status"] != "refunded" {
		t.Fatalf("refund: %d %v", st, out)
	}
	if r3 := e.row(id); r3.status != "refunded" || r3.paidAt == nil || *r3.paidAt != paidAt {
		t.Fatalf("refund baris: %+v", r3)
	}
	// refunded adalah akhir.
	if _, out := e.call("callback", notif(id, "settlement", "200", "150000.00", nil)); out["status"] != "refunded" || e.row(id).status != "refunded" {
		t.Fatalf("refunded harus akhir: %v", out)
	}
}

func TestCallbackStatusMapping(t *testing.T) {
	for _, c := range []struct {
		name, status, code, fraud, want string
	}{
		{"settlement", "settlement", "200", "", "paid"},
		{"settlement status_code aneh", "settlement", "201", "", "pending"},
		{"capture accept", "capture", "200", "accept", "paid"},
		{"capture challenge", "capture", "200", "challenge", "pending"},
		{"capture tanpa fraud", "capture", "200", "", "pending"},
		{"capture deny fraud", "capture", "200", "deny", "pending"},
		{"pending", "pending", "201", "", "pending"},
		{"deny", "deny", "202", "", "failed"},
		{"cancel", "cancel", "202", "", "failed"},
		{"failure", "failure", "202", "", "failed"},
		{"expire", "expire", "407", "", "expired"},
		{"refund", "refund", "200", "", "refunded"},
		{"partial_refund", "partial_refund", "200", "", "refunded"},
		{"chargeback", "chargeback", "200", "", "refunded"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, midtrans.Options{})
			id := e.checkout("INV", 1000)
			st, out := e.call("callback", notif(id, c.status, c.code, "1000.00", map[string]any{"fraud_status": c.fraud}))
			if st != 200 || out["status"] != c.want {
				t.Fatalf("%d %v", st, out)
			}
			r := e.row(id)
			if r.status != c.want || r.check != "verified" {
				t.Fatalf("baris: %+v", r)
			}
			if (c.want == "paid" || c.want == "refunded") != (r.paidAt != nil) {
				t.Fatalf("paid_at: %+v", r)
			}
		})
	}
}

func TestCallbackTerminalStatesStay(t *testing.T) {
	for _, first := range []string{"expire", "deny"} {
		e := newEnv(t, midtrans.Options{})
		id := e.checkout("INV", 1000)
		e.call("callback", notif(id, first, "407", "1000.00", nil))
		before := e.row(id).status
		st, out := e.call("callback", notif(id, "settlement", "200", "1000.00", nil))
		if st != 200 || e.row(id).status != before || out["ignored"] != true {
			t.Fatalf("%s lalu settlement: %d %v %s", first, st, out, e.row(id).status)
		}
	}
}

func TestCallbackRejectsBadSignature(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	id := e.checkout("INV", 150000)
	good := notif(id, "settlement", "200", "150000.00", nil)

	mutate := func(name string, f func(m map[string]any)) {
		m := map[string]any{}
		for k, v := range good {
			m[k] = v
		}
		f(m)
		st, out := e.call("callback", m)
		if st != 401 || out["data"].(map[string]any)["code"] != "invalid_signature" {
			t.Fatalf("%s: %d %v", name, st, out)
		}
		if r := e.row(id); r.status != "pending" || r.paidAt != nil {
			t.Fatalf("%s: status berubah: %+v", name, r)
		}
	}
	mutate("tanda tangan acak", func(m map[string]any) { m["signature_key"] = strings.Repeat("a", 128) })
	mutate("nominal diubah", func(m map[string]any) { m["gross_amount"] = "1.00" })
	mutate("status code diubah", func(m map[string]any) { m["status_code"] = "201" })
	mutate("order id diubah", func(m map[string]any) { m["order_id"] = "22222222-2222-4222-8222-222222222222" })
	mutate("kunci lain", func(m map[string]any) { m["signature_key"] = sign(id, "200", "150000.00", "SB-Mid-server-LAIN") })
	mutate("kosong lewat spasi", func(m map[string]any) { m["signature_key"] = "   " })
	// Status di body tidak ikut ditandatangani, jadi mengganti status tapi tetap memakai tanda
	// tangan asli harus tetap tidak mengubah apa pun selain lewat jalur yang sah (lihat bawah).
	r := e.row(id)
	if r.check != "invalid_signature" {
		t.Fatalf("baris pending harus ditandai: %+v", r)
	}
	// Notifikasi sah menghapus tanda itu.
	if st, _ := e.call("callback", notif(id, "pending", "201", "150000.00", nil)); st != 200 || e.row(id).check != "verified" {
		t.Fatalf("setelah notifikasi sah: %+v", e.row(id))
	}
	// Tanda tangan huruf besar diterima (heksadesimal tidak peka huruf).
	up := notif(id, "settlement", "200", "150000.00", nil)
	up["signature_key"] = strings.ToUpper(up["signature_key"].(string))
	if st, _ := e.call("callback", up); st != 200 || e.row(id).status != "paid" {
		t.Fatalf("huruf besar: %+v", e.row(id))
	}
}

func TestInvalidSignatureNeverTouchesPaidRows(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	id := e.checkout("INV", 1000)
	e.call("callback", notif(id, "settlement", "200", "1000.00", nil))
	forged := notif(id, "refund", "200", "1000.00", map[string]any{"signature_key": strings.Repeat("0", 128)})
	if st, _ := e.call("callback", forged); st != 401 {
		t.Fatal(st)
	}
	if r := e.row(id); r.status != "paid" || r.check != "verified" {
		t.Fatalf("baris paid tidak boleh berubah: %+v", r)
	}
}

func TestCallbackUnknownAndMalformed(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	unknown := "33333333-3333-4333-8333-333333333333"
	if st, out := e.call("callback", notif(unknown, "settlement", "200", "1000.00", nil)); st != 404 || out["data"].(map[string]any)["code"] != "transaction_not_found" {
		t.Fatalf("tak dikenal: %d %v", st, out)
	}
	// Order id bukan UUID tapi bertanda tangan sah (mis. notifikasi uji dari dashboard): 404, tidak 500.
	if st, _ := e.call("callback", notif("order-uji-123", "settlement", "200", "1000.00", nil)); st != 404 {
		t.Fatalf("bukan uuid: %d", st)
	}
	// Tanda tangan salah dengan order id aneh: 401 tanpa error SQL.
	if st, _ := e.call("callback", map[string]any{"order_id": "'; DROP TABLE x;--", "signature_key": "x", "status_code": "200", "gross_amount": "1"}); st != 401 {
		t.Fatalf("order aneh: %d", st)
	}
	for name, body := range map[string]any{"bukan json": "{", "tanpa order": map[string]any{"signature_key": "x"}, "tanpa tanda tangan": map[string]any{"order_id": "a"}, "array": "[]"} {
		if st, _ := e.call("callback", body); st != 400 {
			t.Fatalf("%s = %d", name, st)
		}
	}
	// Status tak dikenal (bertanda tangan sah): diabaikan dengan 200 supaya Midtrans tidak mengulang.
	id := e.checkout("INV", 1000)
	st, out := e.call("callback", notif(id, "status-baru-midtrans", "200", "1000.00", nil))
	if st != 200 || out["ignored"] != true || e.row(id).status != "pending" {
		t.Fatalf("tak dikenal: %d %v", st, out)
	}
}

func TestCallbackAmountMismatchIsRejected(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	id := e.checkout("INV", 150000)
	for name, gross := range map[string]string{"lebih kecil": "1000.00", "pecahan": "150000.50", "kosong": "", "negatif": "-150000.00", "huruf": "abc"} {
		st, out := e.call("callback", notif(id, "settlement", "200", gross, nil))
		if st != 409 || out["data"].(map[string]any)["code"] != "amount_mismatch" {
			t.Fatalf("%s: %d %v", name, st, out)
		}
		if r := e.row(id); r.status != "pending" || r.paidAt != nil {
			t.Fatalf("%s: berubah %+v", name, r)
		}
	}
	// Format "150000" tanpa desimal tetap sah.
	if st, _ := e.call("callback", notif(id, "settlement", "200", "150000", nil)); st != 200 || e.row(id).status != "paid" {
		t.Fatal("nominal tanpa desimal")
	}
}

func TestCallbackProviderRefConflictAndKeepsFirstRef(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	a, b := e.checkout("A", 1000), e.checkout("B", 1000)
	if st, _ := e.call("callback", notif(a, "pending", "201", "1000.00", map[string]any{"transaction_id": "tx-sama"})); st != 200 {
		t.Fatal(st)
	}
	st, out := e.call("callback", notif(b, "pending", "201", "1000.00", map[string]any{"transaction_id": "tx-sama"}))
	if st != 409 || out["data"].(map[string]any)["code"] != "provider_ref_conflict" {
		t.Fatalf("%d %v", st, out)
	}
	// Id penyedia yang sudah tercatat tidak ditimpa notifikasi berikutnya.
	if st, _ := e.call("callback", notif(a, "settlement", "200", "1000.00", map[string]any{"transaction_id": "tx-lain"})); st != 200 {
		t.Fatal(st)
	}
	if r := e.row(a); r.ref == nil || *r.ref != "tx-sama" || r.status != "paid" {
		t.Fatalf("%+v", r)
	}
	// Id penyedia tidak masuk akal diabaikan (bukan error).
	c := e.checkout("C", 1000)
	if st, _ := e.call("callback", notif(c, "settlement", "200", "1000.00", map[string]any{"transaction_id": strings.Repeat("x", 101), "payment_type": strings.Repeat("y", 61)})); st != 200 {
		t.Fatal(st)
	}
	if r := e.row(c); r.ref != nil || r.method != "snap" || r.status != "paid" {
		t.Fatalf("%+v", r)
	}
}

// Notifikasi ganda yang tiba bersamaan tidak boleh menghasilkan keadaan setengah jadi.
func TestCallbackConcurrentDuplicates(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	id := e.checkout("INV", 1000)
	n := notif(id, "settlement", "200", "1000.00", nil)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if st, out := e.call("callback", n); st != 200 || out["status"] != "paid" {
				t.Errorf("%d %v", st, out)
			}
		}()
	}
	wg.Wait()
	if r := e.row(id); r.status != "paid" || r.check != "verified" || r.paidAt == nil || e.rows() != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestOnlyMidtransRowsAreTouched(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	var other string
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO _payment_transactions (plugin, order_id, amount, method) VALUES ('xendit','X',1000,'qris') RETURNING id::text`).Scan(&other); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.call("callback", notif(other, "settlement", "200", "1000.00", nil)); st != 404 {
		t.Fatalf("transaksi plugin lain = %d", st)
	}
	if e.row(other).status != "pending" {
		t.Fatal("transaksi plugin lain berubah")
	}
	// Tanda tangan palsu pun tidak menandai baris plugin lain.
	forged := notif(other, "settlement", "200", "1000.00", map[string]any{"signature_key": "x"})
	e.call("callback", forged)
	if e.row(other).check != "none" {
		t.Fatal("baris plugin lain ditandai")
	}
}

func TestManifestAndRegistration(t *testing.T) {
	r := plugins.NewRegistry()
	if err := r.Load(midtrans.New(midtrans.Options{})); err != nil {
		t.Fatal(err)
	}
	if v, _ := r.Version("midtrans"); v != midtrans.Version {
		t.Fatal(v)
	}
	m, _ := r.Meta("midtrans")
	if m.Title != "Midtrans" || !m.Official {
		t.Fatalf("%+v", m)
	}
	routes := r.Routes()
	if len(routes) != 2 || routes[0].Path != "/api/plugins/midtrans/callback" || routes[0].Auth != plugins.AuthPublic ||
		routes[1].Path != "/api/plugins/midtrans/checkout" || routes[1].Auth != plugins.AuthUser {
		t.Fatalf("%+v", routes)
	}
	if bytes.Contains([]byte(fmt.Sprint(m)), []byte("server_key")) {
		t.Fatal("manifest")
	}
}

// Notifikasi untuk transaksi yang sedang diproses notifikasi lain menunggu baris terkunci.
func TestCallbackWaitsForRowLock(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	id := e.checkout("INV", 1000)
	ctx := context.Background()
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT 1 FROM _payment_transactions WHERE id = $1::uuid FOR UPDATE`, id); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() {
		st, _ := e.call("callback", notif(id, "settlement", "200", "1000.00", nil))
		done <- st
	}()
	select {
	case <-done:
		t.Fatal("callback tidak boleh selesai selagi baris dikunci")
	case <-time.After(300 * time.Millisecond):
	}
	_ = tx.Rollback(ctx)
	select {
	case st := <-done:
		if st != 200 || e.row(id).status != "paid" {
			t.Fatalf("%d %+v", st, e.row(id))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("callback tidak lanjut")
	}
}

func TestServerKeyFormatIsChecked(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	// Lolos cek mode (SB-, bukan production) tapi bukan bentuk server key.
	t.Setenv(plugins.EnvName("midtrans", "server_key"), "SB-Mid-client-abc123")
	if st, _ := e.call("checkout", map[string]any{"order_id": "A", "amount": 1000}); st != 503 {
		t.Fatalf("client key sebagai server key = %d", st)
	}
}

// Redirect dari Midtrans tidak diikuti, jadi server key tidak terkirim ke alamat lain.
func TestRedirectIsNotFollowed(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"token":"dari-alamat-lain"}`))
	}))
	defer other.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	reg := plugins.NewRegistry()
	reg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	_ = reg.Load(midtrans.New(midtrans.Options{SnapURL: redirect.URL, Logger: reg.Logger}))
	reg.SetEnabled("midtrans", true)
	e.reg = reg
	if st, _ := e.call("checkout", map[string]any{"order_id": "A", "amount": 1000}); st != 500 || hits.Load() != 0 {
		t.Fatalf("status=%d hits=%d", st, hits.Load())
	}
}

// Notifikasi palsu tidak mengubah transaksi yang sudah berakhir (hanya pending yang ditandai).
func TestForgedNotificationDoesNotFlagFinishedTransactions(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	id := e.checkout("INV", 1000)
	e.call("callback", notif(id, "expire", "407", "1000.00", nil))
	forged := notif(id, "settlement", "200", "1000.00", map[string]any{"signature_key": "salah"})
	if st, _ := e.call("callback", forged); st != 401 {
		t.Fatal(st)
	}
	if r := e.row(id); r.status != "expired" || r.check != "verified" {
		t.Fatalf("%+v", r)
	}
}

// Notifikasi pending yang tiba selagi transaksi lain sedang menjadikan baris expired tidak boleh
// menimpanya: status dibaca ulang setelah kunci didapat.
func TestStaleNotificationCannotOverwriteConcurrentFinalStatus(t *testing.T) {
	e := newEnv(t, midtrans.Options{})
	id := e.checkout("INV", 1000)
	ctx := context.Background()
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE _payment_transactions SET status='expired', callback_check='verified' WHERE id=$1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		e.call("callback", notif(id, "pending", "201", "1000.00", nil))
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("harus menunggu transaksi yang memegang baris")
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	<-done
	if r := e.row(id); r.status != "expired" {
		t.Fatalf("status akhir tertimpa: %+v", r)
	}
}

// envName mode server yang dilaporkan ke plugin: dev, kecuali tes mengatur prod.
func (e *env) envName() string {
	if e.prod {
		return "production"
	}
	return "dev"
}
