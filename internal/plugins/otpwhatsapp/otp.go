// Package otpwhatsapp adalah plugin resmi OTP lewat WhatsApp dengan adapter provider yang bisa diganti.
//
//	POST /api/plugins/otp-whatsapp/send    (publik)  kirim kode OTP ke nomor; dibatasi per nomor dan global
//	POST /api/plugins/otp-whatsapp/verify  (publik)  verifikasi kode; dibatasi percobaan per kode
//
// Kode OTP TIDAK disimpan di mana pun (tabel _otp_logs memang tidak punya kolomnya): kode adalah
// 6 digit hasil HMAC dengan kunci server atas (id permintaan, hash nomor, tujuan), jadi hanya bisa
// dihitung ulang oleh server. Satu baris _otp_logs = satu permintaan = satu kode.
package otpwhatsapp

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/hooks"
	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/plugins/paykit"
	"github.com/Ramdhannp/kancilbase/internal/records"
)

// Name nama plugin; juga segmen URL dan nilai _otp_logs.plugin.
const Name = "otp-whatsapp"

// Version versi plugin ini.
const Version = "0.5.0"

// Nilai bawaan. Semuanya bisa diganti lewat Options.
const (
	DefaultPhoneLimit  = 3                // permintaan per nomor dalam PhoneWindow
	DefaultPhoneWindow = 10 * time.Minute //
	DefaultCooldown    = 30 * time.Second // jarak minimal antar permintaan untuk satu nomor
	DefaultGlobalLimit = 120              // permintaan semua nomor per menit (melindungi biaya provider)
	DefaultMaxAttempts = 5                // percobaan verifikasi per kode

	defaultTTLMinutes = 5
	maxTemplate       = 300
	defaultTemplate   = "Kode OTP Anda: {{code}}. Berlaku {{minutes}} menit. Jangan bagikan kode ini kepada siapa pun."
)

var purposes = map[string]bool{"login": true, "register": true, "reset": true}

// Options mengatur plugin. Nilai nol cukup untuk produksi.
type Options struct {
	// Providers mengganti/menambah adapter menurut nama (fonnte, wablas, twilio sudah ada).
	Providers map[string]Provider
	// Key kunci HMAC (≥ 32 byte). Kosong = diturunkan dari secret JWT server di _settings.
	Key []byte

	PhoneLimit  int
	PhoneWindow time.Duration
	Cooldown    time.Duration
	GlobalLimit int
	MaxAttempts int

	// AllowHTTP mengizinkan provider_url bukan-https (hanya untuk tes).
	AllowHTTP bool
	Logger    *slog.Logger
}

type plug struct {
	o Options

	mu  sync.Mutex
	key []byte
}

// New membuat plugin OTP WhatsApp.
func New(o Options) plugins.Plugin {
	if o.PhoneLimit <= 0 {
		o.PhoneLimit = DefaultPhoneLimit
	}
	if o.PhoneWindow <= 0 {
		o.PhoneWindow = DefaultPhoneWindow
	}
	if o.Cooldown < 0 {
		o.Cooldown = 0
	} else if o.Cooldown == 0 {
		o.Cooldown = DefaultCooldown
	}
	if o.GlobalLimit <= 0 {
		o.GlobalLimit = DefaultGlobalLimit
	}
	if o.MaxAttempts <= 0 {
		o.MaxAttempts = DefaultMaxAttempts
	}
	return &plug{o: o}
}

func (p *plug) Manifest() plugins.Manifest {
	return plugins.Manifest{Name: Name, Version: Version, Meta: plugins.Meta{
		Title:       "OTP WhatsApp",
		Description: "Kirim dan verifikasi kode OTP lewat WhatsApp dengan adapter provider yang bisa diganti.",
		Author:      "KancilBase",
		Official:    true,
	}, Settings: p.settingSpecs()}
}

