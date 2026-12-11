package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
)

const meOld, meNew = "Tembok-Biru-48!", "Gerbang-Hijau-91?"

func meEnv(t *testing.T) (*testEnv, string) {
	t.Helper()
	e := newJWTEnv(t)
	id := seedSuperuser(e, "admin@contoh.id", meOld)
	return e, id
}

func (e *testEnv) activeSessions(id string) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _sessions WHERE collection = '_superusers' AND record_id::text = $1 AND NOT revoked`, id).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestAdminMeChangePasswordRevokesOtherSessions(t *testing.T) {
	e, id := meEnv(t)
	a := login(e, "admin@contoh.id", meOld)["token"].(string) // sesi yang dipakai
	b := login(e, "admin@contoh.id", meOld)
	c := login(e, "admin@contoh.id", meOld)["token"].(string)
	if e.activeSessions(id) != 3 {
		t.Fatalf("sesi awal: %d", e.activeSessions(id))
	}

	code, out := e.send("PATCH", "/api/admin/me", map[string]any{"currentPassword": meOld, "newPassword": meNew, "newPasswordConfirm": meNew}, bearer(a))
	if code != 200 || out["sessionsRevoked"] != float64(2) || out["email"] != "admin@contoh.id" {
		t.Fatalf("ganti password: %d %v", code, out)
	}
	if ch := out["changed"].([]any); len(ch) != 1 || ch[0] != "password" {
		t.Errorf("changed: %v", ch)
	}
	if _, ok := out["password_hash"]; ok {
		t.Error("hash bocor")
	}
	// Sesi sendiri tetap hidup; sesi lain tidak bisa dipakai lagi (access token maupun refresh).
	if code, _ := e.send("GET", "/api/admin/collections", nil, bearer(a)); code != 200 {
		t.Errorf("sesi sendiri: %d", code)
	}
	if code, out := e.send("GET", "/api/admin/collections", nil, bearer(c)); code != 401 || reason(out) != "revoked" {
		t.Errorf("sesi lain: %d %v", code, out)
	}
	if code, _, _ := e.postRaw(suRefresh, map[string]any{"refreshToken": b["refreshToken"]}); code != 401 {
		t.Errorf("refresh sesi lain: %d", code)
	}
	if e.activeSessions(id) != 1 {
		t.Errorf("sesi aktif: %d", e.activeSessions(id))
	}
	// Password lama tidak lagi berlaku; yang baru berlaku.
	if code, _, _ := e.postRaw(suLogin, map[string]any{"email": "admin@contoh.id", "password": meOld}); code != 400 && code != 401 {
		t.Errorf("login password lama: %d", code)
	}
	login(e, "admin@contoh.id", meNew)
	// Audit: aktor dan perubahan tercatat, tanpa nilai password.
	var actor, msg, data string
	if err := e.pool.QueryRow(context.Background(), `SELECT actor_collection || ':' || actor_id::text, message, data::text FROM _logs WHERE message = 'me.update'`).Scan(&actor, &msg, &data); err != nil {
		t.Fatalf("audit: %v", err)
	}
	if actor != "_superusers:"+id || data == "" || containsAny(data, meOld, meNew) {
		t.Errorf("audit: %s %s", actor, data)
	}
}

func containsAny(s string, subs ...string) bool {
	for _, x := range subs {
		if len(x) > 0 && len(s) >= len(x) {
			for i := 0; i+len(x) <= len(s); i++ {
				if s[i:i+len(x)] == x {
					return true
				}
			}
		}
	}
	return false
}

func TestAdminMeChangeEmail(t *testing.T) {
	e, id := meEnv(t)
	seedSuperuser(e, "lain@contoh.id", "Rumah-Merah-77!")
	a := login(e, "admin@contoh.id", meOld)["token"].(string)
	other := login(e, "admin@contoh.id", meOld)["token"].(string)

	// Tanpa password → ditolak; password salah → ditolak; email dipakai superuser lain → ditolak.
	if code, out := e.send("PATCH", "/api/admin/me", map[string]any{"email": "baru@contoh.id"}, bearer(a)); code != 400 || out["data"].(map[string]any)["currentPassword"] == nil {
		t.Fatalf("tanpa password: %d %v", code, out)
	}
	if code, out := e.send("PATCH", "/api/admin/me", map[string]any{"email": "baru@contoh.id", "currentPassword": "salah-salah-1"}, bearer(a)); code != 400 || out["data"].(map[string]any)["currentPassword"] == nil {
		t.Fatalf("password salah: %d %v", code, out)
	}
	if code, out := e.send("PATCH", "/api/admin/me", map[string]any{"email": "LAIN@contoh.id", "currentPassword": meOld}, bearer(a)); code != 400 || out["data"].(map[string]any)["email"] == nil {
		t.Fatalf("email dipakai: %d %v", code, out)
	}
	if code, out := e.send("PATCH", "/api/admin/me", map[string]any{"email": "bukan-email", "currentPassword": meOld}, bearer(a)); code != 400 || out["data"].(map[string]any)["email"] == nil {
		t.Fatalf("email tidak valid: %d %v", code, out)
	}
	var email string
	_ = e.pool.QueryRow(context.Background(), `SELECT email FROM _superusers WHERE id::text = $1`, id).Scan(&email)
	if email != "admin@contoh.id" {
		t.Fatalf("email berubah padahal ditolak: %s", email)
	}

	code, out := e.send("PATCH", "/api/admin/me", map[string]any{"email": "  Baru@Contoh.ID ", "currentPassword": meOld}, bearer(a))
	if code != 200 || out["email"] != "baru@contoh.id" || out["sessionsRevoked"] != float64(0) {
		t.Fatalf("ganti email: %d %v", code, out)
	}
	// Ganti email tidak mencabut sesi lain; login memakai email baru.
	if code, _ := e.send("GET", "/api/admin/collections", nil, bearer(other)); code != 200 {
		t.Errorf("sesi lain: %d", code)
	}
	login(e, "baru@contoh.id", meOld)
}

func TestAdminMeValidation(t *testing.T) {
	e, id := meEnv(t)
	a := login(e, "admin@contoh.id", meOld)["token"].(string)
	patch := func(b map[string]any) (int, map[string]any) {
		return e.send("PATCH", "/api/admin/me", b, bearer(a))
	}
	cases := []struct {
		name  string
		body  map[string]any
		field string
	}{
		{"kosong", map[string]any{"currentPassword": meOld}, "newPassword"},
		{"password pendek", map[string]any{"currentPassword": meOld, "newPassword": "Ab1!xyz"}, "newPassword"},
		{"password umum", map[string]any{"currentPassword": meOld, "newPassword": "password123"}, "newPassword"},
		{"mengandung email", map[string]any{"currentPassword": meOld, "newPassword": "Sebelum-admin-48"}, "newPassword"},
		{"sama dengan lama", map[string]any{"currentPassword": meOld, "newPassword": meOld}, "newPassword"},
		{"konfirmasi beda", map[string]any{"currentPassword": meOld, "newPassword": meNew, "newPasswordConfirm": "beda-beda-12"}, "newPasswordConfirm"},
		{"password dengan email baru yang mengandungnya", map[string]any{"currentPassword": meOld, "email": "kucing@contoh.id", "newPassword": "Sebelum-kucing-48"}, "newPassword"},
	}
	for _, c := range cases {
		if code, out := patch(c.body); code != 400 || out["data"].(map[string]any)[c.field] == nil {
			t.Errorf("%s: %d %v", c.name, code, out)
		}
	}
	// Tidak ada yang berubah dan tidak ada sesi yang dicabut oleh percobaan gagal.
	if e.activeSessions(id) != 1 {
		t.Errorf("sesi: %d", e.activeSessions(id))
	}
	login(e, "admin@contoh.id", meOld)
}

func TestAdminMeAccessAndRateLimit(t *testing.T) {
	e, _ := meEnv(t)
	seedUser(e, "rani@contoh.id", "rahasia123-ok")
	user := loginUser(e, "rani@contoh.id", "rahasia123-ok")["token"].(string)
	body := map[string]any{"currentPassword": meOld, "newPassword": meNew}
	if code, _ := e.send("PATCH", "/api/admin/me", body, nil); code != 401 {
		t.Errorf("anonim: %d", code)
	}
	if code, _ := e.send("PATCH", "/api/admin/me", body, bearer(user)); code != 403 {
		t.Errorf("pengguna biasa: %d", code)
	}
	a := login(e, "admin@contoh.id", meOld)["token"].(string)
	e.api.LoginLimiter = &auth.LoginLimiter{Max: 3, Window: time.Minute}
	wrong := map[string]any{"currentPassword": "salah-salah-1", "newPassword": meNew}
	for i := 0; i < 3; i++ {
		if code, _ := e.send("PATCH", "/api/admin/me", wrong, bearer(a)); code != 400 {
			t.Fatalf("percobaan %d: %d", i, code)
		}
	}
	// Setelah 3 kali gagal, bahkan password benar ditahan sementara.
	if code, out := e.send("PATCH", "/api/admin/me", body, bearer(a)); code != 429 {
		t.Fatalf("dibatasi: %d %v", code, out)
	}
}
