package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/auth"
)

// fakeProvider server OAuth2 tiruan: code → profil, dan memeriksa PKCE.
type fakeProvider struct {
	srv        *httptest.Server
	mu         sync.Mutex
	challenges map[string]string // code → code_challenge yang diharapkan
	profiles   map[string]map[string]any
	emails     map[string][]map[string]any
}

func newFakeProvider(t *testing.T) *fakeProvider {
	f := &fakeProvider{challenges: map[string]string{}, profiles: map[string]map[string]any{}, emails: map[string][]map[string]any{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		code := r.PostForm.Get("code")
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		f.mu.Lock()
		want, ok := f.challenges[code]
		f.mu.Unlock()
		if !ok || want != base64.RawURLEncoding.EncodeToString(sum[:]) || r.PostForm.Get("client_secret") != "rahasia" {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-" + code, "token_type": "bearer"})
	})
	mux.HandleFunc("GET /profile", func(w http.ResponseWriter, r *http.Request) {
		code := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer at-")
		_ = json.NewEncoder(w).Encode(f.profiles[code])
	})
	mux.HandleFunc("GET /emails", func(w http.ResponseWriter, r *http.Request) {
		code := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer at-")
		_ = json.NewEncoder(w).Encode(f.emails[code])
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func configureOAuth(e *testEnv, f *fakeProvider) {
	e.t.Helper()
	c := auth.OAuthClient{Enabled: true, ClientID: "cid", ClientSecret: "rahasia",
		AuthURL: f.srv.URL + "/authorize", TokenURL: f.srv.URL + "/token", ProfileURL: f.srv.URL + "/profile", EmailsURL: f.srv.URL + "/emails"}
	if err := auth.SaveOAuthClients(context.Background(), e.pool, map[string]auth.OAuthClient{"google": c, "github": c}); err != nil {
		e.t.Fatal(err)
	}
}

var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (e *testEnv) location(path string) *url.URL {
	e.t.Helper()
	resp, err := noRedirect.Get(e.srv.URL + path)
	if err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		e.t.Fatalf("%s: status %d", path, resp.StatusCode)
	}
	u, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

// oauthFlow menjalankan alur sampai redirect kembali ke aplikasi; profil disiapkan lewat setup.
func (e *testEnv) oauthFlow(f *fakeProvider, collection, provider, redirect, code string) *url.URL {
	e.t.Helper()
	authURL := e.location("/api/collections/" + collection + "/auth-with-oauth2/" + provider + "?redirect=" + url.QueryEscape(redirect))
	q := authURL.Query()
	if !strings.HasPrefix(authURL.String(), f.srv.URL+"/authorize") || q.Get("client_id") != "cid" || q.Get("code_challenge_method") != "S256" ||
		q.Get("redirect_uri") != e.srv.URL+"/api/oauth2-redirect" {
		e.t.Fatalf("authorize URL: %s", authURL)
	}
	f.mu.Lock()
	f.challenges[code] = q.Get("code_challenge")
	f.mu.Unlock()
	return e.location("/api/oauth2-redirect?code=" + code + "&state=" + url.QueryEscape(q.Get("state")))
}

func TestOAuthSuperuser(t *testing.T) {
	e := newJWTEnv(t)
	f := newFakeProvider(t)
	configureOAuth(e, f)
	suID := seedSuperuser(e, "admin@contoh.id", "kancil12345")

	if code, out := e.anon("GET", "/api/collections/_superusers/auth-methods", nil); code != 200 || out["oauth2"].([]any)[0].(map[string]any)["configured"] != true {
		t.Fatalf("auth-methods: %d %v", code, out)
	}

	f.profiles["ok"] = map[string]any{"sub": "g1", "email": "Admin@contoh.id", "email_verified": true}
	back := e.oauthFlow(f, "_superusers", "google", "/_/login?x=1", "ok")
	oc := back.Query().Get("oauth_code")
	if back.Path != "/_/login" || back.Query().Get("x") != "1" || oc == "" {
		t.Fatalf("redirect kembali: %s", back)
	}
	code, _, out := e.postRaw("/api/collections/_superusers/auth-with-oauth2-code", map[string]any{"code": oc})
	if code != 200 || out["record"].(map[string]any)["id"] != suID || out["collection"] != "_superusers" {
		t.Fatalf("tukar kode: %d %v", code, out)
	}
	if code, _ := e.send("GET", "/api/admin/collections", nil, bearer(out["token"].(string))); code != 200 {
		t.Fatalf("token OAuth harus berlaku untuk admin: %d", code)
	}
	if code, _, _ := e.postRaw("/api/collections/_superusers/auth-with-oauth2-code", map[string]any{"code": oc}); code != 400 {
		t.Fatalf("kode dipakai dua kali: %d", code)
	}

	// Email tidak cocok dengan superuser mana pun: tidak pernah dibuat otomatis.
	f.profiles["asing"] = map[string]any{"sub": "g2", "email": "rani.dev@contoh.id", "email_verified": true}
	if back := e.oauthFlow(f, "_superusers", "google", "/_/login", "asing"); back.Query().Get("error") != auth.OAuthNotLinked {
		t.Fatalf("bukan superuser: %s", back)
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _superusers`).Scan(&n)
	if n != 1 {
		t.Fatalf("superuser bertambah: %d", n)
	}
	f.profiles["unverified"] = map[string]any{"sub": "g3", "email": "admin@contoh.id", "email_verified": false}
	if back := e.oauthFlow(f, "_superusers", "google", "/_/login", "unverified"); back.Query().Get("error") != auth.OAuthEmailUnverified {
		t.Fatalf("email belum terverifikasi: %s", back)
	}
}

func TestOAuthErrorsAndState(t *testing.T) {
	e := newJWTEnv(t)
	f := newFakeProvider(t)

	// Belum dikonfigurasi: kembali dengan error.
	if back := e.location("/api/collections/_superusers/auth-with-oauth2/google?redirect=/_/login"); back.Path != "/_/login" || back.Query().Get("error") != auth.OAuthNotConfigured {
		t.Fatalf("belum dikonfigurasi: %s", back)
	}
	configureOAuth(e, f)
	// Open redirect ditolak.
	authURL := e.location("/api/collections/_superusers/auth-with-oauth2/google?redirect=" + url.QueryEscape("//jahat.example/x"))
	state := authURL.Query().Get("state")
	// Pengguna menekan "batal" di provider.
	back := e.location("/api/oauth2-redirect?error=access_denied&state=" + url.QueryEscape(state))
	if back.Path != "/" || back.Host != "" || back.Query().Get("error") != auth.OAuthAccessDenied {
		t.Fatalf("batal: %s", back)
	}
	// State sekali pakai.
	if back := e.location("/api/oauth2-redirect?code=x&state=" + url.QueryEscape(state)); back.Query().Get("error") != auth.OAuthStateMismatch {
		t.Fatalf("state dipakai ulang: %s", back)
	}
	if back := e.location("/api/oauth2-redirect?code=x&state=palsu"); back.Query().Get("error") != auth.OAuthStateMismatch {
		t.Fatalf("state palsu: %s", back)
	}
	// Code ditolak provider (PKCE tidak cocok).
	authURL = e.location("/api/collections/_superusers/auth-with-oauth2/google?redirect=/_/login")
	f.challenges["c1"] = "bukan-challenge-yang-benar"
	if back := e.location("/api/oauth2-redirect?code=c1&state=" + url.QueryEscape(authURL.Query().Get("state"))); back.Query().Get("error") != auth.OAuthProviderError {
		t.Fatalf("pkce: %s", back)
	}
	if code, _ := e.anon("GET", "/api/collections/_superusers/auth-with-oauth2/facebook", nil); code != 404 {
		t.Fatalf("provider tak dikenal: %d", code)
	}
}

func TestOAuthUsersGitHub(t *testing.T) {
	e := newJWTEnv(t)
	f := newFakeProvider(t)
	configureOAuth(e, f)
	openUsersSignup(e)
	f.profiles["gh"] = map[string]any{"id": 42, "login": "rani", "name": "Rani Dev"}
	f.emails["gh"] = []map[string]any{{"email": "lain@contoh.id", "primary": false, "verified": true}, {"email": "rani.dev@contoh.id", "primary": true, "verified": true}}

	back := e.oauthFlow(f, "users", "github", "/app", "gh")
	code, _, out := e.postRaw("/api/collections/users/auth-with-oauth2-code", map[string]any{"code": back.Query().Get("oauth_code")})
	rec, _ := out["record"].(map[string]any)
	if code != 200 || rec["email"] != "rani.dev@contoh.id" || rec["verified"] != true || rec["name"] != "Rani Dev" {
		t.Fatalf("user baru: %d %v", code, out)
	}
	// Login kedua memakai akun yang sama.
	f.profiles["gh2"], f.emails["gh2"] = f.profiles["gh"], f.emails["gh"]
	back = e.oauthFlow(f, "users", "github", "/app", "gh2")
	_, _, out2 := e.postRaw("/api/collections/users/auth-with-oauth2-code", map[string]any{"code": back.Query().Get("oauth_code")})
	if out2["record"].(map[string]any)["id"] != rec["id"] {
		t.Fatalf("akun ganda: %v vs %v", out2["record"], rec)
	}
	// Kode collection users tidak bisa ditukar di _superusers.
	f.profiles["gh4"], f.emails["gh4"] = f.profiles["gh"], f.emails["gh"]
	back = e.oauthFlow(f, "users", "github", "/app", "gh4")
	if code, _, _ := e.postRaw("/api/collections/_superusers/auth-with-oauth2-code", map[string]any{"code": back.Query().Get("oauth_code")}); code != 400 {
		t.Fatalf("kode lintas collection: %d", code)
	}
}

func TestOAuthSettingsAdmin(t *testing.T) {
	e := newJWTEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	su := bearer(login(e, "admin@contoh.id", "kancil12345")["token"].(string))
	if code, out := e.send("PATCH", "/api/admin/settings/oauth2", map[string]any{"google": map[string]any{"enabled": true, "clientId": "cid"}}, su); code != 400 {
		t.Fatalf("aktif tanpa secret: %d %v", code, out)
	}
	code, out := e.send("PATCH", "/api/admin/settings/oauth2", map[string]any{"google": map[string]any{"enabled": true, "clientId": "cid", "clientSecret": "s3cr3t"}}, su)
	if code != 200 || strings.Contains(toJSON(out), "s3cr3t") || out["redirectUrl"] != e.srv.URL+"/api/oauth2-redirect" {
		t.Fatalf("simpan: %d %v", code, out)
	}
	// Secret kosong = tetap.
	e.send("PATCH", "/api/admin/settings/oauth2", map[string]any{"google": map[string]any{"clientId": "cid2", "clientSecret": ""}}, su)
	clients, _ := auth.LoadOAuthClients(context.Background(), e.pool)
	if clients["google"].ClientSecret != "s3cr3t" || clients["google"].ClientID != "cid2" {
		t.Fatalf("setelan: %+v", clients["google"])
	}
	_, out = e.send("GET", "/api/admin/settings/oauth2", nil, su)
	if strings.Contains(toJSON(out), "s3cr3t") || out["providers"].([]any)[0].(map[string]any)["hasSecret"] != true {
		t.Fatalf("GET: %v", out)
	}
	if code, _ := e.send("PATCH", "/api/admin/settings/oauth2", map[string]any{"facebook": map[string]any{}}, su); code != 400 {
		t.Fatalf("provider tak dikenal: %d", code)
	}
	if code, _ := e.send("GET", "/api/admin/settings/oauth2", nil, nil); code != 401 {
		t.Fatalf("tanpa sesi: %d", code)
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
