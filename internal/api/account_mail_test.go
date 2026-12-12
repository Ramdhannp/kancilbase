package api_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/mailer"
)

type fakeMailer struct {
	mu   sync.Mutex
	sent []mailer.Message
	err  error
}

func (f *fakeMailer) Send(_ context.Context, _ mailer.Settings, m mailer.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, m)
	return nil
}

func (f *fakeMailer) messages() []mailer.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]mailer.Message(nil), f.sent...)
}

var tokenRe = regexp.MustCompile(`token=([^&\s]+)`)

func tokenIn(t *testing.T, m mailer.Message) string {
	t.Helper()
	g := tokenRe.FindStringSubmatch(m.Text)
	if g == nil {
		t.Fatalf("tidak ada token di email: %q", m.Text)
	}
	tok, _ := url.QueryUnescape(g[1])
	return tok
}

// mailEnv server mode JWT dengan pengirim palsu; email dikonfigurasi lewat admin bila configure.
func mailEnv(t *testing.T, configure bool) (*testEnv, *fakeMailer, string) {
	t.Helper()
	e := newJWTEnv(t)
	fm := &fakeMailer{}
	e.api.Mailer = fm
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	su := login(e, "admin@contoh.id", "kancil12345")
	suTok := su["token"].(string)
	if configure {
		code, out := e.send("PATCH", "/api/admin/settings/email", map[string]any{
			"appUrl": "https://app.contoh.id/", "host": "smtp.contoh.id", "from": "no-reply@contoh.id", "fromName": "KancilBase"}, bearer(suTok))
		if code != 200 || out["configured"] != true {
			t.Fatalf("konfigurasi email: %d %v", code, out)
		}
	}
	return e, fm, suTok
}

func (e *testEnv) mailPost(collection, action string, body any) (int, map[string]any) {
	e.t.Helper()
	code, _, out := e.postRaw("/api/collections/"+collection+"/"+action, body)
	return code, out
}

