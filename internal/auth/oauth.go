package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// OAuthStateTTL lama state login OAuth2 berlaku (pengguna sedang di halaman provider).
const OAuthStateTTL = 10 * time.Minute

// OAuthCodeTTL lama kode sekali pakai hasil callback berlaku.
const OAuthCodeTTL = 60 * time.Second

// Kode error OAuth2 (dikirim balik lewat ?error= ke aplikasi).
const (
	OAuthAccessDenied    = "access_denied"
	OAuthStateMismatch   = "state_mismatch"
	OAuthNotConfigured   = "not_configured"
	OAuthNotLinked       = "not_linked"
	OAuthEmailUnverified = "email_unverified"
	OAuthProviderError   = "provider_error"
	// OAuthSignupClosed akun belum ada dan rule create collection tidak mengizinkan pendaftaran
	// anonim: login OAuth2 tidak boleh melewati rule yang berlaku untuk pendaftaran biasa.
	OAuthSignupClosed = "signup_closed"
)

// OAuthError kegagalan login OAuth2 dengan kode yang bisa ditampilkan aplikasi.
type OAuthError struct {
	Code    string
	Message string
	Cause   error
}

func (e *OAuthError) Error() string { return e.Message }
func (e *OAuthError) Unwrap() error { return e.Cause }

// OAuthProvider endpoint dan cara membaca profil satu provider.
type OAuthProvider struct {
	Name, Label                   string
	AuthURL, TokenURL, ProfileURL string
	// EmailsURL (GitHub) daftar email akun, untuk email utama yang terverifikasi.
	EmailsURL string
	Scopes    []string
}

// OAuthProviders provider bawaan.
var OAuthProviders = map[string]OAuthProvider{
	"google": {
		Name: "google", Label: "Google",
		AuthURL:    "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL:   "https://oauth2.googleapis.com/token",
		ProfileURL: "https://openidconnect.googleapis.com/v1/userinfo",
		Scopes:     []string{"openid", "email", "profile"},
	},
	"github": {
		Name: "github", Label: "GitHub",
		AuthURL:    "https://github.com/login/oauth/authorize",
		TokenURL:   "https://github.com/login/oauth/access_token",
		ProfileURL: "https://api.github.com/user",
		EmailsURL:  "https://api.github.com/user/emails",
		Scopes:     []string{"read:user", "user:email"},
	},
}

// OAuthProviderNames urutan tampilan provider.
var OAuthProviderNames = []string{"google", "github"}

// OAuthClient kredensial aplikasi di satu provider (dari _settings "oauth2").
type OAuthClient struct {
	Enabled      bool   `json:"enabled"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	// URL pengganti (opsional): mis. GitHub Enterprise, atau server tiruan di test.
	AuthURL    string `json:"authUrl,omitempty"`
	TokenURL   string `json:"tokenUrl,omitempty"`
	ProfileURL string `json:"profileUrl,omitempty"`
	EmailsURL  string `json:"emailsUrl,omitempty"`
}

// Configured: aktif dan lengkap.
func (c OAuthClient) Configured() bool { return c.Enabled && c.ClientID != "" && c.ClientSecret != "" }

// OAuthSettingKey kunci _settings berisi map provider → OAuthClient.
const OAuthSettingKey = "oauth2"

// LoadOAuthClients membaca setelan provider. Belum ada = semua tidak aktif.
func LoadOAuthClients(ctx context.Context, db DB) (map[string]OAuthClient, error) {
	out := map[string]OAuthClient{}
	var raw []byte
	err := db.QueryRow(ctx, `SELECT value FROM _settings WHERE key = $1`, OAuthSettingKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("auth: setelan oauth2 rusak: %w", err)
	}
	return out, nil
}

// SaveOAuthClients menyimpan setelan provider.
func SaveOAuthClients(ctx context.Context, db DB, clients map[string]OAuthClient) error {
	raw, err := json.Marshal(clients)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `INSERT INTO _settings (key, value, updated_at) VALUES ($1, $2, now())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, OAuthSettingKey, raw)
	return err
}

// endpoints provider dengan URL pengganti dari setelan.
func (p OAuthProvider) with(c OAuthClient) OAuthProvider {
	if c.AuthURL != "" {
		p.AuthURL = c.AuthURL
	}
	if c.TokenURL != "" {
		p.TokenURL = c.TokenURL
	}
	if c.ProfileURL != "" {
		p.ProfileURL = c.ProfileURL
	}
	if c.EmailsURL != "" {
		p.EmailsURL = c.EmailsURL
	}
	return p
}

func randomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// OAuthStart membuat state + PKCE verifier di _oauth_states dan mengembalikan URL otorisasi
// provider. redirectURI = URL callback server ini (harus terdaftar di console provider).
func OAuthStart(ctx context.Context, db DB, p OAuthProvider, c OAuthClient, collection, redirectURI, redirectTo string, now time.Time) (string, error) {
	p = p.with(c)
	state, verifier := randomString(24), randomString(48)
	if _, err := db.Exec(ctx, `INSERT INTO _oauth_states (provider, state, code_verifier, redirect_to, collection, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)`, p.Name, state, verifier, redirectTo, collection, now.Add(OAuthStateTTL)); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {c.ClientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {strings.Join(p.Scopes, " ")},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
	if p.Name == "google" {
		q.Set("prompt", "select_account")
	}
	sep := "?"
	if strings.Contains(p.AuthURL, "?") {
		sep = "&"
	}
	return p.AuthURL + sep + q.Encode(), nil
}

// OAuthState baris _oauth_states yang sudah dipakai callback.
type OAuthState struct {
	Provider, Verifier, RedirectTo, Collection string
}

// ConsumeOAuthState mengambil dan menghapus state (sekali pakai). Tidak ada / kedaluwarsa →
// OAuthError state_mismatch.
func ConsumeOAuthState(ctx context.Context, db DB, state string, now time.Time) (*OAuthState, error) {
	st := &OAuthState{}
	var expires time.Time
	err := db.QueryRow(ctx, `DELETE FROM _oauth_states WHERE state = $1
		RETURNING provider, code_verifier, redirect_to, collection, expires_at`, state).
		Scan(&st.Provider, &st.Verifier, &st.RedirectTo, &st.Collection, &expires)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !now.Before(expires)) {
		return st, &OAuthError{Code: OAuthStateMismatch, Message: "Sesi login kedaluwarsa atau tidak cocok (state). Silakan ulangi."}
	}
	if err != nil {
		return nil, err
	}
	return st, nil
}

// OAuthProfile identitas dari provider.
type OAuthProfile struct {
	ID, Email, Name string
	Verified        bool
}

// OAuthExchange menukar code dengan access token provider lalu membaca profilnya.
func OAuthExchange(ctx context.Context, hc *http.Client, p OAuthProvider, c OAuthClient, code, verifier, redirectURI string) (*OAuthProfile, error) {
	p = p.with(c)
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {c.ClientID},
		"client_secret": {c.ClientSecret},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, providerErr("permintaan token tidak valid", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	var tok struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := doJSON(hc, req, &tok); err != nil {
		return nil, providerErr("gagal menukar code", err)
	}
	if tok.AccessToken == "" {
		return nil, providerErr("gagal menukar code", fmt.Errorf("%s: %s", tok.Error, tok.Description))
	}
	switch p.Name {
	case "github":
		return githubProfile(ctx, hc, p, tok.AccessToken)
	default:
		return oidcProfile(ctx, hc, p, tok.AccessToken)
	}
}

func oidcProfile(ctx context.Context, hc *http.Client, p OAuthProvider, token string) (*OAuthProfile, error) {
	var u struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified any    `json:"email_verified"` // bool, kadang string "true"
		Name          string `json:"name"`
	}
	if err := getJSON(ctx, hc, p.ProfileURL, token, &u); err != nil {
		return nil, providerErr("gagal membaca profil", err)
	}
	verified := u.EmailVerified == true || u.EmailVerified == "true"
	return &OAuthProfile{ID: u.Sub, Email: u.Email, Name: u.Name, Verified: verified}, nil
}

func githubProfile(ctx context.Context, hc *http.Client, p OAuthProvider, token string) (*OAuthProfile, error) {
	var u struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	if err := getJSON(ctx, hc, p.ProfileURL, token, &u); err != nil {
		return nil, providerErr("gagal membaca profil", err)
	}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := getJSON(ctx, hc, p.EmailsURL, token, &emails); err != nil {
		return nil, providerErr("gagal membaca email", err)
	}
	prof := &OAuthProfile{ID: strconv.FormatInt(u.ID, 10), Name: firstNonEmpty(u.Name, u.Login)}
	for _, e := range emails {
		if e.Primary {
			prof.Email, prof.Verified = e.Email, e.Verified
		}
	}
	return prof, nil
}

func getJSON(ctx context.Context, hc *http.Client, u, token string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	return doJSON(hc, req, dst)
}

func doJSON(hc *http.Client, req *http.Request, dst any) error {
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.Unmarshal(body, dst)
}

func providerErr(msg string, err error) error {
	return &OAuthError{Code: OAuthProviderError, Message: "Provider OAuth2 bermasalah: " + msg + ".", Cause: err}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// NewOAuthCode menyimpan kode sekali pakai untuk record yang berhasil login lewat OAuth2.
func NewOAuthCode(ctx context.Context, db DB, collection, recordID string, now time.Time) (string, error) {
	code := "oc_" + randomString(24)
	_, err := db.Exec(ctx, `INSERT INTO _auth_tokens (collection, record_id, type, token_hash, expires_at)
		VALUES ($1, $2, 'oauth_code', $3, $4)`, collection, recordID, HashToken(code), now.Add(OAuthCodeTTL))
	return code, err
}

// ConsumeOAuthCode menandai kode terpakai dan mengembalikan pemiliknya. Hanya berhasil sekali.
func ConsumeOAuthCode(ctx context.Context, db DB, collection, code string, now time.Time) (string, error) {
	var recordID string
	err := db.QueryRow(ctx, `UPDATE _auth_tokens SET used_at = $3
		WHERE type = 'oauth_code' AND token_hash = $1 AND collection = $2 AND used_at IS NULL AND expires_at > $3
		RETURNING record_id::text`, HashToken(code), collection, now).Scan(&recordID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrSessionNotFound
	}
	return recordID, err
}
