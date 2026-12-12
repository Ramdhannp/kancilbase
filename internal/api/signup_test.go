package api_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/auth"
)

const usersRecords = "/api/collections/users/records"

func signupBody(email, password string) map[string]any {
	return map[string]any{"email": email, "password": password, "passwordConfirm": password, "name": "Rani"}
}

func openSignup(e *testEnv) {
	e.t.Helper()
	if code, out := e.do("PATCH", "/api/admin/collections/users/rules", map[string]any{"rules": map[string]any{"create": "@public"}}); code != 200 {
		e.t.Fatalf("buka pendaftaran: %d %v", code, out)
	}
}

// Pendaftaran = create record di collection auth; rule create menentukan siapa yang boleh.
func TestSignupDefaultLocked(t *testing.T) {
	e := newEnv(t)
	code, _ := e.anon("POST", usersRecords, signupBody("rani@contoh.id", "rahasia123"))
	if code != 403 {
		t.Fatalf("rule create kosong, anonim: %d (seharusnya 403, sama seperti collection lain)", code)
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM users`).Scan(&n)
	if n != 0 {
		t.Fatalf("user terbuat meski terkunci: %d", n)
	}
}

func TestSignupAndLogin(t *testing.T) {
	e := newEnv(t)
	openSignup(e)
	ctx := context.Background()

	code, out := e.anon("POST", usersRecords, signupBody("  Rani@Contoh.id ", "rahasia123"))
	if code != 200 && code != 201 {
		t.Fatalf("daftar: %d %v", code, out)
	}
	if out["email"] != "Rani@Contoh.id" || out["verified"] != false || out["name"] != "Rani" {
		t.Fatalf("record: %v", out)
	}
	for _, k := range []string{"password", "passwordConfirm", "password_hash"} {
		if _, ok := out[k]; ok {
			t.Errorf("%s bocor di respons", k)
		}
	}
	var hash string
	if err := e.pool.QueryRow(ctx, `SELECT password_hash FROM users`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(hash, "rahasia123") {
		t.Fatal("password tersimpan polos")
	}
	if ok, _ := auth.VerifyPassword("rahasia123", hash); !ok {
		t.Fatal("hash tidak cocok dengan password")
	}

	// Masuk dengan email beda huruf besar-kecil: sesi dibuat dan refresh token tidak disimpan polos.
	code, _, tok := e.postRaw("/api/collections/users/auth-with-password", map[string]any{"identity": "rani@contoh.id", "password": "rahasia123"})
	if code != 200 || tok["token"] == nil || tok["refreshToken"] == nil {
		t.Fatalf("masuk: %d %v", code, tok)
	}
	var sessions int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM _sessions WHERE collection = 'users'`).Scan(&sessions)
	if sessions != 1 {
		t.Fatalf("sesi: %d", sessions)
	}
	var stored int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM _sessions WHERE refresh_token_hash = $1`, tok["refreshToken"]).Scan(&stored)
	if stored != 0 {
		t.Fatal("refresh token tersimpan polos")
	}
	// Password salah ditolak dengan pesan yang sama dengan akun yang tidak ada.
	if code, _, _ := e.postRaw("/api/collections/users/auth-with-password", map[string]any{"identity": "rani@contoh.id", "password": "salah-salah"}); code != 400 && code != 401 {
		t.Fatalf("password salah: %d", code)
	}
}

func TestSignupValidation(t *testing.T) {
	e := newEnv(t)
	openSignup(e)
	if code, out := e.anon("POST", usersRecords, signupBody("rani@contoh.id", "rahasia123")); code != 200 && code != 201 {
		t.Fatalf("seed: %d %v", code, out)
	}
	cases := []struct {
		name  string
		body  map[string]any
		field string
	}{
		{"email dipakai (beda huruf besar-kecil)", signupBody("RANI@contoh.id", "rahasia123"), "email"},
		{"email bukan email", signupBody("bukan-email", "rahasia123"), "email"},
		{"email kosong", signupBody("", "rahasia123"), "email"},
		{"password pendek", signupBody("baru@contoh.id", "pendek"), "password"},
		{"password tanpa isi", map[string]any{"email": "baru@contoh.id", "name": "B"}, "password"},
		{"konfirmasi beda", map[string]any{"email": "baru@contoh.id", "password": "rahasia123", "passwordConfirm": "rahasia124"}, "passwordConfirm"},
		{"verified diisi sendiri", map[string]any{"email": "baru@contoh.id", "password": "rahasia123", "passwordConfirm": "rahasia123", "verified": true}, "verified"},
		{"password_hash diisi sendiri", map[string]any{"email": "baru@contoh.id", "password": "rahasia123", "passwordConfirm": "rahasia123", "password_hash": "x"}, "password_hash"},
	}
	for _, c := range cases {
		code, out := e.anon("POST", usersRecords, c.body)
		if code != 400 {
			t.Errorf("%s: %d %v", c.name, code, out)
			continue
		}
		data, _ := out["data"].(map[string]any)
		if data[c.field] == nil {
			t.Errorf("%s: tidak ada galat untuk %q: %v", c.name, c.field, out)
		}
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM users`).Scan(&n)
	if n != 1 {
		t.Fatalf("jumlah user %d, seharusnya 1", n)
	}
}

// Superuser boleh menandai verified; pengguna tidak.
func TestSignupVerifiedBySuperuserOnly(t *testing.T) {
	e := newEnv(t)
	code, out := e.do("POST", usersRecords, map[string]any{"email": "v@contoh.id", "password": "rahasia123", "passwordConfirm": "rahasia123", "verified": true})
	if code != 200 && code != 201 || out["verified"] != true {
		t.Fatalf("superuser: %d %v", code, out)
	}
}

// auth-methods memberi tahu UI apakah pendaftaran publik terbuka (rule create mengizinkan anonim).
func TestAuthMethodsSignupOpen(t *testing.T) {
	e := newEnv(t)
	signup := func(collection string) any {
		code, out := e.anon("GET", "/api/collections/"+collection+"/auth-methods", nil)
		if code != 200 {
			t.Fatalf("auth-methods %s: %d %v", collection, code, out)
		}
		return out["signupOpen"]
	}
	if got := signup("users"); got != false {
		t.Fatalf("rule create kosong: signupOpen = %v, seharusnya false", got)
	}
	openSignup(e)
	if got := signup("users"); got != true {
		t.Fatalf("rule create @public: signupOpen = %v, seharusnya true", got)
	}
	// Rule yang menuntut login tidak membuka pendaftaran anonim.
	if code, out := e.do("PATCH", "/api/admin/collections/users/rules", map[string]any{"rules": map[string]any{"create": "@request.auth.id != ''"}}); code != 200 {
		t.Fatalf("ubah rule: %d %v", code, out)
	}
	if got := signup("users"); got != false {
		t.Fatalf("rule butuh login: signupOpen = %v, seharusnya false", got)
	}
	// _superusers tidak punya pendaftaran publik: field tidak dikirim.
	if got := signup("_superusers"); got != nil {
		t.Fatalf("_superusers: signupOpen = %v, seharusnya tidak ada", got)
	}
}