func (e *testEnv) logs(action string) int {
	e.t.Helper()
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _logs WHERE message = $1`, action).Scan(&n)
	return n
}

func TestEmailSettings(t *testing.T) {
	e, _, su := mailEnv(t, false)
	code, out := e.send("GET", "/api/admin/settings/email", nil, bearer(su))
	if code != 200 || out["configured"] != false || out["credentialsConfigured"] != false || len(out["missing"].([]any)) != 3 || out["port"] != float64(587) || out["tls"] != "starttls" {
		t.Fatalf("awal: %d %v", code, out)
	}
	if out["defaults"].(map[string]any)["resetBody"] == "" {
		t.Fatal("template bawaan tidak ditampilkan")
	}
	if code, _ := e.send("GET", "/api/admin/settings/email", nil, nil); code != 401 {
		t.Fatalf("tanpa login: %d", code)
	}
	seedUser(e, "rani@contoh.id", "rahasia123")
	u := loginUser(e, "rani@contoh.id", "rahasia123")
	if code, _ := e.send("PATCH", "/api/admin/settings/email", map[string]any{"host": "x.id"}, bearer(u["token"].(string))); code != 403 {
		t.Fatalf("pengguna biasa: %d", code)
	}
	bad := map[string]map[string]any{
		"appUrl": {"appUrl": "ftp://x.id"}, "port": {"port": 0}, "tls": {"tls": "ssl"}, "from": {"from": "bukan email"},
		"host": {"host": "smtp.x.id:25"}, "resetBody": {"templates": map[string]any{"resetBody": "tanpa tautan"}},
	}
	for field, body := range bad {
		code, out := e.send("PATCH", "/api/admin/settings/email", body, bearer(su))
		if code != 400 || out["data"].(map[string]any)[field] == nil {
			t.Errorf("%s: %d %v", field, code, out)
		}
	}
	// Gagal validasi tidak menyimpan apa pun.
	if _, out := e.send("GET", "/api/admin/settings/email", nil, bearer(su)); out["host"] != "" {
		t.Fatalf("tersimpan meski ditolak: %v", out)
	}
	// Sebagian field: yang lain tetap; app url dinormalkan tanpa garis miring akhir.
	e.send("PATCH", "/api/admin/settings/email", map[string]any{"host": "smtp.contoh.id", "from": "no-reply@contoh.id"}, bearer(su))
	_, out = e.send("PATCH", "/api/admin/settings/email", map[string]any{"appUrl": "https://app.contoh.id/", "templates": map[string]any{"resetSubject": "Reset {{.Email}}"}}, bearer(su))
	if out["configured"] != true || out["appUrl"] != "https://app.contoh.id" || out["host"] != "smtp.contoh.id" || out["templates"].(map[string]any)["resetSubject"] != "Reset {{.Email}}" {
		t.Fatalf("setelah patch: %v", out)
	}
	_, out = e.send("PATCH", "/api/admin/settings/email", map[string]any{"templates": map[string]any{"resetSubject": ""}}, bearer(su))
	if out["templates"].(map[string]any)["resetSubject"] != "" {
		t.Fatalf("template tidak kembali ke bawaan: %v", out)
	}
	// Kredensial tidak pernah muncul di respons.
	for k := range out {
		if strings.Contains(strings.ToLower(k), "password") || strings.Contains(strings.ToLower(k), "username") {
			t.Errorf("kunci %s tidak boleh ada", k)
		}
	}
	// authMethods ikut melaporkan email aktif.
	_, _, am := e.postRaw("/api/collections/users/auth-with-password", map[string]any{})
	_ = am
	code, am2 := e.send("GET", "/api/collections/users/auth-methods", nil, nil)
	if code != 200 || am2["emailEnabled"] != true {
		t.Fatalf("auth-methods: %d %v", code, am2)
	}
}

func TestMailRequestsWithoutSMTP(t *testing.T) {
	e, fm, _ := mailEnv(t, false)
	seedUser(e, "rani@contoh.id", "rahasia123")
	for _, action := range []string{"request-password-reset", "request-verification"} {
		code, out := e.mailPost("users", action, map[string]any{"email": "rani@contoh.id"})
		d, _ := out["data"].(map[string]any)
		if code != 503 || d["code"] != "smtp_not_configured" {
			t.Errorf("%s: %d %v", action, code, out)
		}
	}
	if _, am := e.send("GET", "/api/collections/users/auth-methods", nil, nil); am["emailEnabled"] != false {
		t.Fatalf("emailEnabled: %v", am)
	}
	e.api.WaitMail()
	if len(fm.messages()) != 0 {
		t.Fatal("email terkirim tanpa SMTP")
	}
	// Validasi isian tetap berjalan.
	for _, email := range []string{"", "bukan-email"} {
		if code, out := e.mailPost("users", "request-password-reset", map[string]any{"email": email}); code != 400 || out["data"].(map[string]any)["email"] == nil {
			t.Errorf("email %q: %d %v", email, code, out)
		}
	}
	// Superuser tidak punya verifikasi email; collection bukan auth 404.
	if code, _ := e.mailPost("_superusers", "request-verification", map[string]any{"email": "admin@contoh.id"}); code != 404 {
		t.Fatalf("verifikasi superuser: %d", code)
	}
	if code, _ := e.mailPost("posts", "request-password-reset", map[string]any{"email": "a@b.id"}); code != 404 {
		t.Fatalf("collection bukan auth: %d", code)
	}
}

func TestPasswordResetFlow(t *testing.T) {
	e, fm, _ := mailEnv(t, true)
	id := seedUser(e, "rani@contoh.id", "rahasia123")
	phone := loginUser(e, "rani@contoh.id", "rahasia123")
	laptop := loginUser(e, "rani@contoh.id", "rahasia123")

	// Alamat yang tidak ada dijawab sama dan tidak mengirim apa pun.
	code, _ := e.mailPost("users", "request-password-reset", map[string]any{"email": "hantu@contoh.id"})
	e.api.WaitMail()
	if code != 204 || len(fm.messages()) != 0 {
		t.Fatalf("akun tak ada: %d, %d email", code, len(fm.messages()))
	}
	code, _ = e.mailPost("users", "request-password-reset", map[string]any{"email": " RANI@contoh.id "})
	e.api.WaitMail()
	msgs := fm.messages()
	if code != 204 || len(msgs) != 1 || msgs[0].To != "rani@contoh.id" {
		t.Fatalf("permintaan: %d %+v", code, msgs)
	}
	if !strings.Contains(msgs[0].Text, "https://app.contoh.id/_/#/auth/reset?token=") || !strings.Contains(msgs[0].Text, "collection=users") || !strings.Contains(msgs[0].Text, "1 jam") {
		t.Fatalf("isi email: %q", msgs[0].Text)
	}
	tok := tokenIn(t, msgs[0])
	var stored int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _auth_tokens WHERE token_hash = $1 AND type = 'password_reset'`, auth.HashToken(tok)).Scan(&stored)
	var raw int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _auth_tokens WHERE token_hash = $1`, tok).Scan(&raw)
	if stored != 1 || raw != 0 {
		t.Fatalf("token harus tersimpan sebagai hash: hash=%d mentah=%d", stored, raw)
	}

	// Periksa token sebelum form.
	code, out := e.mailPost("users", "inspect-token", map[string]any{"type": "password_reset", "token": tok})
	if code != 200 || out["state"] != "valid" || out["email"] != "rani@contoh.id" || out["expiresAt"] == nil {
		t.Fatalf("inspect: %d %v", code, out)
	}
	if _, out := e.mailPost("users", "inspect-token", map[string]any{"type": "password_reset", "token": "tk_ngawur"}); out["state"] != "invalid" {
		t.Fatalf("inspect ngawur: %v", out)
	}
	if _, out := e.mailPost("_superusers", "inspect-token", map[string]any{"type": "password_reset", "token": tok}); out["state"] != "invalid" {
		t.Fatalf("token users dipakai di superuser: %v", out)
	}
	if code, _ := e.mailPost("users", "inspect-token", map[string]any{"type": "otp", "token": tok}); code != 400 {
		t.Fatalf("jenis ngawur: %d", code)
	}

	// Validasi password: tidak menghabiskan token.
	for name, body := range map[string]map[string]any{
		"pendek":           {"token": tok, "password": "pendek", "passwordConfirm": "pendek"},
		"mengandung email": {"token": tok, "password": "rani@contoh.id", "passwordConfirm": "rani@contoh.id"},
		"konfirmasi beda":  {"token": tok, "password": "rahasia-baru1", "passwordConfirm": "rahasia-baru2"},
	} {
		code, out := e.mailPost("users", "confirm-password-reset", body)
		d, _ := out["data"].(map[string]any)
		if code != 400 || d["code"] != "validation" || (d["password"] == nil && d["passwordConfirm"] == nil) {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	if _, out := e.mailPost("users", "inspect-token", map[string]any{"type": "password_reset", "token": tok}); out["state"] != "valid" {
		t.Fatalf("token terpakai oleh percobaan gagal: %v", out)
	}
	if code, out := e.mailPost("users", "confirm-password-reset", map[string]any{"token": "tk_ngawur", "password": "rahasia-baru1", "passwordConfirm": "rahasia-baru1"}); code != 400 || out["data"].(map[string]any)["code"] != "invalid_token" {
		t.Fatalf("token ngawur: %d %v", code, out)
	}

	code, out = e.mailPost("users", "confirm-password-reset", map[string]any{"token": tok, "password": "rahasia-baru1", "passwordConfirm": "rahasia-baru1"})
	if code != 200 || out["email"] != "rani@contoh.id" {
		t.Fatalf("reset: %d %v", code, out)
	}
	// Sekali pakai.
	if code, out := e.mailPost("users", "confirm-password-reset", map[string]any{"token": tok, "password": "rahasia-baru9", "passwordConfirm": "rahasia-baru9"}); code != 400 || out["data"].(map[string]any)["code"] != "invalid_token" {
		t.Fatalf("pakai ulang: %d %v", code, out)
	}
	if _, out := e.mailPost("users", "inspect-token", map[string]any{"type": "password_reset", "token": tok}); out["state"] != "used" {
		t.Fatalf("setelah dipakai: %v", out)
	}
	// Semua sesi lama mati, password lama tidak berlaku, yang baru bisa; akun jadi terverifikasi.
	for name, s := range map[string]map[string]any{"phone": phone, "laptop": laptop} {
		if code, out := e.send("GET", "/api/collections/users/sessions", nil, bearer(s["token"].(string))); code != 401 || reason(out) != "revoked" {
			t.Errorf("sesi %s: %d %v", name, code, out)
		}
	}
	var why string
	_ = e.pool.QueryRow(context.Background(), `SELECT DISTINCT revoked_reason FROM _sessions WHERE record_id::text = $1`, id).Scan(&why)
	if why != auth.RevokePasswordChanged {
		t.Fatalf("alasan: %q", why)
	}
	if code, _, _ := e.postRaw(usersLogin, map[string]any{"identity": "rani@contoh.id", "password": "rahasia123"}); code == 200 {
		t.Fatal("password lama masih berlaku")
	}
	loginUser(e, "rani@contoh.id", "rahasia-baru1")
	var verified bool
	_ = e.pool.QueryRow(context.Background(), `SELECT verified FROM users WHERE id::text = $1`, id).Scan(&verified)
	if !verified {
		t.Fatal("reset lewat email seharusnya menandai akun terverifikasi")
	}
	if e.logs("email.reset_requested") != 2 || e.logs("password.reset") != 1 {
		t.Fatalf("log: requested=%d reset=%d", e.logs("email.reset_requested"), e.logs("password.reset"))
	}
}

func TestPasswordResetNewRequestInvalidatesOld(t *testing.T) {
	e, fm, _ := mailEnv(t, true)
	seedUser(e, "rani@contoh.id", "rahasia123")
	for i := 0; i < 2; i++ {
		e.mailPost("users", "request-password-reset", map[string]any{"email": "rani@contoh.id"})
		e.api.WaitMail()
	}
	msgs := fm.messages()
	if len(msgs) != 2 {
		t.Fatalf("email: %d", len(msgs))
	}
	first, second := tokenIn(t, msgs[0]), tokenIn(t, msgs[1])
	if _, out := e.mailPost("users", "inspect-token", map[string]any{"type": "password_reset", "token": first}); out["state"] != "used" {
		t.Fatalf("tautan lama seharusnya tidak berlaku: %v", out)
	}
	if code, _ := e.mailPost("users", "confirm-password-reset", map[string]any{"token": second, "password": "rahasia-baru1", "passwordConfirm": "rahasia-baru1"}); code != 200 {
		t.Fatalf("tautan terbaru: %d", code)
	}
}

func TestPasswordResetExpired(t *testing.T) {
	e, fm, _ := mailEnv(t, true)
	seedUser(e, "rani@contoh.id", "rahasia123")
	e.mailPost("users", "request-password-reset", map[string]any{"email": "rani@contoh.id"})
	e.api.WaitMail()
	tok := tokenIn(t, fm.messages()[0])
	var ttl time.Duration
	_ = e.pool.QueryRow(context.Background(), `SELECT expires_at - now() FROM _auth_tokens WHERE type = 'password_reset'`).Scan(&ttl)
	if ttl < 55*time.Minute || ttl > time.Hour {
		t.Fatalf("masa berlaku reset: %v", ttl)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE _auth_tokens SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if _, out := e.mailPost("users", "inspect-token", map[string]any{"type": "password_reset", "token": tok}); out["state"] != "expired" {
		t.Fatalf("inspect: %v", out)
	}
	if code, out := e.mailPost("users", "confirm-password-reset", map[string]any{"token": tok, "password": "rahasia-baru1", "passwordConfirm": "rahasia-baru1"}); code != 400 || out["data"].(map[string]any)["code"] != "invalid_token" {
		t.Fatalf("kedaluwarsa: %d %v", code, out)
	}
}

func TestSuperuserPasswordReset(t *testing.T) {
	e, fm, _ := mailEnv(t, true)
	other := login(e, "admin@contoh.id", "kancil12345")
	e.mailPost("_superusers", "request-password-reset", map[string]any{"email": "admin@contoh.id"})
	e.api.WaitMail()
	msgs := fm.messages()
	if len(msgs) != 1 || !strings.Contains(msgs[0].Text, "collection=_superusers") {
		t.Fatalf("email: %+v", msgs)
	}
	tok := tokenIn(t, msgs[0])
	if code, _ := e.mailPost("users", "confirm-password-reset", map[string]any{"token": tok, "password": "kancil-baru-987", "passwordConfirm": "kancil-baru-987"}); code != 400 {
		t.Fatalf("token superuser dipakai di users: %d", code)
	}
	if code, out := e.mailPost("_superusers", "confirm-password-reset", map[string]any{"token": tok, "password": "kancil-baru-987", "passwordConfirm": "kancil-baru-987"}); code != 200 {
		t.Fatalf("reset superuser: %d %v", code, out)
	}
	if code, _ := e.send("GET", "/api/admin/collections", nil, bearer(other["token"].(string))); code != 401 {
		t.Fatalf("sesi admin lama: %d", code)
	}
	if code, _, _ := e.postRaw(suLogin, map[string]any{"email": "admin@contoh.id", "password": "kancil12345"}); code == 200 {
		t.Fatal("password lama masih berlaku")
	}
	login(e, "admin@contoh.id", "kancil-baru-987")
}

func TestVerificationFlow(t *testing.T) {
	e, fm, su := mailEnv(t, true)
	if code, out := e.send("PATCH", "/api/admin/collections/users/rules", map[string]any{"rules": map[string]any{"create": "@public"}}, bearer(su)); code != 200 {
		t.Fatalf("buka pendaftaran: %d %v", code, out)
	}
	code, out := e.anon("POST", usersRecords, signupBody("rani@contoh.id", "rahasia123"))
	if code != 200 && code != 201 {
		t.Fatalf("daftar: %d %v", code, out)
	}
	e.api.WaitMail()
	msgs := fm.messages()
	if len(msgs) != 1 || msgs[0].To != "rani@contoh.id" || !strings.Contains(msgs[0].Text, "/_/#/auth/verify?token=") || !strings.Contains(msgs[0].Text, "24 jam") {
		t.Fatalf("email verifikasi otomatis: %+v", msgs)
	}
	tok := tokenIn(t, msgs[0])
	var ttl time.Duration
	_ = e.pool.QueryRow(context.Background(), `SELECT expires_at - now() FROM _auth_tokens WHERE type = 'verification'`).Scan(&ttl)
	if ttl < 23*time.Hour+55*time.Minute {
		t.Fatalf("masa berlaku verifikasi: %v", ttl)
	}
	var verified bool
	check := func() bool {
		_ = e.pool.QueryRow(context.Background(), `SELECT verified FROM users`).Scan(&verified)
		return verified
	}
	if check() {
		t.Fatal("belum boleh terverifikasi")
	}
	// Token reset tidak bisa dipakai sebagai token verifikasi.
	e.mailPost("users", "request-password-reset", map[string]any{"email": "rani@contoh.id"})
	e.api.WaitMail()
	resetTok := tokenIn(t, fm.messages()[1])
	if code, _ := e.mailPost("users", "confirm-verification", map[string]any{"token": resetTok}); code != 400 || check() {
		t.Fatalf("token reset dipakai untuk verifikasi: %d", code)
	}

	code, out = e.mailPost("users", "confirm-verification", map[string]any{"token": tok})
	if code != 200 || out["email"] != "rani@contoh.id" || !check() {
		t.Fatalf("konfirmasi: %d %v verified=%v", code, out, verified)
	}
	if code, out := e.mailPost("users", "confirm-verification", map[string]any{"token": tok}); code != 400 || out["data"].(map[string]any)["code"] != "invalid_token" {
		t.Fatalf("pakai ulang: %d %v", code, out)
	}
	if code, _ := e.mailPost("users", "confirm-verification", map[string]any{"token": ""}); code != 400 {
		t.Fatalf("token kosong: %d", code)
	}
	// Akun yang sudah terverifikasi tidak dikirimi lagi, dengan respons yang sama.
	before := len(fm.messages())
	if code, _ := e.mailPost("users", "request-verification", map[string]any{"email": "rani@contoh.id"}); code != 204 {
		t.Fatalf("kirim ulang untuk akun terverifikasi: %d", code)
	}
	e.api.WaitMail()
	if len(fm.messages()) != before {
		t.Fatal("email dikirim ke akun yang sudah terverifikasi")
	}
}

func TestVerificationResendAndSuperuserCreate(t *testing.T) {
	e, fm, su := mailEnv(t, true)
	seedUser(e, "rani@contoh.id", "rahasia123")
	e.mailPost("users", "request-verification", map[string]any{"email": "rani@contoh.id"})
	e.api.WaitMail()
	if len(fm.messages()) != 1 {
		t.Fatalf("kirim ulang: %d", len(fm.messages()))
	}
	// Superuser membuat akun yang sudah terverifikasi: tidak ada email.
	code, out := e.send("POST", usersRecords, map[string]any{"email": "bayu@contoh.id", "password": "rahasia123", "passwordConfirm": "rahasia123", "verified": true}, bearer(su))
	if code != 200 && code != 201 {
		t.Fatalf("buat: %d %v", code, out)
	}
	e.api.WaitMail()
	if len(fm.messages()) != 1 {
		t.Fatalf("email untuk akun terverifikasi: %d", len(fm.messages()))
	}
}

func TestMailRateLimit(t *testing.T) {
	e, fm, _ := mailEnv(t, true)
	seedUser(e, "rani@contoh.id", "rahasia123")
	// Alamat tak dikenal pun dihitung, jadi batas tidak membocorkan ada tidaknya akun.
	for _, email := range []string{"rani@contoh.id", "hantu@contoh.id"} {
		for i := 0; i < 3; i++ {
			if code, _ := e.mailPost("users", "request-password-reset", map[string]any{"email": email}); code != 204 {
				t.Fatalf("%s #%d: %d", email, i, code)
			}
		}
		code, hdr, out := e.postRaw("/api/collections/users/request-password-reset", map[string]any{"email": strings.ToUpper(email)})
		if code != 429 || hdr.Get("Retry-After") == "" || out["data"].(map[string]any)["retryAfter"] == nil {
			t.Fatalf("%s setelah 3x: %d %v %v", email, code, hdr, out)
		}
	}
	e.api.WaitMail()
	if n := len(fm.messages()); n != 3 {
		t.Fatalf("email terkirim: %d (permintaan yang ditolak tidak boleh mengirim)", n)
	}
	// Batas per IP: banyak alamat berbeda dari satu IP.
	e2, _, _ := mailEnv(t, true)
	ok, limited := 0, 0
	for i := 0; i < 12; i++ {
		code, _ := e2.mailPost("users", "request-password-reset", map[string]any{"email": "orang" + string(rune('a'+i)) + "@contoh.id"})
		switch code {
		case 204:
			ok++
		case 429:
			limited++
		}
	}
	if ok != 10 || limited != 2 {
		t.Fatalf("per IP: lolos=%d ditolak=%d", ok, limited)
	}
}

func TestMailSendFailureIsHiddenAndLogged(t *testing.T) {
	e, fm, _ := mailEnv(t, true)
	seedUser(e, "rani@contoh.id", "rahasia123")
	fm.err = &mailer.SendError{Stage: "connect", Message: "Tidak bisa tersambung ke smtp.contoh.id:587."}
	code, _ := e.mailPost("users", "request-password-reset", map[string]any{"email": "rani@contoh.id"})
	e.api.WaitMail()
	if code != 204 {
		t.Fatalf("kegagalan SMTP tidak boleh terlihat oleh peminta: %d", code)
	}
	var reason string
	if err := e.pool.QueryRow(context.Background(), `SELECT data->>'reason' FROM _logs WHERE message = 'email.send_failed'`).Scan(&reason); err != nil || !strings.Contains(reason, "connect") {
		t.Fatalf("log gagal kirim: %q %v", reason, err)
	}
	var leaked int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _logs WHERE data::text ILIKE '%rani@contoh.id%'`).Scan(&leaked)
	if leaked != 0 {
		t.Fatal("alamat email tidak boleh masuk _logs")
	}
}

