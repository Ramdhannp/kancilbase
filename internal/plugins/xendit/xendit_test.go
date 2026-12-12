package xendit_test

import (
	"context"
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
	"github.com/Ramdhannp/kancilbase/internal/plugins/xendit"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

const (
	secretKey = "xnd_development_RAHASIAkey123"
	cbToken   = "token-callback-rahasia"
)

type fake struct {
	srv    *httptest.Server
	calls  atomic.Int32
	mu     sync.Mutex
	status int
	body   string
	last   map[string]any
	auth   string
	seq    atomic.Int32
	// Konfirmasi GET /{id}: gets = jumlah panggilan; invs = invoice yang dibuat lewat POST;
	// mirror = status callback terakhir yang dikirim tes (provider yang "setuju"); remote (bila
	// diisi) memaksa status/kode balasan GET.
	gets       atomic.Int32
	invs       map[string]fakeInvoice
	mirror     string
	remote     string
	remoteCode int
}

type fakeInvoice struct {
	externalID string
	amount     any
}

func newFake(t *testing.T) *fake {
	f := &fake{status: 200}
	f.invs = map[string]fakeInvoice{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			f.gets.Add(1)
			f.mu.Lock()
			id := strings.TrimPrefix(r.URL.Path, "/")
			inv, ok := f.invs[id]
			status, code := f.remote, f.remoteCode
			if status == "" {
				status = f.mirror
			}
			f.mu.Unlock()
			if code != 0 {
				w.WriteHeader(code)
				return
			}
			if !ok {
				w.WriteHeader(404)
				return
			}
			_, _ = fmt.Fprintf(w, `{"id":%q,"external_id":%q,"status":%q,"amount":%v}`, id, inv.externalID, status, inv.amount)
			return
		}
		f.calls.Add(1)
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.last = map[string]any{}
		_ = json.Unmarshal(b, &f.last)
		f.auth = r.Header.Get("Authorization")
		st, body := f.status, f.body
		f.mu.Unlock()
		if body == "" {
			n := f.seq.Add(1)
			body = fmt.Sprintf(`{"id":"inv-%d","external_id":%q,"status":"PENDING","invoice_url":"https://checkout-staging.xendit.co/web/inv-%d","expiry_date":"2026-12-09T10:00:00.000Z"}`,
				n, f.last["external_id"], n)
			f.mu.Lock()
			f.invs[fmt.Sprintf("inv-%d", n)] = fakeInvoice{externalID: fmt.Sprint(f.last["external_id"]), amount: f.last["amount"]}
			f.mu.Unlock()
		}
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

func newEnv(t *testing.T, opts xendit.Options) *env {
	t.Helper()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(context.Background(), pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	f := newFake(t)
	opts.InvoiceURL = f.srv.URL
	opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	reg := plugins.NewRegistry()
	reg.Logger = opts.Logger
	if err := reg.Load(xendit.New(opts)); err != nil {
		t.Fatal(err)
	}
	reg.SetEnabled("xendit", true)
	t.Setenv(plugins.EnvName("xendit", "secret_key"), secretKey)
	t.Setenv(plugins.EnvName("xendit", "callback_token"), cbToken)
	t.Setenv(plugins.EnvName("xendit", "amount_source"), "client") // tes memakai nominal klien (mode dev)
	return &env{t: t, pool: pool, reg: reg, fake: f}
}

func (e *env) call(path string, body any, header http.Header) (int, map[string]any) {
	e.t.Helper()
	var raw []byte
	switch b := body.(type) {
	case string:
		raw = []byte(b)
	default:
		raw, _ = json.Marshal(b)
	}
	if path == "callback" {
		var peek struct {
			Status string `json:"status"`
		}
		_ = json.Unmarshal(raw, &peek)
		e.fake.mu.Lock()
		e.fake.mirror = peek.Status
		e.fake.mu.Unlock()
	}
	rt, params, found, allowed, _ := e.reg.Match("POST", "xendit", path)
	if !found || !allowed {
		e.t.Fatalf("route %s tidak ada", path)
	}
	if header == nil {
		header = http.Header{}
	}
	resp, err := e.reg.Serve(context.Background(), "xendit", rt, &plugins.Request{Method: "POST", Path: path, Params: params, Body: raw, Header: header, DB: e.pool, Env: e.envName(), RemoteIP: e.ip, Records: e.records})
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

func tokenHeader(tok string) http.Header { return http.Header{"X-Callback-Token": {tok}} }

// cb memanggil callback dengan token yang benar.
func (e *env) cb(body any) (int, map[string]any) {
	return e.call("callback", body, tokenHeader(cbToken))
}

type invoice struct{ id, invoiceID string }

func (e *env) invoice(orderID string, amount int64) invoice {
	e.t.Helper()
	st, out := e.call("invoice", map[string]any{"order_id": orderID, "amount": amount}, nil)
	if st != 201 {
		e.t.Fatalf("invoice %d %v", st, out)
	}
	return invoice{id: out["id"].(string), invoiceID: out["invoice_id"].(string)}
}

type row struct {
	status, check, method string
	ref, message, paidAt  *string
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

func notif(inv invoice, status string, amount any, extra map[string]any) map[string]any {
	n := map[string]any{"id": inv.invoiceID, "external_id": inv.id, "status": status, "amount": amount, "payment_method": "BANK_TRANSFER", "payment_channel": "BCA"}
	for k, v := range extra {
		n[k] = v
	}
	return n
}

func TestInvoiceCreatesPendingTransaction(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	st, out := e.call("invoice", map[string]any{"order_id": "INV-001", "amount": 150000,
		"customer": map[string]any{"name": "Budi", "email": "budi@contoh.id", "phone": "08123456789"}}, nil)
	if st != 201 || out["invoice_id"] != "inv-1" || !strings.HasPrefix(out["invoice_url"].(string), "https://") || out["status"] != "pending" || out["amount"] != float64(150000) || out["order_id"] != "INV-001" {
		t.Fatalf("%d %v", st, out)
	}
	id := out["id"].(string)
	r := e.row(id)
	if r.status != "pending" || r.check != "none" || r.method != "invoice" || r.ref == nil || *r.ref != "inv-1" || r.amount != 150000 || r.paidAt != nil {
		t.Fatalf("baris: %+v", r)
	}
	last := e.fake.last
	if last["external_id"] != id || last["amount"] != float64(150000) || last["currency"] != "IDR" || last["payer_email"] != "budi@contoh.id" || last["description"] != "Pesanan INV-001" {
		t.Fatalf("payload: %v", last)
	}
	cust := last["customer"].(map[string]any)
	if cust["given_names"] != "Budi" || cust["mobile_number"] != "08123456789" {
		t.Fatalf("customer: %v", cust)
	}
	if !strings.HasPrefix(e.fake.auth, "Basic ") {
		t.Fatalf("auth: %q", e.fake.auth)
	}
	// Percobaan ulang untuk pesanan yang sama: invoice baru.
	id2 := e.invoice("INV-001", 150000)
	if id2.id == id || e.rows() != 2 {
		t.Fatalf("percobaan ulang: rows=%d", e.rows())
	}
}

func TestInvoiceValidation(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	for name, body := range map[string]any{
		"tanpa order":    map[string]any{"amount": 1000},
		"order panjang":  map[string]any{"order_id": strings.Repeat("a", 101), "amount": 1000},
		"order kontrol":  map[string]any{"order_id": "a\nb", "amount": 1000},
		"amount nol":     map[string]any{"order_id": "A", "amount": 0},
		"amount pecahan": `{"order_id":"A","amount":10.5}`,
		"amount teks":    `{"order_id":"A","amount":"1000"}`,
		"amount raksasa": map[string]any{"order_id": "A", "amount": 1_000_000_001},
		"field asing":    map[string]any{"order_id": "A", "amount": 1000, "success_redirect_url": "https://jahat.example"},
		"email salah":    map[string]any{"order_id": "A", "amount": 1000, "customer": map[string]any{"email": "x"}},
		"bukan json":     "{",
		"dua nilai":      `{"order_id":"A","amount":1000}{}`,
	} {
		if st, out := e.call("invoice", body, nil); st != 400 {
			t.Errorf("%s = %d %v", name, st, out)
		}
	}
	if e.rows() != 0 || e.fake.calls.Load() != 0 {
		t.Fatalf("validasi gagal tidak boleh menyentuh database/Xendit: rows=%d calls=%d", e.rows(), e.fake.calls.Load())
	}
}

func TestNotConfigured(t *testing.T) {
	for name, set := range map[string]map[string]string{
		"secret kosong":      {"secret_key": " "},
		"secret salah":       {"secret_key": "bukan-kunci"},
		"secret publik":      {"secret_key": "xnd_public_development_abc"},
		"token kosong":       {"callback_token": ""},
		"token pendek":       {"callback_token": "pendek"},
		"token berspasi":     {"callback_token": "ada spasi di sini"},
		"token terlalu lama": {"callback_token": strings.Repeat("a", 201)},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, xendit.Options{})
			for k, v := range set {
				t.Setenv(plugins.EnvName("xendit", k), v)
			}
			st, out := e.call("invoice", map[string]any{"order_id": "A", "amount": 1000}, nil)
			if st != 503 || out["data"].(map[string]any)["code"] != "plugin_not_configured" {
				t.Fatalf("%d %v", st, out)
			}
			if strings.Contains(fmt.Sprint(out), "xnd_") || e.rows() != 0 || e.fake.calls.Load() != 0 {
				t.Fatalf("tidak boleh bocor/menyentuh apa pun: %v", out)
			}
			if st, _ := e.call("callback", map[string]any{"id": "x", "external_id": "y"}, tokenHeader(cbToken)); st != 503 {
				t.Fatalf("callback = %d", st)
			}
		})
	}
}

func TestSettingsFromPluginConfig(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	t.Setenv(plugins.EnvName("xendit", "secret_key"), "")
	t.Setenv(plugins.EnvName("xendit", "callback_token"), "")
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO _plugins (name, version, config) VALUES ('xendit','0.5.0',$1::jsonb)`,
		`{"secret_key":"xnd_production_CFGkey1","callback_token":"token-dari-config"}`); err != nil {
		t.Fatal(err)
	}
	// Rahasia hanya dari env: nilai di database diabaikan.
	if st, out := e.call("invoice", map[string]any{"order_id": "A", "amount": 1000}, nil); st != 503 {
		t.Fatalf("rahasia di database harus diabaikan: %d %v", st, out)
	}
	t.Setenv(plugins.EnvName("xendit", "secret_key"), "xnd_production_ENVkey1")
	t.Setenv(plugins.EnvName("xendit", "callback_token"), "token-dari-env")
	inv := e.invoice("A", 1000)
	if st, _ := e.call("callback", notif(inv, "PAID", 1000, nil), tokenHeader("token-dari-config")); st != 401 && st != 403 {
		t.Fatalf("token dari database harus ditolak: %d", st)
	}
	if st, _ := e.call("callback", notif(inv, "PAID", 1000, nil), tokenHeader("token-dari-env")); st != 200 {
		t.Fatalf("callback = %d", st)
	}
}

func TestInvoiceProviderFailuresLeaveNoTransaction(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	check := func(name string, status int, body string, want int) {
		t.Helper()
		e.fake.mu.Lock()
		e.fake.status, e.fake.body = status, body
		e.fake.mu.Unlock()
		st, out := e.call("invoice", map[string]any{"order_id": "A", "amount": 1000}, nil)
		if st != want || e.rows() != 0 {
			t.Fatalf("%s: %d %v rows=%d", name, st, out, e.rows())
		}
		if s := fmt.Sprint(out); strings.Contains(s, "RAHASIA") || strings.Contains(s, secretKey) {
			t.Fatalf("%s: bocor: %s", name, s)
		}
	}
	check("validasi", 400, `{"error_code":"API_VALIDATION_ERROR","message":"amount minimal 10000 api_key=RAHASIA"}`, 422)
	check("400 lain", 400, `{"error_code":"DUPLICATE_ERROR","message":"x"}`, 500)
	check("api key salah", 401, `{"error_code":"INVALID_API_KEY","message":"Invalid API key"}`, 500)
	check("5xx", 503, `<html>`, 500)
	check("tanpa id", 200, `{"invoice_url":"https://x"}`, 500)
	check("tanpa url", 200, `{"id":"inv-9"}`, 500)
	check("id kontrol", 200, `{"id":"a\u0000b","invoice_url":"https://x"}`, 500)
	check("id kepanjangan", 200, `{"id":"`+strings.Repeat("a", 101)+`","invoice_url":"https://x"}`, 500)
	e.fake.mu.Lock()
	e.fake.status, e.fake.body = 400, `{"error_code":"API_VALIDATION_ERROR","message":"a api_key=RAHASIA b"}`
	e.fake.mu.Unlock()
	_, out := e.call("invoice", map[string]any{"order_id": "A", "amount": 1000}, nil)
	errs := out["data"].(map[string]any)["errors"].([]string)
	if len(errs) != 1 || strings.Contains(errs[0], "RAHASIA") {
		t.Fatalf("errors: %v", errs)
	}
	e.fake.mu.Lock()
	e.fake.body = `{"error_code":"API_VALIDATION_ERROR","message":"` + strings.Repeat("é", 300) + `"}`
	e.fake.mu.Unlock()
	_, out = e.call("invoice", map[string]any{"order_id": "A", "amount": 1000}, nil)
	if errs := out["data"].(map[string]any)["errors"].([]string); len(errs) != 1 || len([]rune(errs[0])) != 200 {
		t.Fatalf("pesan harus dipotong 200 karakter: %d", len([]rune(errs[0])))
	}
}

func TestInvoiceServerDownAndRedirect(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer other.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	reg := plugins.NewRegistry()
	reg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	_ = reg.Load(xendit.New(xendit.Options{InvoiceURL: redirect.URL, Logger: reg.Logger}))
	reg.SetEnabled("xendit", true)
	e.reg = reg
	if st, _ := e.call("invoice", map[string]any{"order_id": "A", "amount": 1000}, nil); st != 500 || hits.Load() != 0 {
		t.Fatalf("redirect: status=%d hits=%d", st, hits.Load())
	}
	e.fake.srv.Close()
	reg2 := plugins.NewRegistry()
	reg2.Logger = reg.Logger
	_ = reg2.Load(xendit.New(xendit.Options{InvoiceURL: e.fake.srv.URL, Logger: reg.Logger}))
	reg2.SetEnabled("xendit", true)
	e.reg = reg2
	if st, _ := e.call("invoice", map[string]any{"order_id": "A", "amount": 1000}, nil); st != 500 || e.rows() != 0 {
		t.Fatalf("server mati: %d rows=%d", st, e.rows())
	}
}

func TestInvoiceResolveOverridesAmount(t *testing.T) {
	e := newEnv(t, xendit.Options{Resolve: func(_ context.Context, _ *plugins.Request, orderID string, requested int64) (int64, error) {
		switch orderID {
		case "TAK-ADA":
			return 0, &plugins.Error{Status: 404, Message: "Pesanan tidak ditemukan."}
		case "RUSAK":
			return 0, nil
		}
		return 99000, nil
	}})
	st, out := e.call("invoice", map[string]any{"order_id": "INV-9", "amount": 1}, nil)
	if st != 201 || out["amount"] != float64(99000) || e.row(out["id"].(string)).amount != 99000 || e.fake.last["amount"] != float64(99000) {
		t.Fatalf("%d %v %v", st, out, e.fake.last)
	}
	if st, _ := e.call("invoice", map[string]any{"order_id": "TAK-ADA", "amount": 5}, nil); st != 404 {
		t.Fatal(st)
	}
	if st, _ := e.call("invoice", map[string]any{"order_id": "RUSAK", "amount": 5}, nil); st != 500 {
		t.Fatal(st)
	}
}

func TestCallbackPaidOnceIdempotentAndTerminal(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	inv := e.invoice("INV-1", 150000)
	n := notif(inv, "PAID", 150000, map[string]any{"paid_amount": 150000})
	st, out := e.cb(n)
	if st != 200 || out["status"] != "paid" {
		t.Fatalf("%d %v", st, out)
	}
	r := e.row(inv.id)
	if r.status != "paid" || r.check != "verified" || r.method != "BANK_TRANSFER/BCA" || r.paidAt == nil || *r.ref != inv.invoiceID {
		t.Fatalf("baris: %+v", r)
	}
	paidAt := *r.paidAt
	for i := 0; i < 3; i++ {
		if st, out := e.cb(n); st != 200 || out["status"] != "paid" {
			t.Fatalf("ulang %d %v", st, out)
		}
	}
	if *e.row(inv.id).paidAt != paidAt {
		t.Fatal("paid_at bergeser")
	}
	// PENDING/EXPIRED terlambat tidak menurunkan status.
	for _, s := range []string{"PENDING", "EXPIRED"} {
		st, out := e.cb(notif(inv, s, 150000, nil))
		if st != 200 || out["status"] != "paid" || e.row(inv.id).status != "paid" {
			t.Fatalf("%s: %d %v", s, st, out)
		}
	}
	// SETTLED sama dengan PAID, huruf kecil pun diterima.
	inv2 := e.invoice("INV-2", 1000)
	if st, out := e.cb(notif(inv2, "settled", 1000, nil)); st != 200 || out["status"] != "paid" {
		t.Fatalf("settled: %d %v", st, out)
	}
}

func TestCallbackStatusMapping(t *testing.T) {
	for _, c := range []struct{ status, want string }{
		{"PAID", "paid"}, {"SETTLED", "paid"}, {"PENDING", "pending"}, {"EXPIRED", "expired"}, {"FAILED", "failed"},
	} {
		e := newEnv(t, xendit.Options{})
		inv := e.invoice("INV", 1000)
		st, out := e.cb(notif(inv, c.status, 1000, nil))
		if st != 200 || out["status"] != c.want {
			t.Fatalf("%s: %d %v", c.status, st, out)
		}
		r := e.row(inv.id)
		if r.status != c.want || r.check != "verified" || (c.want == "paid") != (r.paidAt != nil) {
			t.Fatalf("%s: %+v", c.status, r)
		}
	}
	// Status tak dikenal: diabaikan dengan 200.
	e := newEnv(t, xendit.Options{})
	inv := e.invoice("INV", 1000)
	st, out := e.cb(notif(inv, "STATUS_BARU", 1000, nil))
	if st != 200 || out["ignored"] != true || e.row(inv.id).status != "pending" {
		t.Fatalf("%d %v", st, out)
	}
	// Expired adalah akhir.
	e.cb(notif(inv, "EXPIRED", 1000, nil))
	if _, out := e.cb(notif(inv, "PAID", 1000, nil)); out["ignored"] != true || e.row(inv.id).status != "expired" {
		t.Fatalf("expired harus akhir: %v", out)
	}
}

func TestCallbackRejectsBadToken(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	inv := e.invoice("INV", 1000)
	n := notif(inv, "PAID", 1000, nil)
	for name, h := range map[string]http.Header{
		"tanpa header": nil,
		"token salah":  tokenHeader("token-salah-sama-sekali"),
		"awalan":       tokenHeader(cbToken[:len(cbToken)-1]),
		"akhiran":      tokenHeader(cbToken + "x"),
		"huruf besar":  tokenHeader(strings.ToUpper(cbToken)),
		"token kosong": tokenHeader(""),
		"header lain":  {"X-Token": {cbToken}},
		"bearer":       {"Authorization": {"Bearer " + cbToken}},
	} {
		st, out := e.call("callback", n, h)
		if st != 401 || out["data"].(map[string]any)["code"] != "invalid_callback_token" {
			t.Fatalf("%s: %d %v", name, st, out)
		}
		if r := e.row(inv.id); r.status != "pending" || r.paidAt != nil {
			t.Fatalf("%s: berubah %+v", name, r)
		}
	}
	if r := e.row(inv.id); r.check != "invalid_signature" {
		t.Fatalf("baris pending harus ditandai: %+v", r)
	}
	// Callback sah menghapus tanda itu.
	if st, _ := e.cb(notif(inv, "PENDING", 1000, nil)); st != 200 || e.row(inv.id).check != "verified" {
		t.Fatalf("setelah callback sah: %+v", e.row(inv.id))
	}
	// Token palsu tidak menandai baris yang sudah berakhir atau milik plugin lain.
	e.cb(notif(inv, "EXPIRED", 1000, nil))
	e.call("callback", n, tokenHeader("x"))
	if r := e.row(inv.id); r.status != "expired" || r.check != "verified" {
		t.Fatalf("%+v", r)
	}
	var other string
	_ = e.pool.QueryRow(context.Background(), `INSERT INTO _payment_transactions (plugin, order_id, amount, method) VALUES ('midtrans','X',1000,'snap') RETURNING id::text`).Scan(&other)
	e.call("callback", map[string]any{"id": "a", "external_id": other, "status": "PAID", "amount": 1000}, tokenHeader("x"))
	if e.row(other).check != "none" {
		t.Fatal("baris plugin lain ditandai")
	}
}

func TestCallbackUnknownMalformedAndMismatch(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	inv := e.invoice("INV", 150000)
	unknown := invoice{id: "33333333-3333-4333-8333-333333333333", invoiceID: "inv-x"}
	if st, out := e.cb(notif(unknown, "PAID", 150000, nil)); st != 404 || out["data"].(map[string]any)["code"] != "transaction_not_found" {
		t.Fatalf("tak dikenal: %d %v", st, out)
	}
	if st, _ := e.cb(notif(invoice{id: "bukan-uuid", invoiceID: "x"}, "PAID", 150000, nil)); st != 404 {
		t.Fatalf("bukan uuid: %d", st)
	}
	for name, body := range map[string]any{
		"bukan json": "{", "kosong": map[string]any{}, "tanpa id": map[string]any{"external_id": inv.id, "status": "PAID", "amount": 1},
		"id kontrol": map[string]any{"id": "a\u0000", "external_id": inv.id, "status": "PAID", "amount": 1}, "array": "[]",
	} {
		if st, _ := e.cb(body); st != 400 {
			t.Fatalf("%s = %d", name, st)
		}
	}
	// Id invoice berbeda dari yang tercatat.
	st, out := e.cb(notif(invoice{id: inv.id, invoiceID: "inv-lain"}, "PAID", 150000, nil))
	if st != 409 || out["data"].(map[string]any)["code"] != "provider_ref_mismatch" {
		t.Fatalf("ref: %d %v", st, out)
	}
	// Nominal.
	for name, amt := range map[string]any{"lebih kecil": 1000, "pecahan": 150000.5, "nol": 0, "negatif": -150000, "teks": "abc", "kosong": nil} {
		st, out := e.cb(notif(inv, "PAID", amt, nil))
		if st != 409 && st != 400 {
			t.Fatalf("%s: %d %v", name, st, out)
		}
		if r := e.row(inv.id); r.status != "pending" || r.paidAt != nil {
			t.Fatalf("%s: berubah %+v", name, r)
		}
	}
	// paid_amount berbeda dari tagihan.
	for name, paid := range map[string]any{"kurang": 100000, "lebih": 200000, "nol": 0} {
		if st, out := e.cb(notif(inv, "PAID", 150000, map[string]any{"paid_amount": paid})); st != 409 || out["data"].(map[string]any)["code"] != "amount_mismatch" {
			t.Fatalf("paid_amount %s: %d %v", name, st, out)
		}
	}
	if e.row(inv.id).status != "pending" {
		t.Fatal("berubah")
	}
	// Angka berbentuk desimal bulat (150000.0) dan paid_amount sama diterima.
	if st, out := e.cb(notif(inv, "PAID", json.Number("150000.0"), map[string]any{"paid_amount": json.Number("150000.00")})); st != 200 || out["status"] != "paid" {
		t.Fatalf("desimal bulat: %d %v", st, out)
	}
}

func TestCallbackConcurrentDuplicates(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	inv := e.invoice("INV", 1000)
	n := notif(inv, "PAID", 1000, nil)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if st, out := e.cb(n); st != 200 || out["status"] != "paid" {
				t.Errorf("%d %v", st, out)
			}
		}()
	}
	wg.Wait()
	if r := e.row(inv.id); r.status != "paid" || r.check != "verified" || e.rows() != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestStaleCallbackCannotOverwriteConcurrentFinalStatus(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	inv := e.invoice("INV", 1000)
	ctx := context.Background()
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE _payment_transactions SET status='expired', callback_check='verified' WHERE id=$1::uuid`, inv.id); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		e.cb(notif(inv, "PENDING", 1000, nil))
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
	if r := e.row(inv.id); r.status != "expired" {
		t.Fatalf("status akhir tertimpa: %+v", r)
	}
}

func TestOnlyXenditRowsAreTouched(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	var other string
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO _payment_transactions (plugin, order_id, amount, method, provider_ref) VALUES ('midtrans','X',1000,'snap','inv-m') RETURNING id::text`).Scan(&other); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.cb(map[string]any{"id": "inv-m", "external_id": other, "status": "PAID", "amount": 1000}); st != 404 {
		t.Fatalf("transaksi plugin lain = %d", st)
	}
	if e.row(other).status != "pending" {
		t.Fatal("transaksi plugin lain berubah")
	}
}

func TestMethodFallbackAndManifest(t *testing.T) {
	e := newEnv(t, xendit.Options{})
	inv := e.invoice("INV", 1000)
	if st, _ := e.cb(notif(inv, "PENDING", 1000, map[string]any{"payment_method": "QR_CODE", "payment_channel": ""})); st != 200 {
		t.Fatal(st)
	}
	if r := e.row(inv.id); r.method != "QR_CODE" {
		t.Fatalf("tanpa channel: %+v", r)
	}
	// Metode yang tidak masuk akal (terlalu panjang) diganti nilai awal, bukan menggagalkan callback.
	if st, _ := e.cb(notif(inv, "PENDING", 1000, map[string]any{"payment_method": strings.Repeat("y", 61), "payment_channel": ""})); st != 200 {
		t.Fatal(st)
	}
	if r := e.row(inv.id); r.method != "invoice" {
		t.Fatalf("method panjang harus diabaikan: %+v", r)
	}
	// paid_amount hanya diperiksa untuk status paid.
	if st, _ := e.cb(notif(inv, "EXPIRED", 1000, map[string]any{"paid_amount": 0})); st != 200 || e.row(inv.id).status != "expired" {
		t.Fatalf("expired dengan paid_amount 0: %+v", e.row(inv.id))
	}
	r := plugins.NewRegistry()
	if err := r.Load(xendit.New(xendit.Options{})); err != nil {
		t.Fatal(err)
	}
	m, _ := r.Meta("xendit")
	routes := r.Routes()
	if m.Title != "Xendit" || !m.Official || len(routes) != 2 || routes[0].Path != "/api/plugins/xendit/callback" || routes[0].Auth != plugins.AuthPublic ||
		routes[1].Path != "/api/plugins/xendit/invoice" || routes[1].Auth != plugins.AuthUser {
		t.Fatalf("%+v %+v", m, routes)
	}
}

// envName mode server yang dilaporkan ke plugin: dev, kecuali tes mengatur prod.
func (e *env) envName() string {
	if e.prod {
		return "production"
	}
	return "dev"
}
