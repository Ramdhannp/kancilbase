package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// Pesan login gagal sengaja sama untuk email tidak terdaftar dan password salah, supaya
// keberadaan akun tidak bisa ditebak.
const msgBadCredentials = "Email atau password salah."

// jwtSecret secret penandatangan access token: Server.JWTSecret bila diisi, selain itu secret
// bersama di _settings (dibuat sekali, sama untuk semua instance).
func (s *Server) jwtSecret(ctx context.Context) ([]byte, error) {
	if len(s.JWTSecret) > 0 {
		return s.JWTSecret, nil
	}
	s.secretMu.Lock()
	defer s.secretMu.Unlock()
	if s.secret == nil {
		secret, err := auth.LoadOrCreateSecret(ctx, s.Pool)
		if err != nil {
			return nil, err
		}
		s.secret = secret
	}
	return s.secret, nil
}

func (s *Server) loginLimiter() *auth.LoginLimiter {
	s.initLimiters()
	return s.LoginLimiter
}

func (s *Server) ipLimiter() *auth.LoginLimiter {
	s.initLimiters()
	return s.IPLimiter
}

func (s *Server) initLimiters() {
	s.limiterOnce.Do(func() {
		if s.LoginLimiter == nil {
			s.LoginLimiter = &auth.LoginLimiter{}
		}
		if s.IPLimiter == nil {
			s.IPLimiter = &auth.LoginLimiter{Max: auth.IPMaxFails, Window: auth.IPWindow}
		}
	})
}

// tooManyAttempts 429 dengan Retry-After.
func tooManyAttempts(w http.ResponseWriter, retry int) {
	w.Header().Set("Retry-After", strconv.Itoa(retry))
	writeError(w, http.StatusTooManyRequests, "Terlalu banyak percobaan masuk. Coba lagi dalam "+strconv.Itoa(retry)+" detik.",
		map[string]any{"retryAfter": retry})
}

// authAccount akun yang cocok dengan identity: id, hash password, dan cara memperbarui hash.
type authAccount struct {
	id, hash string
	rehash   func(ctx context.Context, hash string) error
	record   func(ctx context.Context) (map[string]any, error)
}

// findAccount mencari akun berdasarkan email (tanpa membedakan huruf besar) di collection auth
// atau di _superusers. nil, nil = tidak ada.
func (s *Server) findAccount(ctx context.Context, c *schema.Collection, email string) (*authAccount, error) {
	table := auth.SuperusersCollection
	if c != nil {
		table = c.Name
	}
	acc := &authAccount{}
	err := s.Pool.QueryRow(ctx, `SELECT id::text, password_hash FROM `+schema.Ident(table)+` WHERE lower(email) = lower($1)`, email).
		Scan(&acc.id, &acc.hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	acc.rehash = func(ctx context.Context, hash string) error {
		_, err := s.Pool.Exec(ctx, `UPDATE `+schema.Ident(table)+` SET password_hash = $2 WHERE id = $1`, acc.id, hash)
		return err
	}
	acc.record = func(ctx context.Context) (map[string]any, error) { return s.accountRecord(ctx, c, acc.id) }
	return acc, nil
}

// accountRecord record pemilik sesi dalam bentuk yang aman dikirim ke klien (tanpa field hidden).
// c nil = _superusers.
func (s *Server) accountRecord(ctx context.Context, c *schema.Collection, id string) (map[string]any, error) {
	if c == nil {
		var email string
		var created, updated time.Time
		err := s.Pool.QueryRow(ctx, `SELECT email, created_at, updated_at FROM _superusers WHERE id::text = $1`, id).
			Scan(&email, &created, &updated)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, records.ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"id": id, "email": email, "created_at": created, "updated_at": updated}, nil
	}
	rec, err := s.Records.LoadAuth(ctx, c, id)
	if err != nil {
		return nil, err
	}
	return records.Snapshot(c, rec), nil
}

// authCollection collection auth dari path: "_superusers" (nil, true) atau collection bertipe
// auth. Lainnya 404.
func (s *Server) authCollection(w http.ResponseWriter, r *http.Request) (*schema.Collection, bool) {
	if r.PathValue("collection") == auth.SuperusersCollection {
		return nil, true
	}
	c, ok := s.collectionFor(w, r)
	if !ok {
		return nil, false
	}
	if c.Type != schema.TypeAuth {
		writeError(w, http.StatusNotFound, "Collection “"+c.Name+"” bukan collection auth.", nil)
		return nil, false
	}
	return c, true
}