// settingSpecs skema pengaturan: api_key rahasia (hanya env), sisanya boleh dari database.
func (p *plug) settingSpecs() []plugins.SettingSpec {
	return []plugins.SettingSpec{
		{Key: "provider", Label: "Provider", Type: plugins.TypeString, Required: true,
			Hint: "fonnte, wablas, atau twilio (atau adapter yang didaftarkan aplikasi).",
			Validate: func(v string) error {
				if _, ok := p.provider(strings.ToLower(v)); !ok {
					return errors.New("provider tidak dikenal")
				}
				return nil
			}},
		{Key: "api_key", Label: "API key", Type: plugins.TypeString, Required: true, Secret: true,
			Hint: "Token API provider (Twilio: AccountSID:AuthToken). Isi lewat variabel lingkungan."},
		{Key: "sender", Label: "Nomor pengirim", Type: plugins.TypeString,
			Hint: "Wajib untuk Twilio, format +62…."},
		{Key: "provider_url", Label: "URL provider", Type: plugins.TypeURL,
			Hint: "Mengganti alamat API bawaan provider (opsional).",
			Validate: func(v string) error {
				if !validBaseURL(v, p.o.AllowHTTP) {
					return errors.New("harus alamat https yang valid")
				}
				return nil
			}},
		{Key: "otp_ttl_minutes", Label: "Masa berlaku kode (menit)", Type: plugins.TypeNumber, Default: strconv.Itoa(defaultTTLMinutes),
			Hint: "1–10 menit.",
			Validate: func(v string) error {
				if n, err := strconv.Atoi(v); err != nil || n < 1 || n > 10 {
					return errors.New("harus bilangan bulat 1–10")
				}
				return nil
			}},
		{Key: "template", Label: "Templat pesan", Type: plugins.TypeString, Default: defaultTemplate,
			Hint: "Wajib memuat {{code}}; boleh {{minutes}}. Maksimal 300 karakter.",
			Validate: func(v string) error {
				if utf8.RuneCountInString(v) > maxTemplate || !strings.Contains(v, "{{code}}") {
					return errors.New("wajib memuat {{code}} dan maksimal 300 karakter")
				}
				return nil
			}},
	}
}

func (p *plug) Register(r *plugins.Registry) error {
	return r.RegisterRoutes(Name,
		plugins.Route{Method: http.MethodPost, Path: "send", Auth: plugins.AuthPublic, Run: p.send},
		plugins.Route{Method: http.MethodPost, Path: "verify", Auth: plugins.AuthPublic, Run: p.verify},
	)
}

func (p *plug) logger() *slog.Logger {
	if p.o.Logger != nil {
		return p.o.Logger
	}
	return slog.Default()
}

func (p *plug) provider(name string) (Provider, bool) {
	if pr, ok := p.o.Providers[name]; ok && pr != nil {
		return pr, true
	}
	switch name {
	case "fonnte":
		return Fonnte{}, true
	case "wablas":
		return Wablas{}, true
	case "twilio":
		return Twilio{}, true
	}
	return nil, false
}

// ---- pengaturan ----

type settings struct {
	provider string
	cfg      ProviderConfig
	ttl      time.Duration
	minutes  int
	template string
}

func notConfigured() error {
	return &plugins.Error{Status: http.StatusServiceUnavailable, Message: "Plugin OTP WhatsApp belum dikonfigurasi.", Data: map[string]any{"code": "plugin_not_configured"}, Expose: true}
}

func validBaseURL(raw string, allowHTTP bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return u.Scheme == "https" || (allowHTTP && u.Scheme == "http")
}

