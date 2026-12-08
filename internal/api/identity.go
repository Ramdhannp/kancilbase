package api

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// identity pemanggil hasil access token (mode bawaan, saat IsSuperuser dan AuthRecord nil).
type identity struct {
	// superuser terisi untuk token dari _superusers.
	superuser *auth.Session
	email     string
	// record pengguna (collection auth) lengkap untuk @request.auth.*; tidak dikirim ke klien.
	record map[string]any
	// session sesi yang dipakai token ini (superuser maupun pengguna); nil untuk anonim.
	session *auth.Session
	// err token ada tetapi tidak berlaku. reason: "invalid" | "expired" | "revoked".
	err    error
	reason string
}

type identityCache struct {
	once sync.Once
	id   identity
}

type identityKey struct{}

// withIdentityCache menyiapkan cache identitas per request. Identitas baru dibaca saat pertama
// dibutuhkan, supaya handler yang memindahkan ?token= ke header (realtime) tetap terbaca.
func withIdentityCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), identityKey{}, &identityCache{})))
	})
}

// jwtMode: identitas dibaca dari access token (bukan dari callback yang dipasang pemanggil).
func (s *Server) jwtMode() bool { return s.IsSuperuser == nil && s.AuthRecord == nil }

func (s *Server) identity(r *http.Request) identity {
	cache, _ := r.Context().Value(identityKey{}).(*identityCache)
	if cache == nil {
		return s.resolveIdentity(r)
	}
	cache.once.Do(func() { cache.id = s.resolveIdentity(r) })
	return cache.id
}

// resolveIdentity: tanpa header Authorization = anonim. Token harus bertanda tangan sah, belum
// kedaluwarsa, dan sesinya masih aktif (logout/pencabutan langsung berlaku, tidak menunggu
// access token habis). Akun yang sudah dihapus ikut menghapus sesinya, jadi tidak lolos.
func (s *Server) resolveIdentity(r *http.Request) identity {
	if r.Header.Get("Authorization") == "" {
		return identity{}
	}
	ctx, now := r.Context(), time.Now()
	claims, err := s.bearerClaims(r)
	if err != nil {
		if errors.Is(err, auth.ErrTokenExpired) {
			return identity{err: err, reason: "expired"}
		}
		if errors.Is(err, auth.ErrTokenInvalid) {
			return identity{err: err, reason: "invalid"}
		}
		s.logger().Error("gagal memeriksa token", "err", err)
		return identity{err: err, reason: "invalid"}
	}
	sess, err := auth.GetSession(ctx, s.Pool, claims.SessionID, now)
	if err != nil || sess.Collection != claims.Collection || sess.RecordID != claims.Subject {
		if err == nil {
			err = auth.ErrTokenInvalid
		}
		return identity{err: err, reason: "revoked"}
	}
	if sess.Collection == auth.SuperusersCollection {
		rec, err := s.accountRecord(ctx, nil, sess.RecordID)
		if err != nil {
			return identity{err: err, reason: "revoked"}
		}
		email, _ := rec["email"].(string)
		return identity{superuser: sess, session: sess, email: email}
	}
	c, err := s.Collections.Lookup(ctx, sess.Collection)
	if err != nil || c.Type != schema.TypeAuth {
		return identity{err: auth.ErrSessionNotFound, reason: "revoked"}
	}
	rec, err := s.Records.LoadAuth(ctx, c, sess.RecordID)
	if err != nil {
		if !errors.Is(err, records.ErrNotFound) {
			s.logger().Error("gagal memuat record auth", "collection", c.Name, "err", err)
		}
		return identity{err: auth.ErrSessionNotFound, reason: "revoked"}
	}
	rec["collectionName"] = c.Name
	return identity{record: rec, session: sess}
}

// sessionID id sesi pemanggil ("" untuk anonim atau bila identitas bukan dari token).
func (s *Server) sessionID(r *http.Request) string {
	if id := s.identity(r); id.session != nil {
		return id.session.ID
	}
	return ""
}

// unauthorized membalas 401 dengan data.reason bila token ada tetapi tidak berlaku, supaya klien
// tahu harus refresh (expired) atau login ulang (revoked/invalid).
func writeUnauthorized(w http.ResponseWriter, message, reason string) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="kancilbase"`)
	data := map[string]any{}
	if reason != "" {
		data["reason"] = reason
	}
	writeError(w, http.StatusUnauthorized, message, data)
}
