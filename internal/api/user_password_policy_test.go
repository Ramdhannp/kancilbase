package api_test

import (
	"context"
	"testing"
)

// Pengguna biasa memakai kebijakan password yang sama dengan superuser.
func TestUserPasswordPolicy(t *testing.T) {
	e := newEnv(t)
	openSignup(e)
	for name, c := range map[string]struct{ email, password string }{
		"pendek":               {"rani@contoh.id", "Ab1!xyz"},
		"9 karakter":           {"rani@contoh.id", "Tembok-48"},
		"umum":                 {"rani@contoh.id", "password123"},
		"umum indonesia":       {"rani@contoh.id", "bismillah123"},
		"mengandung email":     {"rani.putri@contoh.id", "Sebelum-rani.putri-48"},
		"mengandung nama awal": {"rani.putri@contoh.id", "RANI.PUTRI-hijau-9"},
		"satu karakter":        {"rani@contoh.id", "aaaaaaaaaaaa"},
	} {
		code, out := e.anon("POST", usersRecords, signupBody(c.email, c.password))
		if code != 400 || out["data"].(map[string]any)["password"] == nil {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	if code, out := e.anon("POST", usersRecords, signupBody("rani@contoh.id", "Tembok-Biru-48!")); code != 200 && code != 201 {
		t.Fatalf("password kuat: %d %v", code, out)
	}
	if n := e.count("users"); n != 1 {
		t.Errorf("user terdaftar: %d", n)
	}
}

// Ganti password lewat PATCH record tanpa mengirim email tetap memeriksa "mengandung email"
// terhadap email record saat ini.
func TestUserPasswordPolicyOnUpdate(t *testing.T) {
	e := newEnv(t)
	openSignup(e)
	code, rec := e.anon("POST", usersRecords, signupBody("rani.putri@contoh.id", "Tembok-Biru-48!"))
	if code != 200 && code != 201 {
		t.Fatalf("daftar: %d %v", code, rec)
	}
	id := rec["id"].(string)
	if code, out := e.do("PATCH", usersRecords+"/"+id, map[string]any{"password": "Sebelum-rani.putri-48", "passwordConfirm": "Sebelum-rani.putri-48"}); code != 400 || out["data"].(map[string]any)["password"] == nil {
		t.Errorf("mengandung email lama: %d %v", code, out)
	}
	if code, out := e.do("PATCH", usersRecords+"/"+id, map[string]any{"password": "password123", "passwordConfirm": "password123"}); code != 400 || out["data"].(map[string]any)["password"] == nil {
		t.Errorf("umum: %d %v", code, out)
	}
	if code, out := e.do("PATCH", usersRecords+"/"+id, map[string]any{"password": "Gerbang-Hijau-91?", "passwordConfirm": "Gerbang-Hijau-91?"}); code != 200 {
		t.Errorf("password kuat: %d %v", code, out)
	}
}

func (e *testEnv) count(table string) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM `+table).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}
