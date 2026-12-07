package auth_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func sessionDB(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	var uid string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email, password_hash) VALUES ('rani@contoh.id', 'x') RETURNING id::text`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	return pool, uid
}

func TestSessionLifecycle(t *testing.T) {
	pool, uid := sessionDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)

	s, rt, err := auth.CreateSession(ctx, pool, "users", uid, "Mozilla/5.0", "10.0.0.1", now)
	if err != nil {
		t.Fatal(err)
	}
	if !s.ExpiresAt.Equal(now.Add(auth.RefreshTTL)) || s.RevokedAt != nil || len(rt) < 40 {
		t.Fatalf("sesi baru: %+v %q", s, rt)
	}
	var stored string
	_ = pool.QueryRow(ctx, `SELECT refresh_token_hash FROM _sessions WHERE id = $1`, s.ID).Scan(&stored)
	if stored == rt || stored != auth.HashToken(rt) {
		t.Fatal("refresh token mentah tidak boleh disimpan")
	}

	// Rotasi: id & expires_at tetap, token lama tidak berlaku.
	later := now.Add(time.Hour)
	s2, rt2, err := auth.RefreshSession(ctx, pool, rt, later)
	if err != nil || s2.ID != s.ID || !s2.ExpiresAt.Equal(s.ExpiresAt) || rt2 == rt || !s2.LastRefreshedAt.Equal(later) {
		t.Fatalf("refresh: %+v %v", s2, err)
	}
	// Token lama muncul lagi dalam jeda (dua tab): ditolak tanpa mencabut sesi.
	if _, _, err := auth.RefreshSession(ctx, pool, rt, later.Add(5*time.Second)); !errors.Is(err, auth.ErrTokenReused) {
		t.Fatalf("reuse dalam jeda: %v", err)
	}
	if _, err := auth.GetSession(ctx, pool, s.ID, later); err != nil {
		t.Fatalf("sesi harus tetap aktif: %v", err)
	}
	// Di luar jeda: dianggap dicuri, sesi dicabut; token baru pun ikut mati.
	if _, _, err := auth.RefreshSession(ctx, pool, rt, later.Add(time.Minute)); !errors.Is(err, auth.ErrTokenReused) {
		t.Fatalf("reuse: %v", err)
	}
	got, err := auth.GetSession(ctx, pool, s.ID, later)
	if !errors.Is(err, auth.ErrSessionRevoked) || got.RevokedReason != auth.RevokeTokenReused {
		t.Fatalf("setelah reuse: %+v %v", got, err)
	}
	if _, _, err := auth.RefreshSession(ctx, pool, rt2, later.Add(time.Minute)); !errors.Is(err, auth.ErrSessionRevoked) {
		t.Fatalf("token baru setelah dicabut: %v", err)
	}

	// Kedaluwarsa dibedakan dari dicabut.
	_, rt3, _ := auth.CreateSession(ctx, pool, "users", uid, "", "", now)
	if _, _, err := auth.RefreshSession(ctx, pool, rt3, now.Add(auth.RefreshTTL)); !errors.Is(err, auth.ErrSessionExpired) {
		t.Fatalf("kedaluwarsa: %v", err)
	}
	if _, _, err := auth.RefreshSession(ctx, pool, "rt_tidak-ada", now); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("token asing: %v", err)
	}
}

func TestSessionRevoke(t *testing.T) {
	pool, uid := sessionDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	a, rtA, _ := auth.CreateSession(ctx, pool, "users", uid, "", "", now)
	b, _, _ := auth.CreateSession(ctx, pool, "users", uid, "", "", now)
	c, _, _ := auth.CreateSession(ctx, pool, "users", uid, "", "", now)
	other, _, _ := auth.CreateSession(ctx, pool, auth.SuperusersCollection, uid, "", "", now)

	if err := auth.RevokeByToken(ctx, pool, rtA, auth.RevokeLogout, now); err != nil {
		t.Fatal(err)
	}
	if s, err := auth.GetSession(ctx, pool, a.ID, now); !errors.Is(err, auth.ErrSessionRevoked) || s.RevokedReason != auth.RevokeLogout {
		t.Fatalf("logout: %+v %v", s, err)
	}
	n, err := auth.RevokeAll(ctx, pool, "users", uid, b.ID, auth.RevokePasswordChanged, now)
	if err != nil || n != 1 {
		t.Fatalf("revoke all: %d %v", n, err)
	}
	if _, err := auth.GetSession(ctx, pool, b.ID, now); err != nil {
		t.Fatalf("sesi yang dikecualikan: %v", err)
	}
	if s, _ := auth.GetSession(ctx, pool, c.ID, now); s.RevokedReason != auth.RevokePasswordChanged {
		t.Fatalf("sesi lain: %+v", s)
	}
	// Sesi collection lain dengan record_id sama tidak tersentuh.
	if _, err := auth.GetSession(ctx, pool, other.ID, now); err != nil {
		t.Fatalf("collection lain: %v", err)
	}
	// Mencabut ulang tidak mengubah alasan pertama.
	_ = auth.RevokeSession(ctx, pool, a.ID, auth.RevokeRevoked, now)
	if s, _ := auth.GetSession(ctx, pool, a.ID, now); s.RevokedReason != auth.RevokeLogout {
		t.Fatalf("alasan tertimpa: %+v", s)
	}
	if _, err := auth.GetSession(ctx, pool, "bukan-uuid", now); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("id asing: %v", err)
	}

	if err := auth.DeleteRecordSessions(ctx, pool, "users", uid); err != nil {
		t.Fatal(err)
	}
	var left int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM _sessions`).Scan(&left)
	if left != 1 {
		t.Fatalf("sisa sesi: %d (harus hanya milik _superusers)", left)
	}
}

// Dua refresh bersamaan dengan token yang sama: tepat satu berhasil, tanpa transaksi.
func TestSessionConcurrentRefresh(t *testing.T) {
	pool, uid := sessionDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	_, rt, _ := auth.CreateSession(ctx, pool, "users", uid, "", "", now)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, reused := 0, 0
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := auth.RefreshSession(ctx, pool, rt, now.Add(time.Second))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, auth.ErrTokenReused):
				reused++
			default:
				t.Errorf("refresh: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok != 1 || reused != 7 {
		t.Fatalf("berhasil %d, ditolak %d", ok, reused)
	}
}

func TestSessionSchemaConstraints(t *testing.T) {
	pool, uid := sessionDB(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO _sessions (collection, record_id, refresh_token_hash, expires_at, revoked)
		VALUES ('users', $1, 'h1', now(), true)`, uid); err == nil {
		t.Fatal("revoked tanpa revoked_at harus ditolak")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO _sessions (collection, record_id, refresh_token_hash, expires_at, revoked, revoked_at, revoked_reason)
		VALUES ('users', $1, 'h2', now(), true, now(), 'bosan')`, uid); err == nil {
		t.Fatal("alasan tidak dikenal harus ditolak")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO _superusers (email, password_hash) VALUES (' a@b.c', 'x')`); err == nil {
		t.Fatal("email berspasi harus ditolak")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (email, password_hash) VALUES ('RANI@contoh.id', 'x')`); err == nil {
		t.Fatal("email users harus unik tanpa membedakan huruf besar")
	}
}
