package api_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
)

const testSetupToken = "setup-token-acak-0123456789"

func TestSetupWithToken(t *testing.T) {
	e := newEnv(t)
	e.api.SetupToken = testSetupToken
	body := func(extra map[string]any) map[string]any {
		b := map[string]any{"email": "admin@contoh.id", "password": "Kancil-12345", "confirm": "Kancil-12345"}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	if code, out := e.anon("GET", "/api/admin/setup", nil); code != 200 || out["needsSetup"] != true || out["setupTokenRequired"] != true {
		t.Fatalf("status: %d %v", code, out)
	}
	// Token tidak pernah muncul di respons status.
	_, raw := e.anon("GET", "/api/admin/setup", nil)
	for _, v := range raw {
		if s, ok := v.(string); ok && strings.Contains(s, testSetupToken) {
			t.Fatal("token bocor di status")
		}
	}

	// Tanpa token dan token salah → 403, tidak ada superuser terbuat.
	if code, out := e.anon("POST", "/api/admin/setup", body(nil)); code != 403 || out["data"].(map[string]any)["code"] != "setup_token_required" {
		t.Fatalf("tanpa token: %d %v", code, out)
	}
	if code, out := e.anon("POST", "/api/admin/setup", body(map[string]any{"setupToken": "salah"})); code != 403 || out["data"].(map[string]any)["code"] != "setup_token_invalid" {
		t.Fatalf("token salah: %d %v", code, out)
	}
	if code, _ := e.send("POST", "/api/admin/setup", body(nil), map[string]string{"X-Kancil-Setup-Token": testSetupToken + "x"}); code != 403 {
		t.Fatalf("header salah: %d", code)
	}
	if has, _ := auth.HasSuperuser(t.Context(), e.pool); has {
		t.Fatal("superuser terbuat tanpa token yang benar")
	}
	// Token benar tetapi isian tidak lolos kebijakan → 400 (bukan 403).
	if code, _ := e.anon("POST", "/api/admin/setup", body(map[string]any{"setupToken": testSetupToken, "password": "password123"})); code != 400 {
		t.Fatalf("password umum: %d", code)
	}
	// Token lewat header berhasil.
	code, out := e.send("POST", "/api/admin/setup", body(nil), map[string]string{"X-Kancil-Setup-Token": testSetupToken})
	if code != 201 || out["token"] == nil {
		t.Fatalf("setup dengan header: %d %v", code, out)
	}
	// Sesudahnya: setup_done, dan status tidak lagi meminta token.
	if code, out := e.anon("POST", "/api/admin/setup", body(map[string]any{"setupToken": testSetupToken})); code != 403 || out["data"].(map[string]any)["code"] != "setup_done" {
		t.Fatalf("setup kedua: %d %v", code, out)
	}
	if _, out := e.anon("GET", "/api/admin/setup", nil); out["setupTokenRequired"] != false {
		t.Fatalf("status akhir: %v", out)
	}
}

func TestSetupWithTokenInBody(t *testing.T) {
	e := newEnv(t)
	e.api.SetupToken = testSetupToken
	code, out := e.anon("POST", "/api/admin/setup", map[string]any{"email": "admin@contoh.id", "password": "Kancil-12345", "setupToken": testSetupToken})
	if code != 201 {
		t.Fatalf("token di body: %d %v", code, out)
	}
}

// Tanpa SetupToken perilaku lama tetap: setup terbuka dan tidak meminta token.
func TestSetupWithoutTokenConfigured(t *testing.T) {
	e := newEnv(t)
	if _, out := e.anon("GET", "/api/admin/setup", nil); out["setupTokenRequired"] != false {
		t.Fatalf("status: %v", out)
	}
	if code, out := e.anon("POST", "/api/admin/setup", map[string]any{"email": "admin@contoh.id", "password": "Kancil-12345"}); code != 201 {
		t.Fatalf("setup: %d %v", code, out)
	}
}

// Tebakan token dibatasi per IP.
func TestSetupTokenRateLimited(t *testing.T) {
	e := newEnv(t)
	e.api.SetupToken = testSetupToken
	e.api.IPLimiter = &auth.LoginLimiter{Max: 3, Window: time.Minute}
	b := map[string]any{"email": "admin@contoh.id", "password": "Kancil-12345", "setupToken": "tebakan"}
	for i := 0; i < 3; i++ {
		if code, _ := e.anon("POST", "/api/admin/setup", b); code != 403 {
			t.Fatalf("tebakan %d: %d", i, code)
		}
	}
	if code, out := e.anon("POST", "/api/admin/setup", b); code != 429 || out["data"].(map[string]any)["code"] != "setup_token_rate_limited" {
		t.Fatalf("dibatasi: %d %v", code, out)
	}
	// Token yang benar pun ditahan selama dibatasi.
	b["setupToken"] = testSetupToken
	if code, _ := e.anon("POST", "/api/admin/setup", b); code != 429 {
		t.Fatalf("token benar saat dibatasi: %d", code)
	}
}
