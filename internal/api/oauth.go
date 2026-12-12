package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/filter"
	"github.com/Ramdhannp/kancilbase/internal/mailer"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/rules"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

const oauthCallbackPath = "/api/oauth2-redirect"

func (s *Server) httpClient() *http.Client {
	if s.HTTPClient != nil {
		return s.HTTPClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (s *Server) oauthRedirectURI(r *http.Request) string { return s.baseURL(r) + oauthCallbackPath }

// safeRedirect hanya menerima path relatif di server ini (mencegah open redirect).
func safeRedirect(v string) string {
	if !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") || strings.ContainsAny(v, "\\\r\n") {
		return "/"
	}
	return v
}

// withQuery menambahkan parameter ke path tujuan.
func withQuery(target string, params url.Values) string {
	u, err := url.Parse(target)
	if err != nil {
		return "/?" + params.Encode()
	}
	q := u.Query()
	for k, v := range params {
		q[k] = v
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func collectionName(c *schema.Collection) string {
	if c == nil {
		return auth.SuperusersCollection
	}
	return c.Name
}

// GET /api/collections/{collection}/auth-methods → { password, oauth2: [{ name, label, configured }], emailEnabled, signupOpen }
// (signupOpen hanya untuk collection auth, bukan _superusers).
// Hanya status; client ID/secret tidak pernah dikirim.
func (s *Server) authMethods(w http.ResponseWriter, r *http.Request) {
	c, ok := s.authCollection(w, r)
	if !ok {
		return
	}
	clients, err := auth.LoadOAuthClients(r.Context(), s.Pool)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	providers := []map[string]any{}
	for _, name := range auth.OAuthProviderNames {
		p := auth.OAuthProviders[name]
		providers = append(providers, map[string]any{"name": name, "label": p.Label, "configured": clients[name].Configured()})
	}
	// emailEnabled: email verifikasi/reset bisa dikirim (SMTP, pengirim, dan app.url sudah diisi).
	st, err := mailer.Load(r.Context(), s.Pool)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	out := map[string]any{"password": true, "oauth2": providers, "emailEnabled": st.Configured()}
	if c != nil {
		// signupOpen: pengunjung anonim boleh membuat akun (rule create mengizinkan tanpa login).
		// Rule bersyarat dihitung terbuka karena putusannya baru jatuh saat isian dikirim.
		out["signupOpen"] = s.anonymousCanCreate(r, c)
	}
	writeJSON(w, http.StatusOK, out)
}

// anonymousCanCreate: rule create collection ini tidak menolak pemanggil anonim di muka.
func (s *Server) anonymousCanCreate(r *http.Request, c *schema.Collection) bool {
	var args filter.Args
	ctx := filter.Context{Now: time.Now()}
	res := s.rules().Compile(c, c.Rules.Create, records.Alias, s.resolver(r.Context()), rules.Request{Ctx: ctx}, &args)
	return res.Verdict == rules.Allow || res.Verdict == rules.Conditional
}

// GET /api/collections/{collection}/auth-with-oauth2/{provider}?redirect=/path
//
// Dibuka langsung oleh browser. Membuat state + PKCE di _oauth_states lalu 302 ke halaman login
// provider. Setelah itu provider memanggil /api/oauth2-redirect (instance mana pun), yang
// mengarahkan kembali ke redirect dengan ?oauth_code=… (tukar lewat auth-with-oauth2-code) atau
// ?error=<kode>.
func (s *Server) oauthStart(w http.ResponseWriter, r *http.Request) {
	c, ok := s.authCollection(w, r)
	if !ok {
		return
	}
	p, known := auth.OAuthProviders[r.PathValue("provider")]
	if !known {
		writeError(w, http.StatusNotFound, "Provider OAuth2 tidak dikenal.", nil)
		return
	}
	target := safeRedirect(r.URL.Query().Get("redirect"))
	clients, err := auth.LoadOAuthClients(r.Context(), s.Pool)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	client := clients[p.Name]
	if !client.Configured() {
		http.Redirect(w, r, withQuery(target, url.Values{"error": {auth.OAuthNotConfigured}, "provider": {p.Name}}), http.StatusFound)
		return
	}
	authURL, err := auth.OAuthStart(r.Context(), s.Pool, p, client, collectionName(c), s.oauthRedirectURI(r), target, time.Now())
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, authURL, http.StatusFound)
}

// GET /api/oauth2-redirect?code=&state=  (dipanggil provider)
func (s *Server) oauthCallback(w http.ResponseWriter, r *http.Request) {
	ctx, now, q := r.Context(), time.Now(), r.URL.Query()
	w.Header().Set("Cache-Control", "no-store")
	fail := func(target, code, provider string) {
		params := url.Values{"error": {code}}
		if provider != "" {
			params.Set("provider", provider)
		}
		http.Redirect(w, r, withQuery(target, params), http.StatusFound)
	}
	st, err := auth.ConsumeOAuthState(ctx, s.Pool, q.Get("state"), now)
	if err != nil {
		var oe *auth.OAuthError
		if errors.As(err, &oe) {
			fail("/", oe.Code, "")
			return
		}
		s.handleError(w, r, err)
		return
	}
	target := safeRedirect(st.RedirectTo)
	if e := q.Get("error"); e != "" || q.Get("code") == "" {
		fail(target, auth.OAuthAccessDenied, st.Provider)
		return
	}
	clients, err := auth.LoadOAuthClients(ctx, s.Pool)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	client := clients[st.Provider]
	if !client.Configured() {
		fail(target, auth.OAuthNotConfigured, st.Provider)
		return
	}
	prof, err := auth.OAuthExchange(ctx, s.httpClient(), auth.OAuthProviders[st.Provider], client, q.Get("code"), st.Verifier, s.oauthRedirectURI(r))
	if err == nil {
		var id string
		if id, err = s.oauthAccount(r, st.Collection, prof); err == nil {
			var code string
			if code, err = auth.NewOAuthCode(ctx, s.Pool, st.Collection, id, now); err == nil {
				http.Redirect(w, r, withQuery(target, url.Values{"oauth_code": {code}, "provider": {st.Provider}}), http.StatusFound)
				return
			}
		}
	}
	var oe *auth.OAuthError
	if errors.As(err, &oe) {
		if oe.Code == auth.OAuthProviderError {
			s.logger().Warn("login OAuth2 gagal", "provider", st.Provider, "err", oe.Cause)
		}
		fail(target, oe.Code, st.Provider)
		return
	}
	s.logger().Error("login OAuth2 gagal", "provider", st.Provider, "err", err)
	fail(target, auth.OAuthProviderError, st.Provider)
}

// oauthAccount record yang dipakai untuk profil provider. Email harus terverifikasi di provider.
//   - _superusers: hanya superuser yang sudah ada dengan email itu; tidak pernah dibuat otomatis.
//   - collection auth: pengguna dengan email itu, atau dibuat baru bila rule create mengizinkan
//     pendaftaran anonim (sama seperti POST records); bila tidak, signup_closed.
//
// Akun lama yang belum terverifikasi tidak dipercaya begitu saja: pemegang password lamanya bisa
// saja orang yang mendaftar lebih dulu dengan email korban. Saat tertaut ke login OAuth2, password
// lamanya diganti acak, sesi dan tokennya dicabut, baru ditandai terverifikasi.
func (s *Server) oauthAccount(r *http.Request, collection string, prof *auth.OAuthProfile) (string, error) {
	ctx := r.Context()
	email := strings.ToLower(strings.TrimSpace(prof.Email))
	if email == "" || !prof.Verified {
		return "", &auth.OAuthError{Code: auth.OAuthEmailUnverified, Message: "Email akun provider belum terverifikasi."}
	}
	notLinked := &auth.OAuthError{Code: auth.OAuthNotLinked, Message: "Akun " + email + " belum terdaftar."}
	if collection == auth.SuperusersCollection {
		acc, err := s.findAccount(ctx, nil, email)
		if err != nil {
			return "", err
		}
		if acc == nil {
			return "", notLinked
		}
		return acc.id, nil
	}
	c, err := s.Collections.Lookup(ctx, collection)
	if err != nil || c.Type != schema.TypeAuth {
		return "", notLinked
	}
	acc, err := s.findAccount(ctx, c, email)
	if err != nil {
		return "", err
	}
	if acc != nil {
		return acc.id, s.adoptOAuthAccount(ctx, c, acc.id)
	}
	pw := "oauth-" + auth.RandomToken()
	body := map[string]any{"email": email, "password": pw, "passwordConfirm": pw}
	if _, has := c.Field("name"); has && prof.Name != "" {
		body["name"] = prof.Name
	}
	closed := &auth.OAuthError{Code: auth.OAuthSignupClosed, Message: "Pendaftaran akun baru ditutup. Minta admin membuatkan akun."}
	var args filter.Args
	res := s.rule(r, c, c.Rules.Create, body, &args)
	if res.Verdict == rules.NeedsLogin || res.Verdict == rules.Deny {
		return "", closed
	}
	rec, err := s.Records.Create(s.hookCtx(r), c, body, false, records.Cond{SQL: res.SQL, Args: args.Values})
	var fe records.FieldErrors
	switch {
	case errors.Is(err, records.ErrForbidden), errors.As(err, &fe) && fe["email"] == "":
		// Ditolak rule bersyarat, atau ada isian wajib lain yang tidak bisa diisi dari profil.
		return "", closed
	case err != nil:
		// Balapan dua callback untuk email yang sama: pakai yang sudah dibuat.
		if acc, ferr := s.findAccount(ctx, c, email); ferr == nil && acc != nil {
			return acc.id, nil
		}
		return "", err
	}
	id, _ := rec["id"].(string)
	// Email sudah dibuktikan provider; verified tidak bisa diisi pemanggil biasa, jadi ditandai langsung.
	_, err = s.Pool.Exec(ctx, `UPDATE `+schema.Ident(c.Name)+` SET verified = true WHERE id::text = $1`, id)
	return id, err
}

// adoptOAuthAccount menandai akun yang sudah ada sebagai terverifikasi. Untuk akun yang belum
// terverifikasi, kredensial lamanya dihapus lebih dulu (lihat oauthAccount).
func (s *Server) adoptOAuthAccount(ctx context.Context, c *schema.Collection, id string) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var verified bool
		if err := tx.QueryRow(ctx, `SELECT verified FROM `+schema.Ident(c.Name)+` WHERE id::text = $1 FOR UPDATE`, id).Scan(&verified); err != nil {
			return err
		}
		if verified {
			return nil
		}
		hash, err := auth.HashPassword("oauth-" + auth.RandomToken())
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE `+schema.Ident(c.Name)+` SET verified = true, password_hash = $2, updated_at = now() WHERE id::text = $1`, id, hash); err != nil {
			return err
		}
		now := time.Now()
		if _, err := auth.RevokeAll(ctx, tx, c.Name, id, "", auth.RevokePasswordChanged, now); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE _auth_tokens SET used_at = $3 WHERE collection = $1 AND record_id::text = $2 AND used_at IS NULL`, c.Name, id, now)
		return err
	})
}

