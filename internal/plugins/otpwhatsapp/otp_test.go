package otpwhatsapp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/plugins/otpwhatsapp"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

const apiKey = "kunci-api-RAHASIA-123"

var key32 = []byte("0123456789abcdef0123456789abcdef")

type sent struct {
	to, text string
	cfg      otpwhatsapp.ProviderConfig
}

type sink struct {
	mu   sync.Mutex
	msgs []sent
	err  error
}

func (s *sink) Send(_ context.Context, cfg otpwhatsapp.ProviderConfig, to, message string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.msgs = append(s.msgs, sent{to: to, text: message, cfg: cfg})
	return nil
}

func (s *sink) count() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.msgs) }

func (s *sink) last() sent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.msgs[len(s.msgs)-1]
}

var codeRe = regexp.MustCompile(`\b\d{6}\b`)

func (s *sink) lastCode(t *testing.T) string {
	t.Helper()
	c := codeRe.FindString(s.last().text)
	if c == "" {
		t.Fatalf("tidak ada kode di pesan: %q", s.last().text)
	}
	return c
}

type env struct {
	t    *testing.T
	pool *pgxpool.Pool
	reg  *plugins.Registry
	out  *sink
}

func newEnv(t *testing.T, o otpwhatsapp.Options) *env {
	t.Helper()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(context.Background(), pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	out := &sink{}
	if o.Providers == nil {
		o.Providers = map[string]otpwhatsapp.Provider{}
	}
	o.Providers["fonnte"] = out
	if o.Key == nil {
		o.Key = key32
	}
	o.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	reg := plugins.NewRegistry()
	reg.Logger = o.Logger
	if err := reg.Load(otpwhatsapp.New(o)); err != nil {
		t.Fatal(err)
	}
	reg.SetEnabled("otp-whatsapp", true)
	t.Setenv(plugins.EnvName("otp-whatsapp", "provider"), "fonnte")
	t.Setenv(plugins.EnvName("otp-whatsapp", "api_key"), apiKey)
	return &env{t: t, pool: pool, reg: reg, out: out}
}

func (e *env) call(path string, body any) (int, map[string]any) {
	e.t.Helper()
	var raw []byte
	switch b := body.(type) {
	case string:
		raw = []byte(b)
	default:
		raw, _ = json.Marshal(b)
	}
	rt, params, found, allowed, _ := e.reg.Match("POST", "otp-whatsapp", path)
	if !found || !allowed {
		e.t.Fatalf("route %s tidak ada", path)
	}
	resp, err := e.reg.Serve(context.Background(), "otp-whatsapp", rt, &plugins.Request{Method: "POST", Path: path, Params: params, Body: raw, DB: e.pool})
	if err != nil {
		var pe *plugins.Error
		if errors.As(err, &pe) {
			var data any
			b, _ := json.Marshal(pe.Data)
			_ = json.Unmarshal(b, &data)
			return pe.Status, map[string]any{"message": pe.Message, "data": data}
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

func (e *env) send(phone, purpose string) (int, map[string]any) {
	return e.call("send", map[string]any{"phone": phone, "purpose": purpose})
}

func (e *env) mustSend(phone string) string {
	e.t.Helper()
	st, out := e.send(phone, "login")
	if st != 201 {
		e.t.Fatalf("send %d %v", st, out)
	}
	return out["request_id"].(string)
}

func (e *env) verify(id, phone, code string) (int, map[string]any) {
	return e.call("verify", map[string]any{"request_id": id, "phone": phone, "code": code})
}

type logRow struct {
	status, provider, masked, hash, purpose string
	attempts                                int
	message                                 *string
	expires, finished                       *string
}

func (e *env) row(id string) logRow {
	e.t.Helper()
	var r logRow
	err := e.pool.QueryRow(context.Background(), `SELECT status, provider, phone_masked, phone_hash, purpose, attempts, message, expires_at::text, finished_at::text
		FROM _otp_logs WHERE id = $1::uuid`, id).Scan(&r.status, &r.provider, &r.masked, &r.hash, &r.purpose, &r.attempts, &r.message, &r.expires, &r.finished)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *env) count(where string, args ...any) int {
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _otp_logs WHERE `+where, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// wrong kode 6 digit yang pasti berbeda dari kode asli.
func wrong(code string) string {
	if code == "000000" {
		return "111111"
	}
	return "000000"
}

func TestSendThenVerifyFlow(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{})
	st, out := e.send("0812-3456-7890", "login")
	if st != 201 || out["phone"] != "+62812****7890" || out["purpose"] != "login" || out["expires_in"] != float64(300) {
		t.Fatalf("%d %v", st, out)
	}
	id := out["request_id"].(string)
	code := e.out.lastCode(t)
	if len(code) != 6 || strings.Contains(fmt.Sprint(out), code) {
		t.Fatalf("kode tidak boleh ada di respons: %v", out)
	}
	m := e.out.last()
	if m.to != "+6281234567890" || m.cfg.APIKey != apiKey || !strings.Contains(m.text, "Berlaku 5 menit") {
		t.Fatalf("pesan: %+v", m)
	}
	r := e.row(id)
	if r.status != "sent" || r.provider != "fonnte" || r.masked != "+62812****7890" || len(r.hash) != 64 || r.purpose != "login" || r.attempts != 0 || r.expires == nil || r.finished != nil {
		t.Fatalf("baris: %+v", r)
	}
	// Tabel tidak menyimpan kode, nomor lengkap, atau kunci apa pun.
	var dump string
	_ = e.pool.QueryRow(context.Background(), `SELECT string_agg(row_to_json(l)::text, ' ') FROM _otp_logs l`).Scan(&dump)
	for _, secret := range []string{code, "081234567890", "6281234567890", "+6281234567890", apiKey} {
		if strings.Contains(dump, secret) {
			t.Fatalf("log memuat %q: %s", secret, dump)
		}
	}
	// Nomor ditulis dalam format lain tetap cocok.
	st, out = e.verify(id, "+62 812 3456 7890", code)
	if st != 200 || out["verified"] != true || out["request_id"] != id || out["phone"] != "+62812****7890" || out["purpose"] != "login" {
		t.Fatalf("verify %d %v", st, out)
	}
	if r := e.row(id); r.status != "verified" || r.attempts != 1 || r.finished == nil {
		t.Fatalf("baris: %+v", r)
	}
	// Kode hanya sekali pakai.
	if st, out := e.verify(id, "081234567890", code); st != 400 || out["data"].(map[string]any)["code"] != "invalid_code" {
		t.Fatalf("pakai ulang: %d %v", st, out)
	}
}

func TestVerifyWrongCodesCountAttemptsThenLock(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{})
	id := e.mustSend("081234567890")
	code := e.out.lastCode(t)
	for i := 1; i <= 4; i++ {
		st, out := e.verify(id, "081234567890", wrong(code))
		d := out["data"].(map[string]any)
		if st != 400 || d["code"] != "invalid_code" || d["attempts_left"] != float64(5-i) {
			t.Fatalf("percobaan %d: %d %v", i, st, out)
		}
		if r := e.row(id); r.attempts != i || r.status != "sent" {
			t.Fatalf("percobaan %d: %+v", i, r)
		}
	}
	st, out := e.verify(id, "081234567890", wrong(code))
	if st != 429 || out["data"].(map[string]any)["code"] != "too_many_attempts" {
		t.Fatalf("kelima: %d %v", st, out)
	}
	r := e.row(id)
	if r.status != "failed" || r.attempts != 5 || r.message == nil || *r.message != "Kode salah 5 kali" || r.finished == nil {
		t.Fatalf("baris: %+v", r)
	}
	// Kode yang benar setelah terkunci tetap ditolak.
	if st, _ := e.verify(id, "081234567890", code); st != 400 {
		t.Fatalf("kode benar setelah terkunci = %d", st)
	}
	if e.row(id).status != "failed" {
		t.Fatal("status berubah")
	}
}

func TestVerifyCorrectOnLastAttempt(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{})
	id := e.mustSend("081234567890")
	code := e.out.lastCode(t)
	for i := 0; i < 4; i++ {
		e.verify(id, "081234567890", wrong(code))
	}
	if st, _ := e.verify(id, "081234567890", code); st != 200 {
		t.Fatalf("percobaan kelima benar = %d", st)
	}
	if r := e.row(id); r.status != "verified" || r.attempts != 5 {
		t.Fatalf("%+v", r)
	}
}

func TestVerifyDoesNotLeakOrBurnAttemptsForWrongPhoneOrUnknownId(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{})
	id := e.mustSend("081234567890")
	code := e.out.lastCode(t)
	unknown := "33333333-3333-4333-8333-333333333333"
	for name, c := range map[string][3]string{
		"nomor lain":            {id, "081299998888", code},
		"id tak dikenal":        {unknown, "081234567890", code},
		"kode salah+nomor lain": {id, "081299998888", wrong(code)},
	} {
		st, out := e.verify(c[0], c[1], c[2])
		d := out["data"].(map[string]any)
		if st != 400 || d["code"] != "invalid_code" || d["attempts_left"] != nil {
			t.Fatalf("%s: %d %v", name, st, out)
		}
	}
	if r := e.row(id); r.attempts != 0 || r.status != "sent" {
		t.Fatalf("penghitung tersentuh: %+v", r)
	}
	if st, _ := e.verify(id, "081234567890", code); st != 200 {
		t.Fatal("pemilik tetap bisa verifikasi")
	}
}

func TestVerifyExpiredCode(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{})
	id := e.mustSend("081234567890")
	code := e.out.lastCode(t)
	if _, err := e.pool.Exec(context.Background(), `UPDATE _otp_logs SET expires_at = now() - interval '1 second' WHERE id = $1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	st, out := e.verify(id, "081234567890", code)
	if st != 400 || out["data"].(map[string]any)["code"] != "code_expired" {
		t.Fatalf("%d %v", st, out)
	}
	if r := e.row(id); r.status != "expired" || r.message == nil || *r.message != "Kode kedaluwarsa" || r.finished == nil {
		t.Fatalf("%+v", r)
	}
}

func TestVerifyValidation(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{})
	id := e.mustSend("081234567890")
	for name, body := range map[string]any{
		"bukan json": "{", "kosong": map[string]any{},
		"id bukan uuid": map[string]any{"request_id": "x", "phone": "081234567890", "code": "123456"},
		"nomor salah":   map[string]any{"request_id": id, "phone": "abc", "code": "123456"},
		"kode pendek":   map[string]any{"request_id": id, "phone": "081234567890", "code": "12345"},
		"kode panjang":  map[string]any{"request_id": id, "phone": "081234567890", "code": "1234567"},
		"kode huruf":    map[string]any{"request_id": id, "phone": "081234567890", "code": "12345a"},
		"kode angka":    `{"request_id":"` + id + `","phone":"081234567890","code":123456}`,
		"field asing":   map[string]any{"request_id": id, "phone": "081234567890", "code": "123456", "purpose": "reset"},
	} {
		if st, out := e.call("verify", body); st != 400 {
			t.Errorf("%s = %d %v", name, st, out)
		}
	}
	if e.row(id).attempts != 0 {
		t.Fatal("validasi tidak boleh menyentuh penghitung")
	}
}

func TestSendValidation(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{})
	for name, body := range map[string]any{
		"bukan json": "{", "kosong": map[string]any{},
		"nomor kosong":  map[string]any{"phone": "", "purpose": "login"},
		"nomor salah":   map[string]any{"phone": "12345", "purpose": "login"},
		"nomor huruf":   map[string]any{"phone": "0812abcd7890", "purpose": "login"},
		"tanpa purpose": map[string]any{"phone": "081234567890"},
		"purpose asing": map[string]any{"phone": "081234567890", "purpose": "daftar"},
		"field asing":   map[string]any{"phone": "081234567890", "purpose": "login", "message": "halo"},
		"purpose angka": `{"phone":"081234567890","purpose":1}`,
	} {
		if st, out := e.call("send", body); st != 400 {
			t.Errorf("%s = %d %v", name, st, out)
		}
	}
	if e.out.count() != 0 || e.count("true") != 0 {
		t.Fatal("validasi gagal tidak boleh mengirim atau mencatat")
	}
	// Ketiga tujuan sah.
	for i, p := range []string{"login", "register", "reset"} {
		if st, out := e.send(fmt.Sprintf("08123456789%d", i), p); st != 201 {
			t.Fatalf("%s: %d %v", p, st, out)
		}
	}
}

func TestSendReplacesOlderCodeOfSamePurposeOnly(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{Cooldown: -1, PhoneLimit: 100})
	id1 := e.mustSend("081234567890")
	code1 := e.out.lastCode(t)
	st, out := e.send("081234567890", "reset")
	if st != 201 {
		t.Fatal(out)
	}
	idReset := out["request_id"].(string)
	// Tujuan berbeda tidak saling membatalkan.
	if e.row(id1).status != "sent" || e.row(idReset).status != "sent" {
		t.Fatalf("login=%s reset=%s", e.row(id1).status, e.row(idReset).status)
	}
	id2 := e.mustSend("081234567890") // login lagi
	if r := e.row(id1); r.status != "expired" || r.message == nil || *r.message != "Digantikan kode baru" || r.finished == nil {
		t.Fatalf("kode lama harus gugur: %+v", r)
	}
	if st, _ := e.verify(id1, "081234567890", code1); st != 400 {
		t.Fatal("kode lama masih berlaku")
	}
	if st, _ := e.verify(id2, "081234567890", e.out.lastCode(t)); st != 200 {
		t.Fatal("kode baru harus berlaku")
	}
	// Kode untuk nomor lain tidak ikut gugur.
	other := e.mustSend("081300000001")
	e.mustSend("081234567890")
	if e.row(other).status != "sent" {
		t.Fatal("nomor lain ikut gugur")
	}
}

func TestSendRateLimits(t *testing.T) {
	t.Run("jeda antar permintaan", func(t *testing.T) {
		e := newEnv(t, otpwhatsapp.Options{})
		e.mustSend("081234567890")
		st, out := e.send("081234567890", "login")
		d, _ := out["data"].(map[string]any)
		if st != 429 || d["code"] != "rate_limited" {
			t.Fatalf("%d %v", st, out)
		}
		if ra, _ := d["retry_after_seconds"].(float64); ra < 1 || ra > 30 {
			t.Fatalf("retry_after = %v", d["retry_after_seconds"])
		}
		if e.out.count() != 1 {
			t.Fatal("tidak boleh mengirim saat dibatasi")
		}
		// Nomor lain tidak terpengaruh.
		e.mustSend("081234567891")
		// Setelah jeda lewat, boleh lagi.
		_, _ = e.pool.Exec(context.Background(), `UPDATE _otp_logs SET created_at = created_at - interval '31 seconds'`)
		e.mustSend("081234567890")
	})
	t.Run("batas per nomor", func(t *testing.T) {
		e := newEnv(t, otpwhatsapp.Options{Cooldown: -1})
		for i := 0; i < 3; i++ {
			e.mustSend("081234567890")
		}
		st, out := e.send("081234567890", "login")
		d, _ := out["data"].(map[string]any)
		if st != 429 || d["retry_after_seconds"].(float64) < 590 || d["retry_after_seconds"].(float64) > 600 {
			t.Fatalf("%d %v", st, out)
		}
		if e.out.count() != 3 {
			t.Fatalf("terkirim %d", e.out.count())
		}
		// Jendela bergeser: permintaan tertua keluar dari 10 menit.
		_, _ = e.pool.Exec(context.Background(), `UPDATE _otp_logs SET created_at = created_at - interval '11 minutes' WHERE id = (SELECT id FROM _otp_logs ORDER BY created_at LIMIT 1)`)
		e.mustSend("081234567890")
	})
	t.Run("batas global", func(t *testing.T) {
		e := newEnv(t, otpwhatsapp.Options{GlobalLimit: 3})
		for i := 0; i < 3; i++ {
			e.mustSend(fmt.Sprintf("08123456780%d", i))
		}
		st, out := e.send("081299990000", "login")
		d, _ := out["data"].(map[string]any)
		if st != 429 || d["code"] != "rate_limited" || d["retry_after_seconds"] != float64(60) {
			t.Fatalf("%d %v", st, out)
		}
		_, _ = e.pool.Exec(context.Background(), `UPDATE _otp_logs SET created_at = created_at - interval '2 minutes'`)
		e.mustSend("081299990000")
	})
	t.Run("send_failed dan sent sama-sama dihitung", func(t *testing.T) {
		e := newEnv(t, otpwhatsapp.Options{Cooldown: -1, PhoneLimit: 2})
		e.out.err = errors.New("provider mati")
		e.send("081234567890", "login")
		e.out.err = nil
		e.mustSend("081234567890")
		if st, _ := e.send("081234567890", "login"); st != 429 {
			t.Fatalf("send_failed harus ikut dihitung: %d", st)
		}
	})
}

func TestRateLimitedRowsAreLoggedAtMostOncePerMinute(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{})
	e.mustSend("081234567890")
	for i := 0; i < 5; i++ {
		e.send("081234567890", "login")
	}
	if n := e.count(`status = 'rate_limited'`); n != 1 {
		t.Fatalf("baris rate_limited = %d, harus 1", n)
	}
	var msg string
	_ = e.pool.QueryRow(context.Background(), `SELECT message FROM _otp_logs WHERE status='rate_limited'`).Scan(&msg)
	if msg == "" || strings.Contains(msg, "0812") {
		t.Fatalf("pesan: %q", msg)
	}
	// Satu menit kemudian dicatat lagi.
	_, _ = e.pool.Exec(context.Background(), `UPDATE _otp_logs SET created_at = created_at - interval '61 seconds' WHERE status = 'rate_limited'`)
	e.send("081234567890", "login")
	if n := e.count(`status = 'rate_limited'`); n != 2 {
		t.Fatalf("baris rate_limited = %d, harus 2", n)
	}
}