// loadSettings: provider dikenal dan api_key wajib; Twilio juga butuh sender; masa berlaku 1–10
// menit; templat wajib memuat {{code}} (≤ 300 karakter). Galat tidak menyebut nilai apa pun.
func (p *plug) loadSettings(ctx context.Context, db records.DB) (settings, error) {
	var s settings
	get := func(key string) (string, error) {
		v, _, err := plugins.Setting(ctx, db, Name, key)
		return v, err
	}
	var err error
	if s.provider, err = get("provider"); err != nil {
		return s, err
	}
	s.provider = strings.ToLower(s.provider)
	if _, ok := p.provider(s.provider); !ok {
		return s, notConfigured()
	}
	if s.cfg.APIKey, err = get("api_key"); err != nil {
		return s, err
	}
	if len(s.cfg.APIKey) < 8 || strings.ContainsAny(s.cfg.APIKey, " \t\r\n") || paykit.HasControl(s.cfg.APIKey) {
		return s, notConfigured()
	}
	if s.cfg.Sender, err = get("sender"); err != nil {
		return s, err
	}
	if s.provider == "twilio" {
		if sid, tok, ok := strings.Cut(s.cfg.APIKey, ":"); !ok || sid == "" || tok == "" {
			return s, notConfigured()
		}
		if _, err := normalizePhone(s.cfg.Sender); err != nil || !strings.HasPrefix(s.cfg.Sender, "+") {
			return s, notConfigured()
		}
	}
	if s.cfg.BaseURL, err = get("provider_url"); err != nil {
		return s, err
	}
	if s.cfg.BaseURL != "" && !validBaseURL(s.cfg.BaseURL, p.o.AllowHTTP) {
		return s, notConfigured()
	}
	s.minutes = defaultTTLMinutes
	ttl, err := get("otp_ttl_minutes")
	if err != nil {
		return s, err
	}
	if ttl != "" {
		n, perr := strconv.Atoi(ttl)
		if perr != nil || n < 1 || n > 10 {
			return s, notConfigured()
		}
		s.minutes = n
	}
	s.ttl = time.Duration(s.minutes) * time.Minute
	if s.template, err = get("template"); err != nil {
		return s, err
	}
	if s.template == "" {
		s.template = defaultTemplate
	}
	if utf8.RuneCountInString(s.template) > maxTemplate || !strings.Contains(s.template, "{{code}}") || strings.ContainsFunc(s.template, func(r rune) bool { return r < 0x20 && r != '\n' || r == 0x7f }) {
		return s, notConfigured()
	}
	return s, nil
}

func (s settings) render(code string) string {
	return strings.NewReplacer("{{code}}", code, "{{minutes}}", strconv.Itoa(s.minutes)).Replace(s.template)
}

// ---- kunci dan kode ----

// hmacKey kunci HMAC plugin: Options.Key, atau diturunkan dari secret JWT server (dibaca sekali).
func (p *plug) hmacKey(ctx context.Context, db records.DB) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.key != nil {
		return p.key, nil
	}
	if len(p.o.Key) > 0 {
		if len(p.o.Key) < 32 {
			return nil, errors.New("otp-whatsapp: Options.Key minimal 32 byte")
		}
		p.key = append([]byte(nil), p.o.Key...)
		return p.key, nil
	}
	adb, ok := db.(auth.DB)
	if !ok {
		return nil, errors.New("otp-whatsapp: database tidak mendukung pembacaan secret server")
	}
	secret, err := auth.LoadOrCreateSecret(ctx, adb)
	if err != nil {
		return nil, err
	}
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("kancilbase/otp-whatsapp/v1"))
	p.key = m.Sum(nil)
	return p.key, nil
}

func mac(key []byte, parts ...string) []byte {
	m := hmac.New(sha256.New, key)
	for _, s := range parts {
		m.Write([]byte(s))
		m.Write([]byte{0})
	}
	return m.Sum(nil)
}

func phoneHash(key []byte, e164 string) string { return hex.EncodeToString(mac(key, "phone", e164)) }

// otpCode kode 6 digit untuk satu permintaan; tidak pernah disimpan.
func otpCode(key []byte, id, hash, purpose string) string {
	h := mac(key, "code", id, hash, purpose)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(h[:4])%1_000_000)
}

// ---- send ----

type sendRequest struct {
	Phone   string `json:"phone"`
	Purpose string `json:"purpose"`
}

