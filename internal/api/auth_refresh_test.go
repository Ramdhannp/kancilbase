package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
)

func login(e *testEnv, email, password string) map[string]any {
	e.t.Helper()
	code, _, out := e.postRaw(suLogin, map[string]any{"email": email, "password": password})
	if code != 200 {
		e.t.Fatalf("login: %d %v", code, out)
	}
	return out
}

const suRefresh = "/api/collections/_superusers/auth-refresh"
const suLogout = "/api/collections/_superusers/auth-logout"

func TestAuthRefreshRotation(t *testing.T) {
	e := newEnv(t)
	id := seedSuperuser(e, "admin@contoh.id", "kancil12345")
	first := login(e, "admin@contoh.id", "kancil12345")
	rt1 := first["refreshToken"].(string)

	code, _, out := e.postRaw(suRefresh, map[string]any{"refreshToken": rt1})
	if code != 200 {
		t.Fatalf("refresh: %d %v", code, out)
	}
	rt2 := out["refreshToken"].(string)
	if rt2 == rt1 || out["token"] == first["token"] || out["refreshedAt"] == nil || out["record"].(map[string]any)["id"] != id {
		t.Fatalf("respons refresh: %v", out)
	}
	if out["refreshExpiresAt"] != first["refreshExpiresAt"] {
		t.Fatalf("masa sesi tidak boleh bergeser: %v vs %v", out["refreshExpiresAt"], first["refreshExpiresAt"])
	}
	// Token lama langsung ditolak (dalam jeda: sesi tetap hidup).
	if code, _, out := e.postRaw(suRefresh, map[string]any{"refreshToken": rt1}); code != 401 || out["data"].(map[string]any)["reason"] != "revoked" {
		t.Fatalf("token lama: %d %v", code, out)
	}
	code, _, out = e.postRaw(suRefresh, map[string]any{"refreshToken": rt2})
	if code != 200 {
		t.Fatalf("token baru: %d %v", code, out)
	}
	rt3 := out["refreshToken"].(string)

	// Token lama dipakai lagi di luar jeda → sesi dicabut, token terbaru ikut mati.
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE _sessions SET last_refreshed_at = last_refreshed_at - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := e.postRaw(suRefresh, map[string]any{"refreshToken": rt2}); code != 401 {
		t.Fatalf("reuse: %d", code)
	}
	if code, _, out := e.postRaw(suRefresh, map[string]any{"refreshToken": rt3}); code != 401 || out["data"].(map[string]any)["reason"] != "revoked" {
		t.Fatalf("setelah reuse: %d %v", code, out)
	}
	var reason string
	_ = e.pool.QueryRow(ctx, `SELECT revoked_reason FROM _sessions`).Scan(&reason)
	if reason != auth.RevokeTokenReused {
		t.Fatalf("alasan: %q", reason)
	}

	// Kedaluwarsa dibedakan.
	expired := login(e, "admin@contoh.id", "kancil12345")
	if _, err := e.pool.Exec(ctx, `UPDATE _sessions SET expires_at = now() - interval '1 second' WHERE revoked_at IS NULL`); err != nil {
		t.Fatal(err)
	}
	if code, _, out := e.postRaw(suRefresh, map[string]any{"refreshToken": expired["refreshToken"]}); code != 401 || out["data"].(map[string]any)["reason"] != "expired" {
		t.Fatalf("kedaluwarsa: %d %v", code, out)
	}
	if code, _, _ := e.postRaw(suRefresh, map[string]any{}); code != 400 {
		t.Fatalf("tanpa token: %d", code)
	}
}

func TestAuthRefreshWrongCollection(t *testing.T) {
	e := newEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	out := login(e, "admin@contoh.id", "kancil12345")
	if code, _, _ := e.postRaw("/api/collections/users/auth-refresh", map[string]any{"refreshToken": out["refreshToken"]}); code != 401 {
		t.Fatalf("collection lain: %d", code)
	}
	// Penolakan itu tidak merotasi token.
	if code, _, _ := e.postRaw(suRefresh, map[string]any{"refreshToken": out["refreshToken"]}); code != 200 {
		t.Fatalf("token harus tetap berlaku: %d", code)
	}
}

func (e *testEnv) logout(token string, body any) int {
	e.t.Helper()
	h := map[string]string{}
	if token != "" {
		h["Authorization"] = "Bearer " + token
	}
	code, _ := e.send("POST", suLogout, body, h)
	return code
}

func TestAuthLogout(t *testing.T) {
	e := newEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	a := login(e, "admin@contoh.id", "kancil12345")
	b := login(e, "admin@contoh.id", "kancil12345")
	c := login(e, "admin@contoh.id", "kancil12345")

	// Lewat access token.
	if code := e.logout(a["token"].(string), nil); code != http.StatusNoContent {
		t.Fatalf("logout bearer: %d", code)
	}
	if code, _, _ := e.postRaw(suRefresh, map[string]any{"refreshToken": a["refreshToken"]}); code != 401 {
		t.Fatalf("sesi a harus mati: %d", code)
	}
	if code, _, _ := e.postRaw(suRefresh, map[string]any{"refreshToken": b["refreshToken"]}); code != 200 {
		t.Fatalf("sesi b tidak boleh ikut mati: %d", code)
	}
	// Idempoten.
	if code := e.logout(a["token"].(string), nil); code != http.StatusNoContent {
		t.Fatalf("logout ulang: %d", code)
	}
	// Lewat refresh token, semua perangkat.
	if code := e.logout("", map[string]any{"refreshToken": c["refreshToken"], "all": true}); code != http.StatusNoContent {
		t.Fatalf("logout all: %d", code)
	}
	var active int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _sessions WHERE revoked_at IS NULL`).Scan(&active)
	if active != 0 {
		t.Fatalf("masih ada %d sesi aktif", active)
	}
	for name, tok := range map[string]string{"tanpa token": "", "token palsu": "abc.def.ghi"} {
		if code := e.logout(tok, nil); code != 401 {
			t.Fatalf("%s: %d", name, code)
		}
	}
}

func TestAuthLogoutExpiredAccessToken(t *testing.T) {
	e := newEnv(t)
	id := seedSuperuser(e, "admin@contoh.id", "kancil12345")
	out := login(e, "admin@contoh.id", "kancil12345")
	ctx := context.Background()
	secret, _ := auth.LoadOrCreateSecret(ctx, e.pool)
	claims, _ := auth.ParseToken(secret, out["token"].(string), time.Now())
	old, _ := auth.SignToken(secret, auth.Claims{Subject: id, Collection: "_superusers", SessionID: claims.SessionID, Type: auth.TokenAccess,
		IssuedAt: time.Now().Add(-time.Hour).Unix(), ExpiresAt: time.Now().Add(-time.Minute).Unix()})
	if code := e.logout(old, nil); code != http.StatusNoContent {
		t.Fatalf("logout token kedaluwarsa: %d", code)
	}
	if _, err := auth.GetSession(ctx, e.pool, claims.SessionID, time.Now()); err == nil {
		t.Fatal("sesi harus dicabut")
	}
}