func TestConcurrentSendsForOnePhoneRespectLimit(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{Cooldown: -1})
	var ok, limited atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch st, _ := e.send("081234567890", "login"); st {
			case 201:
				ok.Add(1)
			case 429:
				limited.Add(1)
			default:
				t.Errorf("status %d", st)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 3 || limited.Load() != 5 || e.out.count() != 3 {
		t.Fatalf("ok=%d limited=%d terkirim=%d", ok.Load(), limited.Load(), e.out.count())
	}
	// Dari tiga kode, hanya yang terakhir berlaku.
	if n := e.count(`status = 'sent'`); n != 1 {
		t.Fatalf("kode aktif = %d", n)
	}
}

func TestSendProviderFailure(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{})
	e.out.err = errors.New("fonnte: provider membalas status 500 api_key=" + apiKey + " target=6281234567890")
	st, out := e.send("081234567890", "login")
	if st != 502 || out["data"].(map[string]any)["code"] != "send_failed" {
		t.Fatalf("%d %v", st, out)
	}
	if s := fmt.Sprint(out); strings.Contains(s, apiKey) || strings.Contains(s, "62812") {
		t.Fatalf("bocor: %s", s)
	}
	var id string
	_ = e.pool.QueryRow(context.Background(), `SELECT id::text FROM _otp_logs`).Scan(&id)
	r := e.row(id)
	if r.status != "send_failed" || r.message == nil || *r.message != "Provider gagal mengirim pesan" || r.finished == nil {
		t.Fatalf("baris tersimpan walau gagal: %+v", r)
	}
	// Kode dari permintaan yang gagal dikirim tidak bisa dipakai.
	if st, _ := e.verify(id, "081234567890", "000000"); st != 400 || e.row(id).attempts != 0 {
		t.Fatal("send_failed tidak boleh bisa diverifikasi")
	}
}

