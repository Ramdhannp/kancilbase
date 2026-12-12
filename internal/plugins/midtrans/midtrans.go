// Package midtrans adalah plugin resmi pembayaran lewat Midtrans Snap.
//
//	POST /api/plugins/midtrans/checkout  (login)   membuat transaksi Snap, mengembalikan token
//	POST /api/plugins/midtrans/callback  (publik)  notifikasi pembayaran; tanda tangan diverifikasi
//
// Setiap transaksi adalah satu baris _payment_transactions. Id baris itulah yang dikirim ke
// Midtrans sebagai order_id (unik per percobaan, jadi pesanan yang sama boleh dibayar ulang); nomor
// pesanan aplikasi dikirim sebagai custom_field1 dan disimpan di kolom order_id.
package midtrans

import (
	"bytes"
	"context"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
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
const Name = "midtrans"

// Version versi plugin ini.
const Version = "0.5.0"

const (
	snapSandbox    = "https://app.sandbox.midtrans.com/snap/v1/transactions"
	snapProduction = "https://app.midtrans.com/snap/v1/transactions"

	maxAmount       = 99_999_999_999 // batas gross_amount Midtrans (rupiah)
	maxProviderBody = 1 << 20
)

var (
	serverKeyFormat = regexp.MustCompile(`^(SB-)?Mid-server-[A-Za-z0-9_-]+$`)
	clientKeyFormat = regexp.MustCompile(`^(SB-)?Mid-client-[A-Za-z0-9_-]+$`)
)

// Options mengatur plugin. Nilai nol cukup untuk produksi.
type Options struct {
	// HTTPClient klien untuk memanggil Midtrans (bawaan: batas 10 detik, tidak mengikuti redirect).
	HTTPClient *http.Client
	// SnapURL mengganti alamat Snap (untuk tes). Kosong = sandbox/production sesuai pengaturan.
	SnapURL string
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

// New membuat plugin Midtrans.
func New(o Options) plugins.Plugin { return &plug{o: o, lim: paykit.NewLimiter(o.Limits)} }

func (p *plug) Manifest() plugins.Manifest {
	return plugins.Manifest{Name: Name, Version: Version, Meta: plugins.Meta{
		Title:       "Midtrans",
		Description: "Pembayaran lewat Midtrans Snap: buat transaksi, terima notifikasi pembayaran, simpan hasilnya sebagai record.",
		Author:      "KancilBase",
		Official:    true,
	}, Settings: settingSpecs()}
}

// settingSpecs skema pengaturan: server_key rahasia (hanya env), sisanya boleh dari database.
func settingSpecs() []plugins.SettingSpec {
	return append([]plugins.SettingSpec{
		{Key: "server_key", Label: "Server key", Type: plugins.TypeString, Required: true, Secret: true,
			Hint: "Dari dashboard Midtrans. Isi lewat variabel lingkungan, bukan admin UI."},
		{Key: "client_key", Label: "Client key", Type: plugins.TypeString,
			Hint: "Dikirim ke klien untuk Snap.js; mode sandbox memakai awalan SB-.",
			Validate: func(v string) error {
				if !clientKeyFormat.MatchString(v) {
					return errors.New("format client key Midtrans tidak dikenal (Mid-client-… atau SB-Mid-client-…)")
				}
				return nil
			}},
		{Key: "production", Label: "Mode production", Type: plugins.TypeBool, Default: "false",
			Hint: "false = sandbox (server key SB-…), true = production."},
	}, paykit.SettingSpecs()...)
}

func (p *plug) Register(r *plugins.Registry) error {
	return r.RegisterRoutes(Name,
		plugins.Route{Method: http.MethodPost, Path: "checkout", Auth: plugins.AuthUser, Run: p.checkout},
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
		// Header Authorization membawa server key: jangan pernah diikutkan ke alamat lain.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// ---- pengaturan ----

type settings struct {
	serverKey, clientKey string
	production           bool
}

func notConfigured() error {
	return &plugins.Error{Status: http.StatusServiceUnavailable, Message: "Plugin Midtrans belum dikonfigurasi.", Data: map[string]any{"code": "plugin_not_configured"}, Expose: true}
}

// loadSettings: server_key wajib dan berformat Midtrans; kuncinya harus cocok dengan mode
// (SB-… = sandbox, tanpa SB- = production). Pesan galat sengaja tidak menyebut nilai apa pun.
func (p *plug) loadSettings(ctx context.Context, db records.DB) (settings, error) {
	var s settings
	get := func(key string) (string, error) {
		v, _, err := plugins.Setting(ctx, db, Name, key)
		return v, err
	}
	var err error
	if s.serverKey, err = get("server_key"); err != nil {
		return s, err
	}
	if s.clientKey, err = get("client_key"); err != nil {
		return s, err
	}
	prod, err := get("production")
	if err != nil {
		return s, err
	}
	s.production, _ = strconv.ParseBool(prod)
	if !serverKeyFormat.MatchString(s.serverKey) {
		return s, notConfigured()
	}
	if s.clientKey != "" && !clientKeyFormat.MatchString(s.clientKey) {
		return s, notConfigured()
	}
	if sandboxKey := strings.HasPrefix(s.serverKey, "SB-"); sandboxKey == s.production {
		return s, notConfigured() // kunci sandbox dengan mode production, atau sebaliknya
	}
	return s, nil
}

// ---- checkout ----

type snapResponse struct {
	Token         string   `json:"token"`
	RedirectURL   string   `json:"redirect_url"`
	ErrorMessages []string `json:"error_messages"`
}

func (p *plug) checkout(ctx context.Context, req *plugins.Request) (*plugins.Response, error) {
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
	// Baris dibuat dan Midtrans dipanggil dalam satu transaksi: bila Midtrans gagal, baris ikut
	// dibatalkan sehingga tidak ada transaksi pending yatim.
	err = plugins.Scope(ctx, req.DB, func(db records.DB) error {
		id, err := paykit.InsertTransaction(ctx, db, Name, in.OrderID, amount, "snap")
		if err != nil {
			return err
		}
		snap, err := p.createSnap(ctx, st, id, in, amount)
		if err != nil {
			return err
		}
		out = map[string]any{
			"id": id, "order_id": in.OrderID, "amount": amount, "status": "pending",
			"token": snap.Token, "redirect_url": snap.RedirectURL, "client_key": st.clientKey,
		}
		return nil
	})
	if err != nil {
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
			return 0, fmt.Errorf("midtrans: Resolve mengembalikan nominal tidak valid: %d", amount)
		}
		return amount, nil
	}
	o, err := paykit.LoadOrders(ctx, req.DB, Name)
	if err != nil {
		return 0, err
	}
	return o.Amount(ctx, req, in, maxAmount, p.logger())
}

func (p *plug) createSnap(ctx context.Context, st settings, id string, in *paykit.Checkout, amount int64) (*snapResponse, error) {
	payload := map[string]any{
		"transaction_details": map[string]any{"order_id": id, "gross_amount": amount},
		"custom_field1":       in.OrderID,
	}
	if c := in.Customer; c != nil {
		payload["customer_details"] = map[string]any{"first_name": c.Name, "email": c.Email, "phone": c.Phone}
	}
	body, _ := json.Marshal(payload)
	url := p.o.SnapURL
	if url == "" {
		url = snapSandbox
		if st.production {
			url = snapProduction
		}
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hr.SetBasicAuth(st.serverKey, "")
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "application/json")
	resp, err := p.client().Do(hr)
	if err != nil {
		// Galat transport bisa memuat URL, bukan header; tetap disamarkan oleh registri.
		return nil, fmt.Errorf("midtrans: panggilan Snap gagal: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxProviderBody))
	var sr snapResponse
	_ = json.Unmarshal(raw, &sr)
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300 && sr.Token != "":
		return &sr, nil
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnprocessableEntity:
		// Data transaksi ditolak Midtrans (mis. email tidak valid): kesalahan pemanggil.
		msgs := make([]string, 0, len(sr.ErrorMessages))
		for _, m := range sr.ErrorMessages {
			if len(msgs) == 5 {
				break
			}
			if utf8.RuneCountInString(m) > 200 {
				m = string([]rune(m)[:200])
			}
			msgs = append(msgs, hooks.RedactText(m))
		}
		return nil, &plugins.Error{Status: http.StatusUnprocessableEntity, Message: "Midtrans menolak data transaksi.", Data: map[string]any{"code": "provider_rejected", "errors": msgs}}
	default:
		// 401 (server key salah), 5xx, atau balasan tak terduga: masalah konfigurasi/penyedia; detail
		// hanya di log server (tanpa isi balasan).
		return nil, fmt.Errorf("midtrans: Snap membalas status %d", resp.StatusCode)
	}
}

// ---- callback ----

type notification struct {
	OrderID           string `json:"order_id"`
	StatusCode        string `json:"status_code"`
	GrossAmount       string `json:"gross_amount"`
	SignatureKey      string `json:"signature_key"`
	TransactionStatus string `json:"transaction_status"`
	TransactionID     string `json:"transaction_id"`
	PaymentType       string `json:"payment_type"`
	FraudStatus       string `json:"fraud_status"`
}

// signature = SHA512(order_id + status_code + gross_amount + server_key), heksadesimal.
func signature(n notification, serverKey string) string {
	sum := sha512.Sum512([]byte(n.OrderID + n.StatusCode + n.GrossAmount + serverKey))
	return hex.EncodeToString(sum[:])
}

func validSignature(n notification, serverKey string) bool {
	want := signature(n, serverKey)
	got := strings.ToLower(strings.TrimSpace(n.SignatureKey))
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

// grossToRupiah "150000.00" → 150000. Pecahan selain nol ditolak (rupiah tanpa sen).
func grossToRupiah(s string) (int64, bool) {
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" || len(whole) > 12 || strings.Trim(frac, "0") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// mapStatus status Midtrans → status _payment_transactions. ok=false bila tidak dikenal.
// Pembayaran sah hanya settlement (200) atau capture kartu yang lolos fraud (fraud_status=accept).
func mapStatus(n notification) (status, note string, ok bool) {
	switch n.TransactionStatus {
	case "settlement":
		if n.StatusCode != "200" {
			return "pending", "settlement dengan status_code tak terduga diabaikan", true
		}
		return "paid", "", true
	case "capture":
		if n.StatusCode == "200" && n.FraudStatus == "accept" {
			return "paid", "", true
		}
		return "pending", "ditahan untuk pemeriksaan fraud", true
	case "pending":
		return "pending", "", true
	case "deny", "cancel":
		return "failed", "pembayaran " + n.TransactionStatus, true
	case "failure":
		return "failed", "pembayaran gagal", true
	case "expire":
		return "expired", "kedaluwarsa", true
	case "refund", "partial_refund", "chargeback", "partial_chargeback":
		return "refunded", n.TransactionStatus, true
	}
	return "", "", false
}

func (p *plug) callback(ctx context.Context, req *plugins.Request) (*plugins.Response, error) {
	if err := p.lim.Allow(req.RemoteIP); err != nil {
		return nil, err
	}
	var n notification
	if err := json.Unmarshal(req.Body, &n); err != nil || n.OrderID == "" || n.SignatureKey == "" {
		return nil, paykit.BadRequest("Notifikasi tidak valid.", "body")
	}
	st, err := p.loadSettings(ctx, req.DB)
	if err != nil {
		return nil, err
	}
	if !validSignature(n, st.serverKey) {
		p.lim.Invalid(req.RemoteIP)
		p.flagInvalid(ctx, req.DB, n.OrderID)
		return nil, &plugins.Error{Status: http.StatusUnauthorized, Message: "Tanda tangan tidak valid.", Data: map[string]any{"code": "invalid_signature"}}
	}
	if !paykit.IsUUID(n.OrderID) {
		return nil, &plugins.Error{Status: http.StatusNotFound, Message: "Transaksi tidak ditemukan.", Data: map[string]any{"code": "transaction_not_found"}}
	}
	newStatus, note, known := mapStatus(n)
	if !known {
		p.logger().Warn("midtrans: status notifikasi tidak dikenal; diabaikan", "status", hooks.RedactText(n.TransactionStatus))
		return plugins.JSONResponse(http.StatusOK, map[string]any{"ok": true, "ignored": true}), nil
	}
	gross, okAmount := grossToRupiah(n.GrossAmount)
	orders, err := paykit.LoadOrders(ctx, req.DB, Name)
	if err != nil {
		return nil, err
	}

	var result map[string]any
	err = plugins.Scope(ctx, req.DB, func(db records.DB) error {
		locked, found, err := paykit.LockTransaction(ctx, db, Name, n.OrderID)
		if err != nil {
			return err
		}
		if !found {
			return &plugins.Error{Status: http.StatusNotFound, Message: "Transaksi tidak ditemukan.", Data: map[string]any{"code": "transaction_not_found"}}
		}
		// Notifikasi bertanda tangan dengan nominal berbeda dari tagihan: jangan dipercaya.
		cur, amount := locked.Status, locked.Amount
		if !okAmount || gross != amount {
			p.logger().Error("midtrans: nominal notifikasi tidak cocok dengan transaksi", "transaction", n.OrderID)
			return &plugins.Error{Status: http.StatusConflict, Message: "Nominal notifikasi tidak cocok dengan transaksi.", Data: map[string]any{"code": "amount_mismatch"}}
		}
		result = map[string]any{"ok": true, "status": cur}
		// Transaksi pending boleh diperbarui oleh notifikasi apa pun (juga pending lagi, untuk
		// mencatat id penyedia dan metode); paid hanya bisa menjadi refunded; sisanya akhir.
		if paykit.Settled(cur, newStatus) {
			result["ignored"] = newStatus != cur
			return nil // status akhir, duplikat, atau mundur: tidak mengubah apa pun
		}
		method := n.PaymentType
		if method == "" || len(method) > 60 || paykit.HasControl(method) {
			method = "snap"
		}
		ref := n.TransactionID
		if ref == "" || len(ref) > 100 || paykit.HasControl(ref) {
			ref = ""
		}
		msg := note
		if len(msg) > 500 {
			msg = msg[:500]
		}
		_, err = db.Exec(ctx, `UPDATE _payment_transactions SET
				status = $2, callback_check = 'verified', method = $3,
				provider_ref = COALESCE(provider_ref, NULLIF($4, '')),
				message = NULLIF($5, ''),
				paid_at = CASE WHEN $2 IN ('paid', 'refunded') THEN COALESCE(paid_at, now()) ELSE paid_at END,
				updated_at = now()
			WHERE id = $1::uuid`, n.OrderID, newStatus, method, ref, msg)
		if err != nil {
			return err
		}
		result["status"] = newStatus
		// Status pesanan ikut diperbarui di transaksi yang sama: bila gagal, callback ini batal dan
		// Midtrans mengirim ulang (transaksi masih pending), jadi pesanan tidak tertinggal.
		return orders.Sync(ctx, req.Records, p.logger(), locked.OrderID, newStatus)
	})
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			return nil, &plugins.Error{Status: http.StatusConflict, Message: "Id transaksi penyedia sudah dipakai transaksi lain.", Data: map[string]any{"code": "provider_ref_conflict"}}
		}
		return nil, err
	}
	return plugins.JSONResponse(http.StatusOK, result), nil
}

// flagInvalid menandai transaksi pending bahwa ada notifikasi bertanda tangan palsu; kegagalan di
// sini tidak boleh mengubah jawaban 401.
func (p *plug) flagInvalid(ctx context.Context, db records.DB, id string) {
	if err := paykit.FlagInvalid(ctx, db, Name, id); err != nil {
		p.logger().Warn("midtrans: gagal menandai notifikasi tidak valid", "err", err)
	}
	p.logger().Warn("midtrans: notifikasi dengan tanda tangan tidak valid ditolak")
}
