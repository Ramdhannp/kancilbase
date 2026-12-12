package api_test

import (
	"encoding/json"
	"strings"
	"testing"
)

// F-04 (#266): pemilik akun auth yang mengganti password atau email lewat
// PATCH /api/collections/{auth}/records/{id} wajib mengirim oldPassword yang cocok.

const (
	opOwnerPw  = "rahasia123"
	opBayuPw   = "bayu-rahasia9"
	opNewPw    = "baru-rahasia1"
	opUserPath = "/api/collections/users/records/"
)

// opEnv menyiapkan superuser, dua pengguna (rani, bayu) dengan rule update "milik sendiri".
func opEnv(t *testing.T) (e *testEnv, suTok, raniID, bayuID string) {
	t.Helper()
	e = newJWTEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	suTok = login(e, "admin@contoh.id", "kancil12345")["token"].(string)
	raniID = seedUser(e, "rani@contoh.id", opOwnerPw)
	bayuID = seedUser(e, "bayu@contoh.id", opBayuPw)
	if code, out := e.send("PATCH", "/api/admin/collections/users/rules", map[string]any{"rules": map[string]any{
		"view": "id = @request.auth.id", "update": "id = @request.auth.id"}}, bearer(suTok)); code != 200 {
		t.Fatalf("rules: %d %v", code, out)
	}
	return e, suTok, raniID, bayuID
}

func opFieldMsg(out map[string]any, field string) string {
	d, _ := out["data"].(map[string]any)
	f, _ := d[field].(map[string]any)
	m, _ := f["message"].(string)
	return m
}

func TestOldPasswordRequiredForPasswordChange(t *testing.T) {
	e, _, id, _ := opEnv(t)
	tok := bearer(loginUser(e, "rani@contoh.id", opOwnerPw)["token"].(string))

	// Tanpa oldPassword → 400 dengan galat per field oldPassword; password lama tetap berlaku.
	code, out := e.send("PATCH", opUserPath+id, map[string]any{"password": opNewPw, "passwordConfirm": opNewPw}, tok)
	if code != 400 || opFieldMsg(out, "oldPassword") == "" {
		t.Fatalf("tanpa oldPassword: %d %v", code, out)
	}
	// oldPassword kosong sama dengan tidak dikirim.
	if code, out := e.send("PATCH", opUserPath+id, map[string]any{"password": opNewPw, "oldPassword": ""}, tok); code != 400 || opFieldMsg(out, "oldPassword") == "" {
		t.Fatalf("oldPassword kosong: %d %v", code, out)
	}
	// Bukan teks → 400 pada field yang sama.
	if code, out := e.send("PATCH", opUserPath+id, map[string]any{"password": opNewPw, "oldPassword": 12345}, tok); code != 400 || opFieldMsg(out, "oldPassword") == "" {
		t.Fatalf("oldPassword bukan teks: %d %v", code, out)
	}
	loginUser(e, "rani@contoh.id", opOwnerPw)
}

func TestOldPasswordWrongThenRateLimited(t *testing.T) {
	e, _, id, _ := opEnv(t)
	tok := bearer(loginUser(e, "rani@contoh.id", opOwnerPw)["token"].(string))

	// Lima percobaan salah (batas login) → 400 per field oldPassword.
	for i := 1; i <= 5; i++ {
		code, out := e.send("PATCH", opUserPath+id, map[string]any{"password": opNewPw, "oldPassword": "salah-salah-" + string(rune('a'+i))}, tok)
		if code != 400 || opFieldMsg(out, "oldPassword") == "" {
			t.Fatalf("percobaan salah #%d: %d %v", i, code, out)
		}
	}
	// Setelah batas: 429 + Retry-After, walau kali ini passwordnya benar.
	code, out := e.send("PATCH", opUserPath+id, map[string]any{"password": opNewPw, "oldPassword": opOwnerPw}, tok)
	if code != 429 {
		t.Fatalf("setelah batas: %d %v", code, out)
	}
	if d, _ := out["data"].(map[string]any); d["retryAfter"] == nil {
		t.Fatalf("retryAfter hilang: %v", out)
	}
	// Password tidak berubah selama dibatasi.
	loginUser(e, "rani@contoh.id", opOwnerPw)
}