func TestNotConfigured(t *testing.T) {
	for name, set := range map[string]map[string]string{
		"provider kosong":    {"provider": ""},
		"provider asing":     {"provider": "telegram"},
		"api_key kosong":     {"api_key": ""},
		"api_key pendek":     {"api_key": "pendek"},
		"api_key spasi":      {"api_key": "ada spasi di sini"},
		"ttl nol":            {"otp_ttl_minutes": "0"},
		"ttl 11":             {"otp_ttl_minutes": "11"},
		"ttl huruf":          {"otp_ttl_minutes": "abc"},
		"templat tanpa kode": {"template": "Kode Anda sudah dikirim"},
		"templat panjang":    {"template": "{{code}} " + strings.Repeat("a", 300)},
		"templat kontrol":    {"template": "{{code}}\x07"},
		"url http":           {"provider_url": "http://wablas.contoh.id"},
		"url userinfo":       {"provider_url": "https://user:pass@wablas.contoh.id"},
		"url sampah":         {"provider_url": "bukan url"},
		"url query":          {"provider_url": "https://wablas.contoh.id/?x=1"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, otpwhatsapp.Options{})
			for k, v := range set {
				t.Setenv(plugins.EnvName("otp-whatsapp", k), v)
			}
			st, out := e.send("081234567890", "login")
			if st != 503 || out["data"].(map[string]any)["code"] != "plugin_not_configured" {
				t.Fatalf("%d %v", st, out)
			}
			if strings.Contains(fmt.Sprint(out), apiKey) || e.out.count() != 0 || e.count("true") != 0 {
				t.Fatalf("tidak boleh bocor/mengirim/mencatat: %v", out)
			}
		})
	}
	t.Run("twilio butuh SID:Token dan pengirim", func(t *testing.T) {
		for name, set := range map[string]map[string]string{
			"tanpa titik dua":     {"api_key": "ACtanpatitikdua"},
			"tanpa pengirim":      {"api_key": "ACxx:token-twilio"},
			"pengirim bukan e164": {"api_key": "ACxx:token-twilio", "sender": "14155238886"},
		} {
			e := newEnv(t, otpwhatsapp.Options{Providers: map[string]otpwhatsapp.Provider{"twilio": &sink{}}})
			t.Setenv(plugins.EnvName("otp-whatsapp", "provider"), "twilio")
			for k, v := range set {
				t.Setenv(plugins.EnvName("otp-whatsapp", k), v)
			}
			if st, _ := e.send("081234567890", "login"); st != 503 {
				t.Fatalf("%s = %d", name, st)
			}
		}
		e := newEnv(t, otpwhatsapp.Options{Providers: map[string]otpwhatsapp.Provider{"twilio": &sink{}}})
		t.Setenv(plugins.EnvName("otp-whatsapp", "provider"), "TWILIO")
		t.Setenv(plugins.EnvName("otp-whatsapp", "api_key"), "ACxx:token-twilio")
		t.Setenv(plugins.EnvName("otp-whatsapp", "sender"), "+14155238886")
		if st, out := e.send("081234567890", "login"); st != 201 {
			t.Fatalf("twilio lengkap = %d %v", st, out)
		}
	})
}

