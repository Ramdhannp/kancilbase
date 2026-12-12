// Package xendit adalah plugin resmi pembayaran lewat Xendit Invoice.
//
//	POST /api/plugins/xendit/invoice   (login)   membuat invoice, mengembalikan invoice_url
//	POST /api/plugins/xendit/callback  (publik)  callback invoice; header x-callback-token diverifikasi
//
// Seperti plugin Midtrans, setiap invoice adalah satu baris _payment_transactions. Id baris itu
// dikirim ke Xendit sebagai external_id (unik per percobaan); id invoice Xendit disimpan di
// provider_ref dan dicocokkan lagi pada setiap callback.
package xendit

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	neturl "net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ramdhannp/kancilbase/internal/hooks"
	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/plugins/paykit"
	"github.com/Ramdhannp/kancilbase/internal/records"
)

// Name nama plugin; juga segmen URL dan nilai _payment_transactions.plugin.
const Name = "xendit"

// Version versi plugin ini.
const Version = "0.5.0"

const (
	invoiceURL = "https://api.xendit.co/v2/invoices"

	// maxAmount batas nominal satu invoice yang dikirim plugin ini (rupiah); Xendit menolak yang
	// melebihi batas akunnya sendiri.
	maxAmount       = 1_000_000_000
	maxProviderBody = 1 << 20
	maxInvoiceID    = 100
)

var secretKeyFormat = regexp.MustCompile(`^xnd_(development|production)_[A-Za-z0-9]+$`)

// Options mengatur plugin. Nilai nol cukup untuk produksi.
type Options struct {
	// HTTPClient klien untuk memanggil Xendit (bawaan: batas 10 detik, tidak mengikuti redirect).
	HTTPClient *http.Client
	// InvoiceURL mengganti alamat API invoice (untuk tes).
	InvoiceURL string
	// Resolve menentukan nominal yang ditagih untuk sebuah pesanan, menggantikan pengaturan
	// amount_source (untuk aplikasi yang memasang plugin dari kode sendiri). requested = nominal dari
	// klien atau 0 bila tidak dikirim. Error bertipe *plugins.Error diteruskan.
	Resolve func(ctx context.Context, req *plugins.Request, orderID string, requested int64) (int64, error)
	// Limits batas laju callback per IP (nilai nol = bawaan paykit).
	Limits paykit.Limits
	Logger *slog.Logger
}

type plug struct {
	o   Options
	lim *paykit.Limiter
}

// New membuat plugin Xendit.
func New(o Options) plugins.Plugin { return &plug{o: o, lim: paykit.NewLimiter(o.Limits)} }

func (p *plug) Manifest() plugins.Manifest {
	return plugins.Manifest{Name: Name, Version: Version, Meta: plugins.Meta{
		Title:       "Xendit",
		Description: "Pembayaran lewat Xendit: invoice, virtual account, dan e-wallet dengan verifikasi callback token.",
		Author:      "KancilBase",
		Official:    true,
	}, Settings: settingSpecs()}
}

// settingSpecs skema pengaturan: kedua pengaturan rahasia (hanya env).
func settingSpecs() []plugins.SettingSpec {
	return append([]plugins.SettingSpec{
		{Key: "secret_key", Label: "Secret API key", Type: plugins.TypeString, Required: true, Secret: true,
			Hint: "Dari dashboard Xendit. Isi lewat variabel lingkungan, bukan admin UI."},
		{Key: "callback_token", Label: "Callback verification token", Type: plugins.TypeString, Required: true, Secret: true,
			Hint: "Token verifikasi callback dari dashboard Xendit (minimal 8 karakter). Isi lewat variabel lingkungan."},
	}, paykit.SettingSpecs()...)
}

func (p *plug) Register(r *plugins.Registry) error {
	return r.RegisterRoutes(Name,
		plugins.Route{Method: http.MethodPost, Path: "invoice", Auth: plugins.AuthUser, Run: p.invoice},
		plugins.Route{Method: http.MethodPost, Path: "callback", Auth: plugins.AuthPublic, Run: p.callback},
	)
}

func (p *plug) logger() *slog.Logger {
	if p.o.Logger != nil {
		return p.o.Logger
	}
	return slog.Default()
}