// POST /api/collections/{collection}/auth-with-password  { identity | email, password }
//
// Membuat sesi baru dan mengembalikan access token (JWT, AccessTTL) + refresh token (RefreshTTL,
// dirotasi lewat auth-refresh). Login gagal dibatasi per instance: LoginMaxFails kali per
// LoginWindow per IP + collection + email, setelah itu 429 dengan Retry-After.
func (s *Server) authWithPassword(w http.ResponseWriter, r *http.Request) {
	c, ok := s.authCollection(w, r)
	if !ok {
		return
	}
	var body struct {
		Identity string `json:"identity"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	email := strings.TrimSpace(firstNonEmpty(body.Identity, body.Email))
	fields := map[string]any{}
	switch {
	case email == "":
		fields["email"] = map[string]string{"message": "Email wajib diisi."}
	case !auth.ValidEmail(email):
		fields["email"] = map[string]string{"message": "Format email tidak valid."}
	}
	if body.Password == "" {
		fields["password"] = map[string]string{"message": "Password wajib diisi."}
	}
	if len(fields) > 0 {
		writeError(w, http.StatusBadRequest, "Periksa kembali isian form.", fields)
		return
	}

	name := auth.SuperusersCollection
	if c != nil {
		name = c.Name
	}
	limiter, ipLimiter, now := s.loginLimiter(), s.ipLimiter(), time.Now()
	ip := clientIP(r)
	key := ip + "|" + name + "|" + strings.ToLower(email)
	if ok, retry := limiter.Allow(key, now); !ok {
		tooManyAttempts(w, retry)
		return
	}
	if ok, retry := ipLimiter.Allow(ip, now); !ok {
		tooManyAttempts(w, retry)
		return
	}

	acc, err := s.findAccount(r.Context(), c, email)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	valid := false
	if len(body.Password) <= auth.MaxPasswordBytes {
		if acc == nil {
			auth.VerifyDummy(body.Password)
		} else {
			valid, _ = auth.VerifyPassword(body.Password, acc.hash)
		}
	}
	if !valid {
		left := limiter.Fail(key, now)
		ipLimiter.Fail(ip, now)
		writeError(w, http.StatusBadRequest, msgBadCredentials, map[string]any{"remainingAttempts": left})
		return
	}
	limiter.Reset(key)
	if auth.NeedsRehash(acc.hash) {
		if hash, err := auth.HashPassword(body.Password); err == nil {
			if err := acc.rehash(r.Context(), hash); err != nil {
				s.logger().Warn("gagal memperbarui hash password", "collection", name, "err", err)
			}
		}
	}

	rec, err := acc.record(r.Context())
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	resp, err := s.issueSession(r, name, acc.id, rec, now)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, resp)
}

// authResponse bentuk respons login/refresh (dipakai admin UI dan SDK).
type authResponse struct {
	Token            string         `json:"token"`
	RefreshToken     string         `json:"refreshToken"`
	Collection       string         `json:"collection"`
	Record           map[string]any `json:"record"`
	ExpiresAt        time.Time      `json:"expiresAt"`
	RefreshExpiresAt time.Time      `json:"refreshExpiresAt"`
	RefreshedAt      *time.Time     `json:"refreshedAt,omitempty"`
}

// issueSession membuat sesi baru beserta access token-nya.
func (s *Server) issueSession(r *http.Request, collection, id string, rec map[string]any, now time.Time) (*authResponse, error) {
	sess, refresh, err := auth.CreateSession(r.Context(), s.Pool, collection, id, r.UserAgent(), clientIP(r), now)
	if err != nil {
		return nil, err
	}
	setLogActor(r, collection, id) // log request: pelaku login adalah akun yang baru masuk
	return s.tokenResponse(r.Context(), sess, refresh, rec, now)
}

func (s *Server) tokenResponse(ctx context.Context, sess *auth.Session, refresh string, rec map[string]any, now time.Time) (*authResponse, error) {
	secret, err := s.jwtSecret(ctx)
	if err != nil {
		return nil, err
	}
	claims := auth.NewAccessClaims(sess, now)
	token, err := auth.SignToken(secret, claims)
	if err != nil {
		return nil, err
	}
	return &authResponse{Token: token, RefreshToken: refresh, Collection: sess.Collection, Record: rec,
		ExpiresAt: time.Unix(claims.ExpiresAt, 0).UTC(), RefreshExpiresAt: sess.ExpiresAt.UTC()}, nil
}

// writeSessionError membalas 401 untuk refresh yang gagal. data.reason: "expired" (masa sesi
// habis, harus login ulang) atau "revoked" (dicabut, dipakai ulang, atau tidak dikenal).
func writeSessionError(w http.ResponseWriter, err error) {
	reason, msg := "revoked", "Sesi tidak berlaku lagi. Silakan login ulang."
	switch {
	case errors.Is(err, auth.ErrSessionExpired):
		reason, msg = "expired", "Sesi sudah berakhir. Silakan login ulang."
	case errors.Is(err, auth.ErrTokenReused):
		msg = "Refresh token sudah pernah dipakai. Silakan login ulang."
	case errors.Is(err, auth.ErrSessionRevoked):
		msg = "Sesi sudah dicabut. Silakan login ulang."
	}
	w.Header().Set("WWW-Authenticate", `Bearer realm="kancilbase"`)
	writeError(w, http.StatusUnauthorized, msg, map[string]any{"reason": reason})
}

// POST /api/collections/{collection}/auth-refresh  { refreshToken }
//
// Menukar refresh token dengan access token + refresh token baru (rotasi). Token lama langsung
// tidak berlaku; bila dipakai lagi di luar jeda singkat, sesinya dicabut (dianggap dicuri).
// Masa sesi (refreshExpiresAt) tidak bergeser.
func (s *Server) authRefresh(w http.ResponseWriter, r *http.Request) {
	c, ok := s.authCollection(w, r)
	if !ok {
		return
	}
	var body struct {
		RefreshToken string `json:"refreshToken"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	if body.RefreshToken == "" {
		writeError(w, http.StatusBadRequest, "refreshToken wajib diisi.", map[string]any{"refreshToken": map[string]string{"message": "Wajib diisi."}})
		return
	}
	name := auth.SuperusersCollection
	if c != nil {
		name = c.Name
	}
	now := time.Now()
	var sess *auth.Session
	var next string
	var refreshErr error
	// Satu transaksi (FOR UPDATE) yang selalu COMMIT: pencabutan karena token dipakai ulang harus
	// tersimpan walau permintaannya sendiri ditolak.
	err := pgx.BeginFunc(r.Context(), s.Pool, func(tx pgx.Tx) error {
		sess, next, refreshErr = auth.RefreshSession(r.Context(), tx, body.RefreshToken, now)
		if refreshErr == nil && sess.Collection != name {
			// Token collection lain: tolak dan batalkan rotasinya.
			refreshErr = auth.ErrSessionNotFound
			return refreshErr
		}
		return nil
	})
	if refreshErr != nil {
		writeSessionError(w, refreshErr)
		return
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	rec, err := s.accountRecord(r.Context(), c, sess.RecordID)
	if errors.Is(err, records.ErrNotFound) {
		writeSessionError(w, auth.ErrSessionNotFound)
		return
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	resp, err := s.tokenResponse(r.Context(), sess, next, rec, now)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	resp.RefreshedAt = sess.LastRefreshedAt
	writeAuthJSON(w, http.StatusOK, resp)
}

// bearerClaims klaim access token di header Authorization. Token kedaluwarsa tetap dikembalikan
// bersama ErrTokenExpired (logout boleh memakainya); tanda tangan selalu diperiksa.
func (s *Server) bearerClaims(r *http.Request) (*auth.Claims, error) {
	h := r.Header.Get("Authorization")
	token, ok := strings.CutPrefix(h, "Bearer ")
	if !ok || token == "" {
		return nil, auth.ErrTokenInvalid
	}
	secret, err := s.jwtSecret(r.Context())
	if err != nil {
		return nil, err
	}
	return auth.ParseToken(secret, strings.TrimSpace(token), time.Now())
}

// POST /api/collections/{collection}/auth-logout  [{ refreshToken, all }]
//
// Mencabut sesi yang dipakai, ditunjuk lewat access token (Authorization: Bearer, boleh sudah
// kedaluwarsa) atau refreshToken di body. all: true mencabut semua sesi akun itu ("keluar dari
// semua perangkat"). Sesi yang sudah dicabut tetap dibalas 204.
func (s *Server) authLogout(w http.ResponseWriter, r *http.Request) {
	c, ok := s.authCollection(w, r)
	if !ok {
		return
	}
	var body struct {
		RefreshToken string `json:"refreshToken"`
		All          bool   `json:"all"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(w, r, &body); err != nil {
			s.handleError(w, r, err)
			return
		}
	}
	name := auth.SuperusersCollection
	if c != nil {
		name = c.Name
	}
	ctx, now := r.Context(), time.Now()
	var sess *auth.Session
	if claims, err := s.bearerClaims(r); err == nil || errors.Is(err, auth.ErrTokenExpired) {
		if claims.Collection == name {
			sess, _ = auth.GetSession(ctx, s.Pool, claims.SessionID, now)
		}
	}
	if sess == nil && body.RefreshToken != "" {
		got, err := auth.FindSessionByToken(ctx, s.Pool, body.RefreshToken)
		if err == nil && got.Collection == name {
			sess = got
		}
	}
	if sess == nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="kancilbase"`)
		writeError(w, http.StatusUnauthorized, errUnauthorized.Error(), nil)
		return
	}
	var err error
	if body.All {
		_, err = auth.RevokeAll(ctx, s.Pool, sess.Collection, sess.RecordID, "", auth.RevokeLogout, now)
	} else {
		err = auth.RevokeSession(ctx, s.Pool, sess.ID, auth.RevokeLogout, now)
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GET /api/admin/setup → { needsSetup }: true selama belum ada superuser (halaman setup aktif).
// Terbuka tanpa sesi, seperti POST-nya.
func (s *Server) setupStatus(w http.ResponseWriter, r *http.Request) {
	exists, err := auth.HasSuperuser(r.Context(), s.Pool)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"needsSetup": !exists, "setupTokenRequired": !exists && s.SetupToken != ""})
}

// SetupTokenHeader header untuk KANCIL_SETUP_TOKEN pada POST /api/admin/setup.
const SetupTokenHeader = "X-Kancil-Setup-Token"

// setupTokenOK memeriksa token setup (constant-time). Token salah dicatat di limiter per IP supaya
// tidak bisa ditebak; true bila tidak ada token yang diwajibkan atau token cocok. Bila false,
// respons sudah ditulis.
func (s *Server) setupTokenOK(w http.ResponseWriter, r *http.Request, bodyToken string) bool {
	if s.SetupToken == "" {
		return true
	}
	lim, key, now := s.ipLimiter(), "setup|"+clientIP(r), time.Now()
	if ok, retry := lim.Allow(key, now); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeError(w, http.StatusTooManyRequests, "Terlalu banyak percobaan token setup. Coba lagi dalam "+strconv.Itoa(retry)+" detik.",
			map[string]any{"code": "setup_token_rate_limited", "retryAfter": retry})
		return false
	}
	got := r.Header.Get(SetupTokenHeader)
	if got == "" {
		got = bodyToken
	}
	if got == "" {
		writeError(w, http.StatusForbidden, "Setup instance ini butuh token setup (KANCIL_SETUP_TOKEN).", map[string]any{"code": "setup_token_required"})
		return false
	}
	a, b := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(s.SetupToken))
	if subtle.ConstantTimeCompare(a[:], b[:]) != 1 {
		lim.Fail(key, now)
		s.logger().Warn("token setup salah", "ip", clientIP(r))
		writeError(w, http.StatusForbidden, "Token setup salah.", map[string]any{"code": "setup_token_invalid"})
		return false
	}
	return true
}