func TestSettingsFromPluginConfigAndCustomTemplate(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{})
	t.Setenv(plugins.EnvName("otp-whatsapp", "provider"), "")
	t.Setenv(plugins.EnvName("otp-whatsapp", "api_key"), "")
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO _plugins (name, version, config) VALUES ('otp-whatsapp','0.5.0',$1::jsonb)`,
		`{"provider":"fonnte","api_key":"kunci-dari-config-1","otp_ttl_minutes":7,"template":"OTP {{code}} ({{minutes}} mnt) {{code}}"}`); err != nil {
		t.Fatal(err)
	}
	// api_key rahasia: yang ada di database diabaikan sampai diisi lewat env.
	if st, out := e.send("081234567890", "register"); st != 503 {
		t.Fatalf("rahasia di database harus diabaikan: %d %v", st, out)
	}
	t.Setenv(plugins.EnvName("otp-whatsapp", "api_key"), "kunci-dari-env-1")
	st, out := e.send("081234567890", "register")
	if st != 201 || out["expires_in"] != float64(420) {
		t.Fatalf("%d %v", st, out)
	}
	code := e.out.lastCode(t)
	if got := e.out.last().text; got != fmt.Sprintf("OTP %s (7 mnt) %s", code, code) {
		t.Fatalf("templat: %q", got)
	}
	if e.out.last().cfg.APIKey != "kunci-dari-env-1" {
		t.Fatal("api_key harus dari env, bukan database")
	}
	var ttl float64
	_ = e.pool.QueryRow(context.Background(), `SELECT extract(epoch FROM expires_at - created_at) FROM _otp_logs`).Scan(&ttl)
	if ttl < 419 || ttl > 421 {
		t.Fatalf("expires_at - created_at = %v", ttl)
	}
}

// Kode diturunkan dari kunci server: instance lain (atau restart) dengan kunci sama bisa
// memverifikasi tanpa penyimpanan, kunci lain tidak.
func TestCodeIsStatelessAndTiedToServerKey(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{})
	id := e.mustSend("081234567890")
	code := e.out.lastCode(t)

	mk := func(key []byte) *plugins.Registry {
		reg := plugins.NewRegistry()
		reg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
		_ = reg.Load(otpwhatsapp.New(otpwhatsapp.Options{Key: key, Providers: map[string]otpwhatsapp.Provider{"fonnte": &sink{}}}))
		reg.SetEnabled("otp-whatsapp", true)
		return reg
	}
	verifyWith := func(reg *plugins.Registry, id, phone, code string) int {
		rt, _, _, _, _ := reg.Match("POST", "otp-whatsapp", "verify")
		b, _ := json.Marshal(map[string]any{"request_id": id, "phone": phone, "code": code})
		_, err := reg.Serve(context.Background(), "otp-whatsapp", rt, &plugins.Request{Method: "POST", Body: b, DB: e.pool})
		var pe *plugins.Error
		if errors.As(err, &pe) {
			return pe.Status
		}
		if err != nil {
			t.Fatal(err)
		}
		return 200
	}
	// Kunci lain: kode asli ditolak (dan menggunakan satu percobaan).
	if st := verifyWith(mk([]byte("kunci-lain-kunci-lain-kunci-lain-32")), id, "081234567890", code); st != 400 {
		t.Fatalf("kunci lain = %d", st)
	}
	// Kunci sama pada instance baru: diterima.
	if st := verifyWith(mk(key32), id, "081234567890", code); st != 200 {
		t.Fatalf("kunci sama = %d", st)
	}
}

func TestCodesDifferPerRequestAndLookRandom(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{Cooldown: -1, PhoneLimit: 1000, GlobalLimit: 100000})
	seen := map[string]bool{}
	for i := 0; i < 60; i++ {
		e.mustSend(fmt.Sprintf("0812345%05d", i))
		seen[e.out.lastCode(t)] = true
	}
	if len(seen) < 55 {
		t.Fatalf("hanya %d kode berbeda dari 60 permintaan", len(seen))
	}
	// Nomor dan tujuan sama, permintaan berbeda: kode berbeda (id ikut dalam turunan). Dua kode
	// bisa kebetulan sama (1 banding sejuta), 20 kode tidak mungkin sama semua.
	same := map[string]bool{}
	for i := 0; i < 20; i++ {
		e.mustSend("081200000001")
		same[e.out.lastCode(t)] = true
	}
	if len(same) < 2 {
		t.Fatalf("20 permintaan menghasilkan kode yang sama: %v", same)
	}
}

func TestKeyTooShortAndDerivedFromServerSecret(t *testing.T) {
	// Options.Key pendek ditolak saat dipakai.
	e := newEnv(t, otpwhatsapp.Options{Key: []byte("0123456789abcdef")})
	if st, _ := e.send("081234567890", "login"); st != 500 || e.count("true") != 0 {
		t.Fatalf("kunci pendek = %d", st)
	}
	// Tanpa Options.Key: diturunkan dari secret JWT server di _settings; stabil antar instance.
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	out := &sink{}
	mk := func() *plugins.Registry {
		reg := plugins.NewRegistry()
		reg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
		_ = reg.Load(otpwhatsapp.New(otpwhatsapp.Options{Providers: map[string]otpwhatsapp.Provider{"fonnte": out}}))
		reg.SetEnabled("otp-whatsapp", true)
		return reg
	}
	t.Setenv(plugins.EnvName("otp-whatsapp", "provider"), "fonnte")
	t.Setenv(plugins.EnvName("otp-whatsapp", "api_key"), apiKey)
	call := func(reg *plugins.Registry, path string, body map[string]any) (*plugins.Response, error) {
		rt, _, _, _, _ := reg.Match("POST", "otp-whatsapp", path)
		b, _ := json.Marshal(body)
		return reg.Serve(ctx, "otp-whatsapp", rt, &plugins.Request{Method: "POST", Body: b, DB: pool})
	}
	resp, err := call(mk(), "send", map[string]any{"phone": "081234567890", "purpose": "login"})
	if err != nil {
		t.Fatal(err)
	}
	id := resp.JSON.(map[string]any)["request_id"].(string)
	// Instance kedua (mis. server lain) memverifikasi dengan kunci turunan yang sama.
	if _, err := call(mk(), "verify", map[string]any{"request_id": id, "phone": "081234567890", "code": out.lastCode(t)}); err != nil {
		t.Fatalf("instance lain: %v", err)
	}
}

func TestManifestAndRoutes(t *testing.T) {
	r := plugins.NewRegistry()
	if err := r.Load(otpwhatsapp.New(otpwhatsapp.Options{})); err != nil {
		t.Fatal(err)
	}
	m, _ := r.Meta("otp-whatsapp")
	routes := r.Routes()
	if m.Title != "OTP WhatsApp" || !m.Official || len(routes) != 2 || routes[0].Path != "/api/plugins/otp-whatsapp/send" || routes[0].Auth != plugins.AuthPublic ||
		routes[1].Path != "/api/plugins/otp-whatsapp/verify" || routes[1].Auth != plugins.AuthPublic {
		t.Fatalf("%+v %+v", m, routes)
	}
	if v, _ := r.Version("otp-whatsapp"); v != otpwhatsapp.Version {
		t.Fatal(v)
	}
}

// ---- adapter provider bawaan ----

func TestFonnteAdapter(t *testing.T) {
	var gotAuth, gotTarget, gotMsg, gotCT string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotAuth, gotTarget, gotMsg, gotCT = r.Header.Get("Authorization"), r.PostForm.Get("target"), r.PostForm.Get("message"), r.Header.Get("Content-Type")
		if r.URL.Path != "/send" || r.Method != "POST" {
			w.WriteHeader(404)
			return
		}
		_, _ = w.Write([]byte(`{"status":true,"id":["1"]}`))
	}))
	defer srv.Close()
	a := otpwhatsapp.Fonnte{BaseURL: srv.URL + "/"}
	if err := a.Send(context.Background(), otpwhatsapp.ProviderConfig{APIKey: "tok-fonnte"}, "+6281234567890", "Kode 123456"); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "tok-fonnte" || gotTarget != "6281234567890" || gotMsg != "Kode 123456" || !strings.HasPrefix(gotCT, "application/x-www-form-urlencoded") {
		t.Fatalf("%q %q %q %q", gotAuth, gotTarget, gotMsg, gotCT)
	}
	assertProviderErrors(t, "fonnte", func(base string) error {
		return otpwhatsapp.Fonnte{BaseURL: base}.Send(context.Background(), otpwhatsapp.ProviderConfig{APIKey: "tok-fonnte-RAHASIA"}, "+6281234567890", "Kode 654321")
	})
}

func TestWablasAdapter(t *testing.T) {
	var gotAuth, gotPhone, gotMsg, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		gotAuth, gotPhone, gotMsg, gotPath = r.Header.Get("Authorization"), b["phone"], b["message"], r.URL.Path
		_, _ = w.Write([]byte(`{"status":true}`))
	}))
	defer srv.Close()
	err := otpwhatsapp.Wablas{}.Send(context.Background(), otpwhatsapp.ProviderConfig{APIKey: "tok.secret", BaseURL: srv.URL}, "+6281234567890", "Kode 123456")
	if err != nil || gotAuth != "tok.secret" || gotPhone != "6281234567890" || gotMsg != "Kode 123456" || gotPath != "/api/send-message" {
		t.Fatalf("%v %q %q %q %q", err, gotAuth, gotPhone, gotMsg, gotPath)
	}
	assertProviderErrors(t, "wablas", func(base string) error {
		return otpwhatsapp.Wablas{}.Send(context.Background(), otpwhatsapp.ProviderConfig{APIKey: "tok-wablas-RAHASIA", BaseURL: base}, "+6281234567890", "Kode 654321")
	})
}

func TestTwilioAdapter(t *testing.T) {
	var user, pass, to, from, body, path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		user, pass, _ = r.BasicAuth()
		to, from, body, path = r.PostForm.Get("To"), r.PostForm.Get("From"), r.PostForm.Get("Body"), r.URL.Path
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"sid":"SMxxxx","status":"queued"}`))
	}))
	defer srv.Close()
	a := otpwhatsapp.Twilio{BaseURL: srv.URL}
	cfg := otpwhatsapp.ProviderConfig{APIKey: "ACabc123:authtoken9", Sender: "+14155238886"}
	if err := a.Send(context.Background(), cfg, "+6281234567890", "Kode 123456"); err != nil {
		t.Fatal(err)
	}
	if user != "ACabc123" || pass != "authtoken9" || to != "whatsapp:+6281234567890" || from != "whatsapp:+14155238886" || body != "Kode 123456" || path != "/2010-04-01/Accounts/ACabc123/Messages.json" {
		t.Fatalf("%q %q %q %q %q %q", user, pass, to, from, body, path)
	}
	for _, bad := range []otpwhatsapp.ProviderConfig{{APIKey: "tanpatitikdua", Sender: "+1"}, {APIKey: "AC:", Sender: "+1"}, {APIKey: "AC:tok"}} {
		if err := a.Send(context.Background(), bad, "+6281234567890", "x"); err == nil {
			t.Fatalf("%+v harus ditolak", bad)
		}
	}
	for name, h := range map[string]http.HandlerFunc{
		"401": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"message":"authtoken9 salah"}`))
		},
		"tanpa sid":  func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(201); _, _ = w.Write([]byte(`{}`)) },
		"bukan json": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(201); _, _ = w.Write([]byte(`<html>`)) },
	} {
		s := httptest.NewServer(h)
		err := otpwhatsapp.Twilio{BaseURL: s.URL}.Send(context.Background(), cfg, "+6281234567890", "Kode 654321")
		s.Close()
		if err == nil || strings.Contains(err.Error(), "authtoken9") || strings.Contains(err.Error(), "6281234567890") || strings.Contains(err.Error(), "654321") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// Server mati: galat generik tanpa URL (yang memuat SID akun).
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	if err := (otpwhatsapp.Twilio{BaseURL: dead.URL}).Send(context.Background(), cfg, "+6281234567890", "x"); err == nil || strings.Contains(err.Error(), "ACabc123") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("galat transport: %v", err)
	}
}

// assertProviderErrors memeriksa adapter berbasis {"status": bool}: ditolak, 5xx, bukan JSON,
// redirect tidak diikuti, dan galat tidak memuat kunci, nomor, atau isi pesan.
func assertProviderErrors(t *testing.T, who string, send func(base string) error) {
	t.Helper()
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer other.Close()
	for name, h := range map[string]http.HandlerFunc{
		"status false": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"status":false,"reason":"token tok-RAHASIA 6281234567890 Kode 654321"}`))
		},
		"status string": func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"status":"true"}`)) },
		"tanpa status":  func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{}`)) },
		"5xx": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(503)
			_, _ = w.Write([]byte(`{"status":true}`))
		},
		"bukan json": func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`<html>`)) },
		"redirect": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		},
	} {
		s := httptest.NewServer(h)
		err := send(s.URL)
		s.Close()
		if err == nil {
			t.Fatalf("%s/%s: harus gagal", who, name)
		}
		for _, secret := range []string{"RAHASIA", "6281234567890", "654321", "127.0.0.1"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("%s/%s: galat memuat %q: %v", who, name, secret, err)
			}
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("%s: redirect diikuti", who)
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	if err := send(dead.URL); err == nil || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("%s: galat transport: %v", who, err)
	}
}