func (p *plug) client() *http.Client {
	if p.o.HTTPClient != nil {
		return p.o.HTTPClient
	}
	return &http.Client{
		Timeout: 10 * time.Second,
		// Header Authorization membawa secret key: jangan pernah diikutkan ke alamat lain.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// ---- pengaturan ----

type settings struct{ secretKey, callbackToken string }

func notConfigured() error {
	return &plugins.Error{Status: http.StatusServiceUnavailable, Message: "Plugin Xendit belum dikonfigurasi.", Data: map[string]any{"code": "plugin_not_configured"}, Expose: true}
}

// loadSettings: secret_key wajib berformat Xendit; callback_token wajib (minimal 8 karakter, tanpa
// spasi atau karakter kontrol). Pesan galat sengaja tidak menyebut nilai apa pun.
func (p *plug) loadSettings(ctx context.Context, db records.DB) (settings, error) {
	var s settings
	var err error
	if s.secretKey, _, err = plugins.Setting(ctx, db, Name, "secret_key"); err != nil {
		return s, err
	}
	if s.callbackToken, _, err = plugins.Setting(ctx, db, Name, "callback_token"); err != nil {
		return s, err
	}
	if !secretKeyFormat.MatchString(s.secretKey) {
		return s, notConfigured()
	}
	if len(s.callbackToken) < 8 || len(s.callbackToken) > 200 || strings.ContainsAny(s.callbackToken, " \t") || paykit.HasControl(s.callbackToken) {
		return s, notConfigured()
	}
	return s, nil
}

// ---- invoice ----

type invoiceResponse struct {
	ID          string `json:"id"`
	InvoiceURL  string `json:"invoice_url"`
	ExpiryDate  string `json:"expiry_date"`
	ErrorCode   string `json:"error_code"`
	Message     string `json:"message"`
	ErrorsField []any  `json:"errors"`
}

func (p *plug) invoice(ctx context.Context, req *plugins.Request) (*plugins.Response, error) {
	in, err := paykit.ParseCheckout(req.Body, maxAmount)
	if err != nil {
		return nil, err
	}
	st, err := p.loadSettings(ctx, req.DB)
	if err != nil {
		return nil, err
	}
	amount, err := p.amount(ctx, req, in)
	if err != nil {
		return nil, err
	}

	var out map[string]any
	// Baris dibuat dan Xendit dipanggil dalam satu transaksi: bila Xendit gagal, baris ikut
	// dibatalkan sehingga tidak ada transaksi pending yatim.
	err = plugins.Scope(ctx, req.DB, func(db records.DB) error {
		id, err := paykit.InsertTransaction(ctx, db, Name, in.OrderID, amount, "invoice")
		if err != nil {
			return err
		}
		inv, err := p.createInvoice(ctx, st, id, in, amount)
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `UPDATE _payment_transactions SET provider_ref = $2 WHERE id = $1::uuid`, id, inv.ID); err != nil {
			return err
		}
		out = map[string]any{
			"id": id, "order_id": in.OrderID, "amount": amount, "status": "pending",
			"invoice_id": inv.ID, "invoice_url": inv.InvoiceURL, "expiry_date": inv.ExpiryDate,
		}
		return nil
	})
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			return nil, fmt.Errorf("xendit: id invoice sudah dipakai transaksi lain: %w", err)
		}
		return nil, err
	}
	return plugins.JSONResponse(http.StatusCreated, out), nil
}

// amount nominal yang ditagih: Options.Resolve bila ada, selain itu sesuai pengaturan amount_source
// (nominal dari klien diabaikan kecuali amount_source=client di mode dev).
func (p *plug) amount(ctx context.Context, req *plugins.Request, in *paykit.Checkout) (int64, error) {
	if p.o.Resolve != nil {
		var requested int64
		if in.Amount != nil {
			requested = *in.Amount
		}
		amount, err := p.o.Resolve(ctx, req, in.OrderID, requested)
		if err != nil {
			return 0, err
		}
		if amount <= 0 || amount > maxAmount {
			return 0, fmt.Errorf("xendit: Resolve mengembalikan nominal tidak valid: %d", amount)
		}
		return amount, nil
	}
	o, err := paykit.LoadOrders(ctx, req.DB, Name)
	if err != nil {
		return 0, err
	}
	return o.Amount(ctx, req, in, maxAmount, p.logger())
}