// POST /api/admin/setup  { email, password, confirm, setupToken? }
//
// Membuat superuser pertama lalu langsung login (respons sama dengan auth-with-password).
// Hanya berlaku sekali: begitu ada superuser (dari halaman ini atau `kancil superuser create`),
// endpoint ini menjawab 403 untuk selamanya. Bila KANCIL_SETUP_TOKEN diatur, token itu wajib
// (header X-Kancil-Setup-Token atau field setupToken); diperiksa sebelum isian lain.
func (s *Server) setupSuperuser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if exists, err := auth.HasSuperuser(ctx, s.Pool); err != nil {
		s.handleError(w, r, err)
		return
	} else if exists {
		writeError(w, http.StatusForbidden, auth.ErrSetupDone.Error(), map[string]any{"code": "setup_done"})
		return
	}
	var body struct {
		Email      string  `json:"email"`
		Password   string  `json:"password"`
		Confirm    *string `json:"confirm"`
		SetupToken string  `json:"setupToken"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	if !s.setupTokenOK(w, r, body.SetupToken) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(body.Email))
	fields := map[string]any{}
	switch {
	case email == "":
		fields["email"] = map[string]string{"message": "Email wajib diisi."}
	case !auth.ValidEmail(email):
		fields["email"] = map[string]string{"message": "Format email tidak valid."}
	}
	if issues := auth.PasswordIssues(body.Password, email); len(issues) > 0 {
		fields["password"] = map[string]string{"message": issues[0]}
	} else if body.Confirm != nil && *body.Confirm != body.Password {
		fields["confirm"] = map[string]string{"message": "Konfirmasi password tidak sama."}
	}
	if len(fields) > 0 {
		writeError(w, http.StatusBadRequest, "Periksa kembali isian form.", fields)
		return
	}
	id, err := auth.CreateSuperuser(ctx, s.Pool, email, body.Password, true)
	if errors.Is(err, auth.ErrSetupDone) {
		writeError(w, http.StatusForbidden, err.Error(), map[string]any{"code": "setup_done"})
		return
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	s.logger().Info("superuser pertama dibuat lewat halaman setup", "email", email, "ip", clientIP(r))
	rec, err := s.accountRecord(ctx, nil, id)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	resp, err := s.issueSession(r, auth.SuperusersCollection, id, rec, time.Now())
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeAuthJSON(w, http.StatusCreated, resp)
}