// Adapter bawaan dipakai lewat pengaturan provider_url (Wablas) dan bisa diganti lewat Options.
func TestDefaultWablasAdapterThroughPlugin(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		got = b["phone"] + "|" + r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"status":true}`))
	}))
	defer srv.Close()
	e := newEnv(t, otpwhatsapp.Options{AllowHTTP: true})
	t.Setenv(plugins.EnvName("otp-whatsapp", "provider"), "wablas")
	t.Setenv(plugins.EnvName("otp-whatsapp", "provider_url"), srv.URL)
	if st, out := e.send("081234567890", "login"); st != 201 {
		t.Fatalf("%d %v", st, out)
	}
	if got != "6281234567890|"+apiKey {
		t.Fatalf("got %q", got)
	}
}

// Tebakan paralel tidak boleh melewati batas percobaan (baris dikunci saat verifikasi).
func TestConcurrentWrongGuessesCannotExceedMaxAttempts(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{})
	id := e.mustSend("081234567890")
	code := e.out.lastCode(t)
	var wg sync.WaitGroup
	var badRequest, locked atomic.Int32
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			guess := fmt.Sprintf("%06d", (i*7919+13)%1000000)
			if guess == code {
				guess = wrong(code)
			}
			switch st, _ := e.verify(id, "081234567890", guess); st {
			case 400:
				badRequest.Add(1)
			case 429:
				locked.Add(1)
			default:
				t.Errorf("status %d", st)
			}
		}(i)
	}
	wg.Wait()
	r := e.row(id)
	if r.status != "failed" || r.attempts != 5 || locked.Load() != 1 || badRequest.Load() != 11 {
		t.Fatalf("%+v terkunci=%d lainnya=%d", r, locked.Load(), badRequest.Load())
	}
}

// Kode terikat pada tujuan: setiap tujuan bisa diverifikasi, dan baris yang tujuannya diubah
// (mis. login -> reset) tidak lagi cocok dengan kode lama.
func TestCodeIsBoundToPurpose(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{Cooldown: -1, PhoneLimit: 100})
	for _, purpose := range []string{"register", "reset"} {
		st, out := e.send("081234567890", purpose)
		if st != 201 {
			t.Fatal(out)
		}
		if st, o := e.verify(out["request_id"].(string), "081234567890", e.out.lastCode(t)); st != 200 || o["purpose"] != purpose {
			t.Fatalf("%s: %d %v", purpose, st, o)
		}
	}
	id := e.mustSend("081234567890")
	code := e.out.lastCode(t)
	if _, err := e.pool.Exec(context.Background(), `UPDATE _otp_logs SET purpose = 'reset' WHERE id = $1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.verify(id, "081234567890", code); st != 400 {
		t.Fatalf("kode login dipakai untuk reset = %d", st)
	}
}