func (p *plug) send(ctx context.Context, req *plugins.Request) (*plugins.Response, error) {
	var in sendRequest
	if err := paykit.DecodeStrict(req.Body, &in); err != nil {
		return nil, paykit.BadRequest("Body harus JSON yang valid: {phone, purpose}.", "body")
	}
	phone, err := normalizePhone(in.Phone)
	if err != nil {
		return nil, paykit.BadRequest("Nomor telepon tidak valid (contoh: 081234567890 atau +6281234567890).", "phone")
	}
	if !purposes[in.Purpose] {
		return nil, paykit.BadRequest("purpose harus login, register, atau reset.", "purpose")
	}
	st, err := p.loadSettings(ctx, req.DB)
	if err != nil {
		return nil, err
	}
	key, err := p.hmacKey(ctx, req.DB)
	if err != nil {
		return nil, err
	}
	hash := phoneHash(key, phone)
	masked := maskPhone(phone)
	reqID := hooks.MetaFrom(ctx).RequestID
	prov, _ := p.provider(st.provider)

	var (
		out      map[string]any
		limited  *limitInfo
		sendFail bool
	)
	// Satu transaksi per nomor (kunci advisory): pemeriksaan batas, pencatatan, dan pengiriman tidak
	// bisa saling menyalip untuk nomor yang sama. Hasil gagal dikembalikan lewat variabel, bukan
	// error, supaya baris log tetap tersimpan.
	err = plugins.Scope(ctx, req.DB, func(db records.DB) error {
		if err := plugins.Lock(ctx, db, Name+":send:"+hash); err != nil {
			return err
		}
		li, err := p.checkLimits(ctx, db, hash)
		if err != nil {
			return err
		}
		if li != nil {
			limited = li
			return p.logLimited(ctx, db, st.provider, masked, hash, in.Purpose, reqID, li.reason)
		}
		// Kode lama untuk nomor+tujuan yang sama tidak berlaku lagi setelah yang baru terkirim.
		if _, err := db.Exec(ctx, `UPDATE _otp_logs SET status = 'expired', finished_at = now(), message = 'Digantikan kode baru'
			WHERE phone_hash = $1 AND purpose = $2 AND plugin = $3 AND status = 'sent'`, hash, in.Purpose, Name); err != nil {
			return err
		}
		id, expires, err := p.insertSent(ctx, db, st, masked, hash, in.Purpose, reqID)
		if err != nil {
			return err
		}
		code := otpCode(key, id, hash, in.Purpose)
		if err := prov.Send(ctx, st.cfg, phone, st.render(code)); err != nil {
			sendFail = true
			p.logger().Error("otp-whatsapp: pengiriman gagal", "provider", st.provider, "err", hooks.RedactText(err.Error()))
			_, uerr := db.Exec(ctx, `UPDATE _otp_logs SET status = 'send_failed', finished_at = now(),
				message = 'Provider gagal mengirim pesan' WHERE id = $1::uuid`, id)
			return uerr
		}
		out = map[string]any{"request_id": id, "phone": masked, "purpose": in.Purpose, "expires_at": expires.UTC().Format(time.RFC3339), "expires_in": int(st.ttl.Seconds())}
		return nil
	})
	if err != nil {
		return nil, err
	}
	switch {
	case limited != nil:
		return nil, &plugins.Error{Status: http.StatusTooManyRequests, Message: "Terlalu banyak permintaan OTP. Coba lagi nanti.",
			Data: map[string]any{"code": "rate_limited", "retry_after_seconds": limited.retryAfter}}
	case sendFail:
		return nil, &plugins.Error{Status: http.StatusBadGateway, Message: "Gagal mengirim OTP. Coba lagi nanti.", Data: map[string]any{"code": "send_failed"}, Expose: true}
	}
	return plugins.JSONResponse(http.StatusCreated, out), nil
}

type limitInfo struct {
	reason     string
	retryAfter int
}