func TestOldPasswordCorrectChangesPasswordAndRevokesOtherSessions(t *testing.T) {
	e, _, id, bayuID := opEnv(t)
	phone := loginUser(e, "rani@contoh.id", opOwnerPw)
	laptop := loginUser(e, "rani@contoh.id", opOwnerPw)
	bayu := loginUser(e, "bayu@contoh.id", opBayuPw)
	_ = bayuID

	code, out := e.send("PATCH", opUserPath+id, map[string]any{"password": opNewPw, "passwordConfirm": opNewPw, "oldPassword": opOwnerPw}, bearer(laptop["token"].(string)))
	if code != 200 {
		t.Fatalf("ganti password: %d %v", code, out)
	}
	if code, out := e.send("GET", "/api/collections/users/sessions", nil, bearer(phone["token"].(string))); code != 401 || reason(out) != "revoked" {
		t.Fatalf("sesi lain harus dicabut: %d %v", code, out)
	}
	if code, _ := e.send("GET", "/api/collections/users/sessions", nil, bearer(laptop["token"].(string))); code != 200 {
		t.Fatalf("sesi pemanggil harus tetap: %d", code)
	}
	if code, _ := e.send("GET", "/api/collections/users/sessions", nil, bearer(bayu["token"].(string))); code != 200 {
		t.Fatalf("akun lain tidak boleh ikut: %d", code)
	}
	if code, _, _ := e.postRaw(usersLogin, map[string]any{"identity": "rani@contoh.id", "password": opOwnerPw}); code == 200 {
		t.Fatal("password lama masih berlaku")
	}
	loginUser(e, "rani@contoh.id", opNewPw)
}

func TestOldPasswordRequiredForEmailChange(t *testing.T) {
	e, _, id, _ := opEnv(t)
	tok := bearer(loginUser(e, "rani@contoh.id", opOwnerPw)["token"].(string))

	if code, out := e.send("PATCH", opUserPath+id, map[string]any{"email": "baru@contoh.id"}, tok); code != 400 || opFieldMsg(out, "oldPassword") == "" {
		t.Fatalf("ganti email tanpa oldPassword: %d %v", code, out)
	}
	if code, out := e.send("PATCH", opUserPath+id, map[string]any{"email": "baru@contoh.id", "oldPassword": "salah-salah-1"}, tok); code != 400 || opFieldMsg(out, "oldPassword") == "" {
		t.Fatalf("ganti email, oldPassword salah: %d %v", code, out)
	}
	// Email yang sama persis atau beda huruf besar-kecil saja tidak butuh oldPassword (selaras F-02).
	for _, same := range []string{"rani@contoh.id", "Rani@Contoh.ID"} {
		if code, out := e.send("PATCH", opUserPath+id, map[string]any{"email": same}, tok); code != 200 {
			t.Fatalf("email tidak berubah (%s): %d %v", same, code, out)
		}
	}
	code, out := e.send("PATCH", opUserPath+id, map[string]any{"email": "baru@contoh.id", "oldPassword": opOwnerPw}, tok)
	if code != 200 || out["email"] != "baru@contoh.id" {
		t.Fatalf("ganti email dengan oldPassword: %d %v", code, out)
	}
	// Ganti email tidak mengganti password dan tidak mencabut sesi pemanggil.
	loginUser(e, "baru@contoh.id", opOwnerPw)
}

func TestOldPasswordNotRequiredForSuperuserOrOtherFields(t *testing.T) {
	e, suTok, id, _ := opEnv(t)
	tok := bearer(loginUser(e, "rani@contoh.id", opOwnerPw)["token"].(string))

	// Field lain: tanpa oldPassword tetap jalan.
	if code, out := e.send("PATCH", opUserPath+id, map[string]any{"name": "Rani"}, tok); code != 200 {
		t.Fatalf("ubah nama: %d %v", code, out)
	}
	// Superuser: ganti email dan password tanpa oldPassword.
	if code, out := e.send("PATCH", opUserPath+id, map[string]any{"email": "rani2@contoh.id"}, bearer(suTok)); code != 200 {
		t.Fatalf("superuser ganti email: %d %v", code, out)
	}
	if code, out := e.send("PATCH", opUserPath+id, map[string]any{"password": opNewPw, "passwordConfirm": opNewPw}, bearer(suTok)); code != 200 {
		t.Fatalf("superuser ganti password: %d %v", code, out)
	}
	loginUser(e, "rani2@contoh.id", opNewPw)
}