// POST /api/collections/{collection}/auth-with-oauth2-code  { code }
// Menukar kode sekali pakai dari redirect OAuth2 dengan sesi (respons sama dengan login).
func (s *Server) oauthExchangeCode(w http.ResponseWriter, r *http.Request) {
	c, ok := s.authCollection(w, r)
	if !ok {
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	now := time.Now()
	id, err := auth.ConsumeOAuthCode(r.Context(), s.Pool, collectionName(c), body.Code, now)
	if errors.Is(err, auth.ErrSessionNotFound) || body.Code == "" {
		writeError(w, http.StatusBadRequest, "Kode login OAuth2 tidak valid atau sudah kedaluwarsa. Silakan ulangi.", map[string]any{"code": auth.OAuthStateMismatch})
		return
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	rec, err := s.accountRecord(r.Context(), c, id)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	resp, err := s.issueSession(r, collectionName(c), id, rec, now)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, resp)
}

// GET /api/admin/settings/oauth2 → { redirectUrl, providers: [{ name, label, enabled, clientId, hasSecret, configured }] }
func (s *Server) getOAuthSettings(w http.ResponseWriter, r *http.Request) {
	clients, err := auth.LoadOAuthClients(r.Context(), s.Pool)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	s.writeOAuthSettings(w, r, clients)
}

func (s *Server) writeOAuthSettings(w http.ResponseWriter, r *http.Request, clients map[string]auth.OAuthClient) {
	list := []map[string]any{}
	for _, name := range auth.OAuthProviderNames {
		c := clients[name]
		list = append(list, map[string]any{
			"name": name, "label": auth.OAuthProviders[name].Label, "enabled": c.Enabled, "clientId": c.ClientID,
			"hasSecret": c.ClientSecret != "", "configured": c.Configured(),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"redirectUrl": s.oauthRedirectURI(r), "providers": list})
}

// PATCH /api/admin/settings/oauth2  { google: { enabled, clientId, clientSecret }, … }
// clientSecret kosong/tidak dikirim = tetap yang lama.
func (s *Server) updateOAuthSettings(w http.ResponseWriter, r *http.Request) {
	var body map[string]struct {
		Enabled      *bool   `json:"enabled"`
		ClientID     *string `json:"clientId"`
		ClientSecret *string `json:"clientSecret"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	var out map[string]auth.OAuthClient
	err := pgx.BeginFunc(r.Context(), s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtext('kancil_oauth2_settings'))`); err != nil {
			return err
		}
		clients, err := auth.LoadOAuthClients(r.Context(), tx)
		if err != nil {
			return err
		}
		for name, patch := range body {
			if _, ok := auth.OAuthProviders[name]; !ok {
				return &schema.ValidationError{Field: name, Message: "Provider “" + name + "” tidak dikenal."}
			}
			c := clients[name]
			if patch.Enabled != nil {
				c.Enabled = *patch.Enabled
			}
			if patch.ClientID != nil {
				c.ClientID = strings.TrimSpace(*patch.ClientID)
			}
			if patch.ClientSecret != nil && *patch.ClientSecret != "" {
				c.ClientSecret = strings.TrimSpace(*patch.ClientSecret)
			}
			if c.Enabled && (c.ClientID == "" || c.ClientSecret == "") {
				return &schema.ValidationError{Field: name, Message: "Client ID dan secret wajib diisi sebelum provider diaktifkan."}
			}
			clients[name] = c
		}
		out = clients
		return auth.SaveOAuthClients(r.Context(), tx, clients)
	})
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	s.writeOAuthSettings(w, r, out)
}
