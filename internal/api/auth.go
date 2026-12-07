package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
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

var emailRe = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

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
	s.limiterOnce.Do(func() {
		if s.LoginLimiter == nil {
			s.LoginLimiter = &auth.LoginLimiter{}
		}
	})
	return s.LoginLimiter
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
	acc.record = func(ctx context.Context) (map[string]any, error) {
		if c == nil {
			rec := map[string]any{}
			var email string
			var created, updated time.Time
			if err := s.Pool.QueryRow(ctx, `SELECT email, created_at, updated_at FROM _superusers WHERE id = $1`, acc.id).
				Scan(&email, &created, &updated); err != nil {
				return nil, err
			}
			rec["id"], rec["email"], rec["created_at"], rec["updated_at"] = acc.id, email, created, updated
			return rec, nil
		}
		rec, err := s.Records.LoadAuth(ctx, c, acc.id)
		if err != nil {
			return nil, err
		}
		return records.Snapshot(c, rec), nil
	}
	return acc, nil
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
	case !emailRe.MatchString(email) || len(email) > 254:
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
	limiter, now := s.loginLimiter(), time.Now()
	key := clientIP(r) + "|" + name + "|" + strings.ToLower(email)
	if ok, retry := limiter.Allow(key, now); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeError(w, http.StatusTooManyRequests, "Terlalu banyak percobaan masuk. Coba lagi dalam "+strconv.Itoa(retry)+" detik.",
			map[string]any{"retryAfter": retry})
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
	writeJSON(w, http.StatusOK, resp)
}

// authResponse bentuk respons login/refresh (dipakai admin UI dan SDK).
type authResponse struct {
	Token            string         `json:"token"`
	RefreshToken     string         `json:"refreshToken"`
	Collection       string         `json:"collection"`
	Record           map[string]any `json:"record"`
	ExpiresAt        time.Time      `json:"expiresAt"`
	RefreshExpiresAt time.Time      `json:"refreshExpiresAt"`
}

// issueSession membuat sesi baru beserta access token-nya.
func (s *Server) issueSession(r *http.Request, collection, id string, rec map[string]any, now time.Time) (*authResponse, error) {
	sess, refresh, err := auth.CreateSession(r.Context(), s.Pool, collection, id, r.UserAgent(), clientIP(r), now)
	if err != nil {
		return nil, err
	}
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