func (p *plug) createInvoice(ctx context.Context, st settings, id string, in *paykit.Checkout, amount int64) (*invoiceResponse, error) {
	payload := map[string]any{
		"external_id": id, "amount": amount, "currency": "IDR",
		"description": "Pesanan " + in.OrderID,
	}
	if c := in.Customer; c != nil {
		if c.Email != "" {
			payload["payer_email"] = c.Email
		}
		cust := map[string]any{}
		if c.Name != "" {
			cust["given_names"] = c.Name
		}
		if c.Email != "" {
			cust["email"] = c.Email
		}
		if c.Phone != "" {
			cust["mobile_number"] = c.Phone
		}
		if len(cust) > 0 {
			payload["customer"] = cust
		}
	}
	body, _ := json.Marshal(payload)
	url := p.o.InvoiceURL
	if url == "" {
		url = invoiceURL
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hr.SetBasicAuth(st.secretKey, "")
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "application/json")
	resp, err := p.client().Do(hr)
	if err != nil {
		return nil, fmt.Errorf("xendit: panggilan invoice gagal: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxProviderBody))
	var ir invoiceResponse
	_ = json.Unmarshal(raw, &ir)
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300 && ir.ID != "" && ir.InvoiceURL != "" &&
		len(ir.ID) <= maxInvoiceID && !paykit.HasControl(ir.ID):
		return &ir, nil
	case resp.StatusCode == http.StatusBadRequest && ir.ErrorCode == "API_VALIDATION_ERROR",
		resp.StatusCode == http.StatusUnprocessableEntity:
		// Data invoice ditolak Xendit (mis. nominal di bawah minimum): kesalahan pemanggil.
		msg := ir.Message
		if utf8.RuneCountInString(msg) > 200 {
			msg = string([]rune(msg)[:200])
		}
		return nil, &plugins.Error{Status: http.StatusUnprocessableEntity, Message: "Xendit menolak data invoice.",
			Data: map[string]any{"code": "provider_rejected", "errors": []string{hooks.RedactText(msg)}}}
	default:
		// Secret key salah (401/403), 5xx, atau balasan tak terduga: masalah konfigurasi/penyedia;
		// detail hanya di log server (status saja, tanpa isi balasan).
		return nil, fmt.Errorf("xendit: API invoice membalas status %d", resp.StatusCode)
	}
}

// ---- callback ----

type notification struct {
	ID            string      `json:"id"`
	ExternalID    string      `json:"external_id"`
	Status        string      `json:"status"`
	Amount        json.Number `json:"amount"`
	PaidAmount    json.Number `json:"paid_amount"`
	PaymentMethod string      `json:"payment_method"`
	PaymentChanel string      `json:"payment_channel"`
}

// rupiah mengubah angka JSON menjadi rupiah utuh; pecahan selain nol dan nilai tak masuk akal ditolak.
func rupiah(n json.Number) (int64, bool) {
	if n == "" {
		return 0, false
	}
	f, err := n.Float64()
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 || f > maxAmount || f != math.Trunc(f) {
		return 0, false
	}
	return int64(f), true
}

// mapStatus status invoice Xendit → status _payment_transactions. ok=false bila tidak dikenal.
func mapStatus(s string) (status, note string, ok bool) {
	switch strings.ToUpper(s) {
	case "PAID", "SETTLED":
		return "paid", "", true
	case "PENDING":
		return "pending", "", true
	case "EXPIRED":
		return "expired", "kedaluwarsa", true
	case "FAILED":
		return "failed", "pembayaran gagal", true
	}
	return "", "", false
}

func tokenValid(got, want string) bool {
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// externalID membaca external_id dari body yang belum terpercaya, hanya untuk menandai percobaan palsu.
func externalID(body []byte) string {
	var x struct {
		ExternalID string `json:"external_id"`
	}
	_ = json.Unmarshal(body, &x)
	return x.ExternalID
}

func (p *plug) callback(ctx context.Context, req *plugins.Request) (*plugins.Response, error) {
	if err := p.lim.Allow(req.RemoteIP); err != nil {
		return nil, err
	}
	st, err := p.loadSettings(ctx, req.DB)
	if err != nil {
		return nil, err
	}
	if !tokenValid(req.Header.Get("X-Callback-Token"), st.callbackToken) {
		p.lim.Invalid(req.RemoteIP)
		if err := paykit.FlagInvalid(ctx, req.DB, Name, externalID(req.Body)); err != nil {
			p.logger().Warn("xendit: gagal menandai callback tidak valid", "err", err)
		}
		p.logger().Warn("xendit: callback dengan token tidak valid ditolak")
		return nil, &plugins.Error{Status: http.StatusUnauthorized, Message: "Callback token tidak valid.", Data: map[string]any{"code": "invalid_callback_token"}}
	}
	var n notification
	dec := json.NewDecoder(bytes.NewReader(req.Body))
	dec.UseNumber()
	if err := dec.Decode(&n); err != nil || n.ExternalID == "" || n.ID == "" || len(n.ID) > maxInvoiceID || paykit.HasControl(n.ID) {
		return nil, paykit.BadRequest("Callback tidak valid.", "body")
	}
	if !paykit.IsUUID(n.ExternalID) {
		return nil, &plugins.Error{Status: http.StatusNotFound, Message: "Transaksi tidak ditemukan.", Data: map[string]any{"code": "transaction_not_found"}}
	}
	newStatus, note, known := mapStatus(n.Status)
	if !known {
		p.logger().Warn("xendit: status callback tidak dikenal; diabaikan", "status", hooks.RedactText(n.Status))
		return plugins.JSONResponse(http.StatusOK, map[string]any{"ok": true, "ignored": true}), nil
	}
	amount, okAmount := rupiah(n.Amount)
	orders, err := paykit.LoadOrders(ctx, req.DB, Name)
	if err != nil {
		return nil, err
	}
	if newStatus != "pending" {
		// Token callback saja tidak cukup untuk menandai lunas/gagal/kedaluwarsa: konfirmasi dulu ke
		// API Xendit. Dilakukan di luar transaksi (panggilan jaringan tidak menahan kunci baris), dan
		// dilewati untuk callback duplikat yang memang tidak mengubah apa pun.
		if err := p.confirm(ctx, req.DB, st, &n, newStatus); err != nil {
			return nil, err
		}
	}

	var result map[string]any
	err = plugins.Scope(ctx, req.DB, func(db records.DB) error {
		locked, found, err := paykit.LockTransaction(ctx, db, Name, n.ExternalID)
		if err != nil {
			return err
		}
		if !found {
			return &plugins.Error{Status: http.StatusNotFound, Message: "Transaksi tidak ditemukan.", Data: map[string]any{"code": "transaction_not_found"}}
		}
		// Callback harus untuk invoice yang kita buat: id invoice dan nominal cocok dengan catatan.
		if locked.ProviderRef == nil || *locked.ProviderRef != n.ID {
			p.logger().Error("xendit: id invoice callback tidak cocok dengan transaksi", "transaction", n.ExternalID)
			return &plugins.Error{Status: http.StatusConflict, Message: "Id invoice tidak cocok dengan transaksi.", Data: map[string]any{"code": "provider_ref_mismatch"}}
		}
		paidOK := true
		if newStatus == "paid" {
			// Pembayaran sah hanya bila nominal terbayar (bila dilaporkan) sama dengan tagihan.
			if paid, hasPaid := rupiah(n.PaidAmount); n.PaidAmount != "" && (!hasPaid || paid != locked.Amount) {
				paidOK = false
			}
		}
		if !okAmount || amount != locked.Amount || !paidOK {
			p.logger().Error("xendit: nominal callback tidak cocok dengan transaksi", "transaction", n.ExternalID)
			return &plugins.Error{Status: http.StatusConflict, Message: "Nominal callback tidak cocok dengan transaksi.", Data: map[string]any{"code": "amount_mismatch"}}
		}
		cur := locked.Status
		result = map[string]any{"ok": true, "status": cur}
		if paykit.Settled(cur, newStatus) {
			result["ignored"] = newStatus != cur
			return nil // status akhir, duplikat, atau mundur: tidak mengubah apa pun
		}
		method := strings.TrimSpace(n.PaymentMethod)
		if ch := strings.TrimSpace(n.PaymentChanel); method != "" && ch != "" {
			method += "/" + ch
		}
		if method == "" || len(method) > 60 || paykit.HasControl(method) {
			method = "invoice"
		}
		_, err = db.Exec(ctx, `UPDATE _payment_transactions SET
				status = $2, callback_check = 'verified', method = $3, message = NULLIF($4, ''),
				paid_at = CASE WHEN $2 IN ('paid', 'refunded') THEN COALESCE(paid_at, now()) ELSE paid_at END,
				updated_at = now()
			WHERE id = $1::uuid`, n.ExternalID, newStatus, method, note)
		if err != nil {
			return err
		}
		result["status"] = newStatus
		// Status pesanan ikut diperbarui di transaksi yang sama: bila gagal, callback ini batal dan
		// Xendit mengirim ulang (transaksi masih pending), jadi pesanan tidak tertinggal.
		return orders.Sync(ctx, req.Records, p.logger(), locked.OrderID, newStatus)
	})
	if err != nil {
		return nil, err
	}
	return plugins.JSONResponse(http.StatusOK, result), nil
}

// confirm memastikan ke API Xendit (GET invoice) bahwa invoice benar ada, milik transaksi ini,
// bernominal sama, dan berstatus seperti yang dilaporkan callback. Dilewati bila transaksi tidak
// ada, id invoice tidak cocok, atau callback ini tidak akan mengubah apa pun (selesai/duplikat);
// kasus itu ditangani apa adanya oleh pemeriksaan di transaksi berikutnya.
func (p *plug) confirm(ctx context.Context, db records.DB, st settings, n *notification, newStatus string) error {
	locked, found, err := paykit.LockTransaction(ctx, db, Name, n.ExternalID)
	if err != nil {
		return err
	}
	if !found || locked.ProviderRef == nil || *locked.ProviderRef != n.ID || paykit.Settled(locked.Status, newStatus) {
		return nil
	}
	inv, err := p.fetchInvoice(ctx, st, n.ID)
	if err != nil {
		return err
	}
	status, _, known := mapStatus(inv.Status)
	amount, okAmount := rupiah(inv.Amount)
	if inv.ExternalID != n.ExternalID || !known || status != newStatus || !okAmount || amount != locked.Amount {
		p.logger().Error("xendit: konfirmasi ke API Xendit tidak cocok dengan callback", "transaction", n.ExternalID, "reported", hooks.RedactText(n.Status), "actual", hooks.RedactText(inv.Status))
		return &plugins.Error{Status: http.StatusConflict, Message: "Konfirmasi ke Xendit tidak cocok dengan callback.", Data: map[string]any{"code": "provider_mismatch"}}
	}
	return nil
}

type invoiceDetail struct {
	ID         string      `json:"id"`
	ExternalID string      `json:"external_id"`
	Status     string      `json:"status"`
	Amount     json.Number `json:"amount"`
}

// fetchInvoice GET {invoice}/{id}. Gagal menjangkau Xendit = 503 agar Xendit mengirim ulang callback.
func (p *plug) fetchInvoice(ctx context.Context, st settings, id string) (*invoiceDetail, error) {
	base := p.o.InvoiceURL
	if base == "" {
		base = invoiceURL
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/"+neturl.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	hr.SetBasicAuth(st.secretKey, "")
	hr.Header.Set("Accept", "application/json")
	unavailable := func(cause string) error {
		p.logger().Error("xendit: konfirmasi invoice gagal", "cause", cause)
		return &plugins.Error{Status: http.StatusServiceUnavailable, Expose: true, RetryAfter: 30,
			Message: "Tidak bisa mengonfirmasi ke Xendit sekarang. Coba kirim ulang.", Data: map[string]any{"code": "provider_unavailable"}}
	}
	resp, err := p.client().Do(hr)
	if err != nil {
		return nil, unavailable("transport")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxProviderBody))
	switch {
	case resp.StatusCode == http.StatusNotFound:
		// Invoice dengan id itu tidak ada di Xendit: callback palsu atau salah akun.
		return nil, &plugins.Error{Status: http.StatusConflict, Message: "Konfirmasi ke Xendit tidak cocok dengan callback.", Data: map[string]any{"code": "provider_mismatch"}}
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return nil, unavailable("status " + strconv.Itoa(resp.StatusCode))
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var d invoiceDetail
	if err := dec.Decode(&d); err != nil {
		return nil, unavailable("balasan bukan JSON")
	}
	return &d, nil
}
