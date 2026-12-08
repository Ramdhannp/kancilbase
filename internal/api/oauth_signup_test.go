package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
)

// openUsersSignup membuka rule create collection users untuk anonim (superuser lewat DB bila
// server memakai token, jadi lewat login superuser).
func openUsersSignup(e *testEnv) { setUsersCreateRule(e, "@public") }

func setUsersCreateRule(e *testEnv, rule string) {
	e.t.Helper()
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _superusers WHERE email = 'ops@contoh.id'`).Scan(&n)
	if n == 0 {
		seedSuperuser(e, "ops@contoh.id", "kancil12345")
	}
	su := login(e, "ops@contoh.id", "kancil12345")
	if code, out := e.send("PATCH", "/api/admin/collections/users/rules", map[string]any{"rules": map[string]any{"create": rule}}, bearer(su["token"].(string))); code != 200 {
		e.t.Fatalf("rule create: %d %v", code, out)
	}
}

func timeNow() time.Time { return time.Now() }

func googleProfile(f *fakeProvider, key, email string, verified bool) {
	f.profiles[key] = map[string]any{"sub": "g-" + key, "email": email, "email_verified": verified, "name": "Rani"}
}

func (e *testEnv) userCount() int {
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM users`).Scan(&n)
	return n
}

// Login OAuth2 tidak boleh membuat akun baru bila pendaftaran biasa ditutup.
func TestOAuthSignupRespectsCreateRule(t *testing.T) {
	e := newJWTEnv(t)
	f := newFakeProvider(t)
	configureOAuth(e, f)

	googleProfile(f, "a", "baru@contoh.id", true)
	back := e.oauthFlow(f, "users", "google", "/app", "a")
	if back.Query().Get("error") != auth.OAuthSignupClosed || back.Query().Get("oauth_code") != "" || e.userCount() != 0 {
		t.Fatalf("rule create terkunci: %s (users=%d)", back, e.userCount())
	}

	// Rule bersyarat data: hanya email tertentu yang boleh mendaftar.
	setUsersCreateRule(e, `@request.body.email = "boleh@contoh.id"`)
	googleProfile(f, "b", "tidak@contoh.id", true)
	if back := e.oauthFlow(f, "users", "google", "/app", "b"); back.Query().Get("error") != auth.OAuthSignupClosed || e.userCount() != 0 {
		t.Fatalf("rule bersyarat menolak: %s (users=%d)", back, e.userCount())
	}
	googleProfile(f, "c", "boleh@contoh.id", true)
	back = e.oauthFlow(f, "users", "google", "/app", "c")
	if back.Query().Get("error") != "" || back.Query().Get("oauth_code") == "" || e.userCount() != 1 {
		t.Fatalf("rule bersyarat meloloskan: %s (users=%d)", back, e.userCount())
	}
	code, _, out := e.postRaw("/api/collections/users/auth-with-oauth2-code", map[string]any{"code": back.Query().Get("oauth_code")})
	rec, _ := out["record"].(map[string]any)
	if code != 200 || rec["email"] != "boleh@contoh.id" || rec["verified"] != true || rec["name"] != "Rani" {
		t.Fatalf("akun baru: %d %v", code, out)
	}

	// Akun yang sudah ada tetap bisa masuk walau pendaftaran ditutup.
	setUsersCreateRule(e, "")
	f.profiles["d"] = f.profiles["c"]
	if back := e.oauthFlow(f, "users", "google", "/app", "d"); back.Query().Get("oauth_code") == "" {
		t.Fatalf("akun lama saat pendaftaran ditutup: %s", back)
	}
	if e.userCount() != 1 {
		t.Fatalf("akun ganda: %d", e.userCount())
	}
}