func TestOldPasswordNeverEchoed(t *testing.T) {
	e, _, id, _ := opEnv(t)
	tok := bearer(loginUser(e, "rani@contoh.id", opOwnerPw)["token"].(string))

	secret := "rahasia123"
	for _, c := range []struct {
		name string
		body map[string]any
	}{
		{"berhasil", map[string]any{"password": opNewPw, "oldPassword": secret}},
		{"salah", map[string]any{"password": opNewPw, "oldPassword": "salah-salah-1"}},
		{"tanpa perubahan sensitif", map[string]any{"name": "Rani", "oldPassword": secret}},
	} {
		code, out := e.send("PATCH", opUserPath+id, c.body, tok)
		raw, _ := json.Marshal(out)
		if strings.Contains(string(raw), "salah-salah-1") || (code == 200 && strings.Contains(strings.ToLower(string(raw)), "oldpassword")) {
			t.Errorf("%s: oldPassword muncul di respons (%d): %s", c.name, code, raw)
		}
		if c.name == "berhasil" && code != 200 {
			t.Fatalf("berhasil: %d %v", code, out)
		}
		// Setelah sukses password berubah; sesi pemanggil tetap berlaku untuk percobaan berikut.
	}
	// Nilai tidak tersimpan: tidak ada kolom oldPassword dan hash tidak memuat teks aslinya.
	var hash string
	if err := e.pool.QueryRow(t.Context(), `SELECT password_hash FROM users WHERE id::text = $1`, id).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(hash, secret) || strings.Contains(hash, opNewPw) {
		t.Error("hash memuat password mentah")
	}
}

// Pemanggil yang bukan pemilik tetapi lolos rule update (rule kustom) tetap wajib oldPassword milik akun
// TARGET; password miliknya sendiri tidak cukup.
func TestOldPasswordNonOwnerPassingRule(t *testing.T) {
	e, suTok, raniID, _ := opEnv(t)
	if code, out := e.send("PATCH", "/api/admin/collections/users/rules", map[string]any{"rules": map[string]any{
		"view": "@request.auth.id != ''", "update": "@request.auth.id != ''"}}, bearer(suTok)); code != 200 {
		t.Fatalf("rules: %d %v", code, out)
	}
	bayu := bearer(loginUser(e, "bayu@contoh.id", opBayuPw)["token"].(string))
	if code, out := e.send("PATCH", opUserPath+raniID, map[string]any{"password": opNewPw}, bayu); code != 400 || opFieldMsg(out, "oldPassword") == "" {
		t.Fatalf("non-pemilik tanpa oldPassword: %d %v", code, out)
	}
	// Password milik pemanggil sendiri tidak cukup: yang dicek adalah password akun target.
	if code, out := e.send("PATCH", opUserPath+raniID, map[string]any{"email": "dibajak@contoh.id", "oldPassword": opBayuPw}, bayu); code != 400 || opFieldMsg(out, "oldPassword") == "" {
		t.Fatalf("non-pemilik, oldPassword = password sendiri: %d %v", code, out)
	}
	loginUser(e, "rani@contoh.id", opOwnerPw)
	// Hanya yang tahu password akun target (praktis pemilik) yang lolos.
	if code, out := e.send("PATCH", opUserPath+raniID, map[string]any{"email": "rani3@contoh.id", "oldPassword": opOwnerPw}, bayu); code != 200 {
		t.Fatalf("non-pemilik dengan password target: %d %v", code, out)
	}
}

// Pemanggil yang ditolak rule update tidak boleh dijadikan oracle password: jawabannya tetap 404/403
// dan tidak memuat galat oldPassword, walau oldPassword yang dikirim benar atau salah.
func TestOldPasswordNoOracleWhenRuleDenies(t *testing.T) {
	e, _, raniID, _ := opEnv(t)
	bayu := bearer(loginUser(e, "bayu@contoh.id", opBayuPw)["token"].(string))
	for _, old := range []string{opOwnerPw, "salah-salah-1", ""} {
		body := map[string]any{"password": opNewPw}
		if old != "" {
			body["oldPassword"] = old
		}
		code, out := e.send("PATCH", opUserPath+raniID, body, bayu)
		if code != 404 && code != 403 {
			t.Fatalf("rule menolak, oldPassword=%q: %d %v", old, code, out)
		}
		if opFieldMsg(out, "oldPassword") != "" {
			t.Fatalf("oracle oldPassword bocor: %v", out)
		}
	}
	loginUser(e, "rani@contoh.id", opOwnerPw)
}