// checkLimits memeriksa jeda antar permintaan, batas per nomor, dan batas global (permintaan yang
// dibatasi tidak ikut dihitung). Waktu memakai jam database, jadi konsisten antar instance.
func (p *plug) checkLimits(ctx context.Context, db records.DB, hash string) (*limitInfo, error) {
	rows, err := db.Query(ctx, `SELECT count(*), COALESCE(extract(epoch FROM now() - min(created_at)), 0),
			COALESCE(extract(epoch FROM now() - max(created_at)), 0)
		FROM _otp_logs WHERE plugin = $1 AND phone_hash = $2 AND status <> 'rate_limited'
		AND created_at > now() - make_interval(secs => $3)`, Name, hash, p.o.PhoneWindow.Seconds())
	if err != nil {
		return nil, err
	}
	var n int
	var oldestAge, newestAge float64
	if rows.Next() {
		if err := rows.Scan(&n, &oldestAge, &newestAge); err != nil {
			rows.Close()
			return nil, err
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if n >= p.o.PhoneLimit {
		return &limitInfo{reason: "Batas permintaan per nomor tercapai", retryAfter: ceilSeconds(p.o.PhoneWindow.Seconds() - oldestAge)}, nil
	}
	if n > 0 && newestAge < p.o.Cooldown.Seconds() {
		return &limitInfo{reason: "Permintaan terlalu cepat untuk nomor yang sama", retryAfter: ceilSeconds(p.o.Cooldown.Seconds() - newestAge)}, nil
	}
	rows, err = db.Query(ctx, `SELECT count(*) FROM _otp_logs WHERE plugin = $1 AND status <> 'rate_limited'
		AND created_at > now() - interval '1 minute'`, Name)
	if err != nil {
		return nil, err
	}
	var g int
	if rows.Next() {
		if err := rows.Scan(&g); err != nil {
			rows.Close()
			return nil, err
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if g >= p.o.GlobalLimit {
		return &limitInfo{reason: "Batas permintaan OTP global tercapai", retryAfter: 60}, nil
	}
	return nil, nil
}

func ceilSeconds(f float64) int {
	n := int(f)
	if float64(n) < f {
		n++
	}
	if n < 1 {
		n = 1
	}
	return n
}

// logLimited mencatat permintaan yang dibatasi, paling sering sekali semenit per nomor supaya
// banjir permintaan tidak membanjiri tabel log.
func (p *plug) logLimited(ctx context.Context, db records.DB, provider, masked, hash, purpose, reqID, reason string) error {
	_, err := db.Exec(ctx, `INSERT INTO _otp_logs (plugin, provider, phone_masked, phone_hash, purpose, status, request_id, message, finished_at)
		SELECT $1, $2, $3, $4, $5, 'rate_limited', NULLIF($6, ''), $7, now()
		WHERE NOT EXISTS (SELECT 1 FROM _otp_logs WHERE plugin = $1 AND phone_hash = $4 AND status = 'rate_limited'
			AND created_at > now() - interval '1 minute')`, Name, provider, masked, hash, purpose, reqID, reason)
	return err
}

func (p *plug) insertSent(ctx context.Context, db records.DB, st settings, masked, hash, purpose, reqID string) (string, time.Time, error) {
	rows, err := db.Query(ctx, `INSERT INTO _otp_logs (plugin, provider, phone_masked, phone_hash, purpose, request_id, expires_at)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), now() + make_interval(secs => $7)) RETURNING id::text, expires_at`,
		Name, st.provider, masked, hash, purpose, reqID, st.ttl.Seconds())
	if err != nil {
		return "", time.Time{}, err
	}
	defer rows.Close()
	var id string
	var expires time.Time
	if rows.Next() {
		if err := rows.Scan(&id, &expires); err != nil {
			return "", time.Time{}, err
		}
	}
	return id, expires, rows.Err()
}

// ---- verify ----

type verifyRequest struct {
	RequestID string `json:"request_id"`
	Phone     string `json:"phone"`
	Code      string `json:"code"`
}

func invalidCode(extra map[string]any) error {
	data := map[string]any{"code": "invalid_code"}
	for k, v := range extra {
		data[k] = v
	}
	return &plugins.Error{Status: http.StatusBadRequest, Message: "Kode OTP salah atau sudah tidak berlaku.", Data: data}
}

func (p *plug) verify(ctx context.Context, req *plugins.Request) (*plugins.Response, error) {
	var in verifyRequest
	if err := paykit.DecodeStrict(req.Body, &in); err != nil {
		return nil, paykit.BadRequest("Body harus JSON yang valid: {request_id, phone, code}.", "body")
	}
	if !paykit.IsUUID(in.RequestID) {
		return nil, paykit.BadRequest("request_id tidak valid.", "request_id")
	}
	phone, err := normalizePhone(in.Phone)
	if err != nil {
		return nil, paykit.BadRequest("Nomor telepon tidak valid.", "phone")
	}
	if len(in.Code) != 6 || strings.Trim(in.Code, "0123456789") != "" {
		return nil, paykit.BadRequest("Kode harus 6 digit angka.", "code")
	}
	key, err := p.hmacKey(ctx, req.DB)
	if err != nil {
		return nil, err
	}
	hash := phoneHash(key, phone)

	var (
		result  map[string]any
		failure error
	)
	// Percobaan yang salah tetap harus tersimpan (penghitung), jadi hasil gagal dikembalikan lewat
	// variabel dan transaksi di-COMMIT.
	err = plugins.Scope(ctx, req.DB, func(db records.DB) error {
		rows, err := db.Query(ctx, `SELECT status, phone_hash, purpose, attempts, expires_at <= now(), phone_masked
			FROM _otp_logs WHERE id = $1::uuid AND plugin = $2 FOR UPDATE`, in.RequestID, Name)
		if err != nil {
			return err
		}
		var (
			status, rowHash, purpose, masked string
			attempts                         int
			expired, found                   bool
		)
		if rows.Next() {
			found = true
			var exp *bool
			if err := rows.Scan(&status, &rowHash, &purpose, &attempts, &exp, &masked); err != nil {
				rows.Close()
				return err
			}
			expired = exp != nil && *exp
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		// Id tidak ada, nomor berbeda, atau kode sudah selesai dipakai: jawaban sama (tidak
		// membocorkan apa pun) dan penghitung percobaan tidak disentuh, supaya orang yang hanya
		// tahu id tidak bisa menghabiskan percobaan pemilik kode.
		if !found || status != "sent" || subtle.ConstantTimeCompare([]byte(rowHash), []byte(hash)) != 1 {
			failure = invalidCode(nil)
			return nil
		}
		if expired {
			if _, err := db.Exec(ctx, `UPDATE _otp_logs SET status = 'expired', finished_at = now(), message = 'Kode kedaluwarsa'
				WHERE id = $1::uuid`, in.RequestID); err != nil {
				return err
			}
			failure = &plugins.Error{Status: http.StatusBadRequest, Message: "Kode OTP sudah kedaluwarsa. Minta kode baru.", Data: map[string]any{"code": "code_expired"}}
			return nil
		}
		attempts++
		want := otpCode(key, in.RequestID, rowHash, purpose)
		if subtle.ConstantTimeCompare([]byte(want), []byte(in.Code)) == 1 {
			if _, err := db.Exec(ctx, `UPDATE _otp_logs SET status = 'verified', attempts = $2, finished_at = now() WHERE id = $1::uuid`, in.RequestID, attempts); err != nil {
				return err
			}
			result = map[string]any{"verified": true, "request_id": in.RequestID, "phone": masked, "purpose": purpose}
			return nil
		}
		if attempts >= p.o.MaxAttempts {
			if _, err := db.Exec(ctx, `UPDATE _otp_logs SET status = 'failed', attempts = $2, finished_at = now(), message = $3 WHERE id = $1::uuid`,
				in.RequestID, attempts, fmt.Sprintf("Kode salah %d kali", attempts)); err != nil {
				return err
			}
			failure = &plugins.Error{Status: http.StatusTooManyRequests, Message: "Terlalu banyak percobaan. Minta kode baru.", Data: map[string]any{"code": "too_many_attempts"}}
			return nil
		}
		if _, err := db.Exec(ctx, `UPDATE _otp_logs SET attempts = $2 WHERE id = $1::uuid`, in.RequestID, attempts); err != nil {
			return err
		}
		failure = invalidCode(map[string]any{"attempts_left": p.o.MaxAttempts - attempts})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if failure != nil {
		return nil, failure
	}
	return plugins.JSONResponse(http.StatusOK, result), nil
}
