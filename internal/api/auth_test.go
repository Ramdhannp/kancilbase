package api_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/Ramdhannp/kancilbase/internal/auth"
)

// mustOldHash kunci argon2id ber-parameter lama (t=1) dengan salt "saltsaltsaltsalt".
func mustOldHash(t *testing.T, password string) string {
	t.Helper()
	return base64.RawStdEncoding.EncodeToString(argon2.IDKey([]byte(password), []byte("saltsaltsaltsalt"), 1, 19456, 1, 32))
}

func seedSuperuser(e *testEnv, email, password string) string {
	e.t.Helper()
	hash, err := auth.HashPassword(password)
	if err != nil {
		e.t.Fatal(err)
	}
	var id string
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO _superusers (email, password_hash) VALUES ($1, $2) RETURNING id::text`, email, hash).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// postRaw seperti anon POST tetapi juga mengembalikan header.
func (e *testEnv) postRaw(path string, body any) (int, http.Header, map[string]any) {
	e.t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(e.srv.URL+path, "application/json", bytes.NewReader(b))
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, resp.Header, out
}

const suLogin = "/api/collections/_superusers/auth-with-password"

func TestSuperuserLogin(t *testing.T) {
	e := newEnv(t)
	id := seedSuperuser(e, "admin@contoh.id", "kancil12345")
	ctx := context.Background()

	code, _, out := e.postRaw(suLogin, map[string]any{"identity": "ADMIN@contoh.id ", "password": "kancil12345"})
	if code != 200 {
		t.Fatalf("login: %d %v", code, out)
	}
	rec := out["record"].(map[string]any)
	if rec["id"] != id || rec["email"] != "admin@contoh.id" || out["collection"] != "_superusers" {
		t.Fatalf("respons: %v", out)
	}
	if _, ok := rec["password_hash"]; ok {
		t.Fatal("password_hash bocor")
	}
	secret, err := auth.LoadOrCreateSecret(ctx, e.pool)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := auth.ParseToken(secret, out["token"].(string), time.Now())
	if err != nil || claims.Subject != id || claims.Collection != "_superusers" {
		t.Fatalf("token: %+v %v", claims, err)
	}
	exp, _ := time.Parse(time.RFC3339, out["expiresAt"].(string))
	if d := time.Until(exp); d < 14*time.Minute || d > 16*time.Minute {
		t.Fatalf("expiresAt: %v", exp)
	}
	sess, err := auth.GetSession(ctx, e.pool, claims.SessionID, time.Now())
	if err != nil || sess.RecordID != id || sess.UserAgent == "" {
		t.Fatalf("sesi: %+v %v", sess, err)
	}
	// Refresh token yang dikembalikan memang milik sesi itu.
	if s2, _, err := auth.RefreshSession(ctx, e.pool, out["refreshToken"].(string), time.Now()); err != nil || s2.ID != sess.ID {
		t.Fatalf("refresh token: %v", err)
	}
}

func TestLoginFailures(t *testing.T) {
	e := newEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")

	code, _, out := e.postRaw(suLogin, map[string]any{"email": "bukan-email", "password": ""})
	data := out["data"].(map[string]any)
	if code != 400 || data["email"] == nil || data["password"] == nil {
		t.Fatalf("validasi: %d %v", code, out)
	}
	// Email tak terdaftar dan password salah: pesan sama.
	_, _, a := e.postRaw(suLogin, map[string]any{"email": "siapa@contoh.id", "password": "x"})
	code, _, b := e.postRaw(suLogin, map[string]any{"email": "admin@contoh.id", "password": "salah"})
	if code != 400 || a["message"] != b["message"] || a["message"] != "Email atau password salah." {
		t.Fatalf("pesan gagal: %v / %v", a, b)
	}
	if b["data"].(map[string]any)["remainingAttempts"] != float64(4) {
		t.Fatalf("sisa percobaan: %v", b)
	}
	if code, _, _ := e.postRaw(suLogin, map[string]any{"email": "admin@contoh.id", "password": strings.Repeat("x", auth.MaxPasswordBytes+1)}); code != 400 {
		t.Fatalf("password raksasa: %d", code)
	}
	for range 3 { // bersama 2 kegagalan di atas = 5
		e.postRaw(suLogin, map[string]any{"email": "admin@contoh.id", "password": "salah"})
	}
	code, h, out := e.postRaw(suLogin, map[string]any{"email": "admin@contoh.id", "password": "kancil12345"})
	if code != 429 || h.Get("Retry-After") == "" || out["data"].(map[string]any)["retryAfter"] == nil {
		t.Fatalf("rate limit: %d %v %v", code, h, out)
	}
	// Kunci lain (email berbeda) tidak ikut dibatasi.
	if code, _, _ := e.postRaw(suLogin, map[string]any{"email": "siapa@contoh.id", "password": "x"}); code != 400 {
		t.Fatalf("email lain: %d", code)
	}

	for _, path := range []string{"/api/collections/tidakada/auth-with-password", "/api/collections/_logs/auth-with-password"} {
		if code, _, _ := e.postRaw(path, map[string]any{"email": "a@b.co", "password": "x"}); code != 404 {
			t.Fatalf("%s: %d", path, code)
		}
	}
}

func TestLoginLimiterResetOnSuccess(t *testing.T) {
	e := newEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	for range 4 {
		e.postRaw(suLogin, map[string]any{"email": "admin@contoh.id", "password": "salah"})
	}
	if code, _, _ := e.postRaw(suLogin, map[string]any{"email": "admin@contoh.id", "password": "kancil12345"}); code != 200 {
		t.Fatalf("login: %d", code)
	}
	_, _, out := e.postRaw(suLogin, map[string]any{"email": "admin@contoh.id", "password": "salah"})
	if out["data"].(map[string]any)["remainingAttempts"] != float64(4) {
		t.Fatalf("hitungan tidak direset: %v", out)
	}
}

func TestUsersLoginAndRehash(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	ctx := context.Background()
	// Hash dengan parameter lama (t=1): login tetap bisa, lalu hash diperbarui.
	old := "$argon2id$v=19$m=19456,t=1,p=1$c2FsdHNhbHRzYWx0c2FsdA$"
	key := mustOldHash(t, "rahasia123")
	if _, err := e.pool.Exec(ctx, `INSERT INTO users (email, password_hash, name) VALUES ('rani@contoh.id', $1, 'Rani')`, old+key); err != nil {
		t.Fatal(err)
	}
	code, _, out := e.postRaw("/api/collections/users/auth-with-password", map[string]any{"identity": "rani@contoh.id", "password": "rahasia123"})
	if code != 200 {
		t.Fatalf("login users: %d %v", code, out)
	}
	rec := out["record"].(map[string]any)
	if rec["name"] != "Rani" || out["collection"] != "users" {
		t.Fatalf("record: %v", rec)
	}
	if _, ok := rec["password_hash"]; ok {
		t.Fatal("password_hash bocor")
	}
	var hash string
	_ = e.pool.QueryRow(ctx, `SELECT password_hash FROM users`).Scan(&hash)
	if auth.NeedsRehash(hash) || hash == old+key {
		t.Fatalf("hash tidak diperbarui: %s", hash)
	}
	if ok, _ := auth.VerifyPassword("rahasia123", hash); !ok {
		t.Fatal("hash baru tidak cocok")
	}
	if code, _, _ := e.postRaw("/api/collections/posts/auth-with-password", map[string]any{"identity": "rani@contoh.id", "password": "x"}); code != 404 {
		t.Fatalf("collection base: %d", code)
	}
}