// Pra-pembajakan: penyerang mendaftar dengan email korban lebih dulu. Saat korban login lewat
// OAuth2, kredensial penyerang tidak boleh ikut "diverifikasi" dan tetap berlaku.
func TestOAuthLinkingUnverifiedAccountDropsOldCredentials(t *testing.T) {
	e := newJWTEnv(t)
	f := newFakeProvider(t)
	configureOAuth(e, f)
	openUsersSignup(e)

	if code, out := e.anon("POST", usersRecords, signupBody("korban@contoh.id", "password-penyerang1")); code != 200 && code != 201 {
		t.Fatalf("daftar penyerang: %d %v", code, out)
	}
	attacker := loginUser(e, "korban@contoh.id", "password-penyerang1")
	// Penyerang juga menyiapkan token reset yang belum dipakai.
	var uid string
	_ = e.pool.QueryRow(context.Background(), `SELECT id::text FROM users`).Scan(&uid)
	resetTok, err := auth.IssueToken(context.Background(), e.pool, "users", uid, auth.TokenPasswordReset, auth.PasswordResetTTL, timeNow())
	if err != nil {
		t.Fatal(err)
	}

	googleProfile(f, "v", "korban@contoh.id", true)
	back := e.oauthFlow(f, "users", "google", "/app", "v")
	if back.Query().Get("oauth_code") == "" {
		t.Fatalf("korban gagal masuk: %s", back)
	}
	code, _, out := e.postRaw("/api/collections/users/auth-with-oauth2-code", map[string]any{"code": back.Query().Get("oauth_code")})
	if code != 200 || out["record"].(map[string]any)["verified"] != true || out["record"].(map[string]any)["id"] != uid {
		t.Fatalf("korban: %d %v", code, out)
	}
	if c, o := e.send("GET", "/api/collections/users/sessions", nil, bearer(attacker["token"].(string))); c != 401 || reason(o) != "revoked" {
		t.Fatalf("sesi penyerang: %d %v", c, o)
	}
	if c, _, _ := e.postRaw(usersLogin, map[string]any{"identity": "korban@contoh.id", "password": "password-penyerang1"}); c == 200 {
		t.Fatal("password penyerang masih berlaku")
	}
	if _, o := e.mailPost("users", "inspect-token", map[string]any{"type": "password_reset", "token": resetTok}); o["state"] != "used" {
		t.Fatalf("token reset penyerang: %v", o)
	}
	// Sesi korban sendiri tetap hidup.
	if c, _ := e.send("GET", "/api/collections/users/sessions", nil, bearer(out["token"].(string))); c != 200 {
		t.Fatalf("sesi korban: %d", c)
	}
}

// Akun yang sudah terverifikasi tidak disentuh login OAuth2: password dan sesinya tetap.
func TestOAuthLinkingVerifiedAccountKeepsCredentials(t *testing.T) {
	e := newJWTEnv(t)
	f := newFakeProvider(t)
	configureOAuth(e, f)
	id := seedUser(e, "rani@contoh.id", "rahasia123")
	if _, err := e.pool.Exec(context.Background(), `UPDATE users SET verified = true WHERE id::text = $1`, id); err != nil {
		t.Fatal(err)
	}
	phone := loginUser(e, "rani@contoh.id", "rahasia123")

	googleProfile(f, "r", "Rani@Contoh.id", true)
	if back := e.oauthFlow(f, "users", "google", "/app", "r"); back.Query().Get("oauth_code") == "" {
		t.Fatalf("login: %s", back)
	}
	if c, _ := e.send("GET", "/api/collections/users/sessions", nil, bearer(phone["token"].(string))); c != 200 {
		t.Fatalf("sesi lama ikut tercabut: %d", c)
	}
	loginUser(e, "rani@contoh.id", "rahasia123")
	if e.userCount() != 1 {
		t.Fatalf("akun ganda: %d", e.userCount())
	}
	// Email provider yang belum terverifikasi ditolak dan tidak mengubah apa pun.
	googleProfile(f, "u", "rani@contoh.id", false)
	if back := e.oauthFlow(f, "users", "google", "/app", "u"); back.Query().Get("error") != auth.OAuthEmailUnverified {
		t.Fatalf("email belum terverifikasi: %s", back)
	}
}