func TestSendTestEmail(t *testing.T) {
	e, fm, su := mailEnv(t, true)
	if code, _ := e.send("POST", "/api/admin/settings/email/test", map[string]any{"to": "a@b.id"}, nil); code != 401 {
		t.Fatalf("tanpa login: %d", code)
	}
	if code, out := e.send("POST", "/api/admin/settings/email/test", map[string]any{"to": "bukan email"}, bearer(su)); code != 400 {
		t.Fatalf("tujuan ngawur: %d %v", code, out)
	}
	code, out := e.send("POST", "/api/admin/settings/email/test", map[string]any{"to": "uji@contoh.id"}, bearer(su))
	if code != http.StatusOK || out["ok"] != true || len(fm.messages()) != 1 || fm.messages()[0].To != "uji@contoh.id" {
		t.Fatalf("tes: %d %v", code, out)
	}
	// Terlalu cepat: ditahan.
	if code, _ := e.send("POST", "/api/admin/settings/email/test", map[string]any{"to": "uji@contoh.id"}, bearer(su)); code != 429 {
		t.Fatalf("beruntun: %d", code)
	}
	if e.logs("email.test") != 1 {
		t.Fatalf("log email.test: %d", e.logs("email.test"))
	}

	// Gagal: tahap dan pesan terlihat oleh admin.
	e2, fm2, su2 := mailEnv(t, true)
	fm2.err = &mailer.SendError{Stage: "auth", Message: "Login SMTP ditolak.", Cause: errors.New("535 rahasia-internal")}
	code, out = e2.send("POST", "/api/admin/settings/email/test", map[string]any{"to": "uji@contoh.id"}, bearer(su2))
	d, _ := out["data"].(map[string]any)
	if code != 502 || d["code"] != "smtp_failed" || d["stage"] != "auth" || strings.Contains(out["message"].(string), "rahasia-internal") {
		t.Fatalf("gagal: %d %v", code, out)
	}
	// Belum dikonfigurasi.
	e3, _, su3 := mailEnv(t, false)
	if code, out := e3.send("POST", "/api/admin/settings/email/test", map[string]any{"to": "uji@contoh.id"}, bearer(su3)); code != 503 || out["data"].(map[string]any)["code"] != "smtp_not_configured" {
		t.Fatalf("belum diatur: %d %v", code, out)
	}
}