// Permintaan yang dibatasi tidak ikut dihitung ke batas global.
func TestRateLimitedRowsDoNotCountTowardGlobalLimit(t *testing.T) {
	e := newEnv(t, otpwhatsapp.Options{GlobalLimit: 3})
	e.mustSend("081234567891")
	if st, _ := e.send("081234567891", "login"); st != 429 { // jeda -> baris rate_limited
		t.Fatal("harus dibatasi")
	}
	if e.count(`status = 'rate_limited'`) != 1 {
		t.Fatal("baris rate_limited tidak tercatat")
	}
	e.mustSend("081234567892")
	if st, out := e.send("081234567893", "login"); st != 201 {
		t.Fatalf("2 terkirim + 1 dibatasi masih di bawah batas 3: %d %v", st, out)
	}
}

// retry_after_seconds menghitung sisa waktu sebenarnya, dibulatkan ke atas.
func TestRetryAfterReflectsRemainingTime(t *testing.T) {
	retry := func(e *env) float64 {
		t.Helper()
		st, out := e.send("081234567890", "login")
		if st != 429 {
			t.Fatalf("status %d %v", st, out)
		}
		return out["data"].(map[string]any)["retry_after_seconds"].(float64)
	}
	t.Run("jeda", func(t *testing.T) {
		e := newEnv(t, otpwhatsapp.Options{})
		e.mustSend("081234567890")
		_, _ = e.pool.Exec(context.Background(), `UPDATE _otp_logs SET created_at = now() - interval '20.5 seconds'`)
		if r := retry(e); r != 10 { // 9,5 detik lebih sedikit, dibulatkan ke atas
			t.Fatalf("retry_after = %v, harus 10", r)
		}
	})
	t.Run("jendela per nomor", func(t *testing.T) {
		e := newEnv(t, otpwhatsapp.Options{Cooldown: -1})
		for i := 0; i < 3; i++ {
			e.mustSend("081234567890")
		}
		_, _ = e.pool.Exec(context.Background(), `UPDATE _otp_logs SET created_at = now() - interval '5 minutes'`)
		// Semua baris berumur 5 menit: jendela 10 menit tersisa 5 menit.
		if r := retry(e); r < 298 || r > 300 {
			t.Fatalf("retry_after = %v, harus ~300", r)
		}
	})
}
