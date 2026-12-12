package api_test

import (
	"context"
	"os"
	"regexp"
	"testing"
)

// Temuan audit #192 (OWASP API5/API6): pengguna yang sudah terverifikasi tidak boleh mengganti
// email ke alamat yang belum dibuktikannya sambil tetap `verified = true`; rule seperti
// `@request.auth.verified = true` akan bisa dilewati.
func TestEmailChangeResetsVerified(t *testing.T) {
	e := newEnv(t)
	if code, out := e.do("PATCH", "/api/admin/collections/users/rules", map[string]any{"rules": map[string]any{
		"create": "@public", "view": "id = @request.auth.id", "update": "id = @request.auth.id",
	}}); code != 200 {
		t.Fatalf("rule: %d %v", code, out)
	}
	code, out := e.do("POST", usersRecords, map[string]any{"email": "rani@contoh.id", "password": "rahasia123", "passwordConfirm": "rahasia123", "verified": true})
	if code != 200 && code != 201 {
		t.Fatalf("buat: %d %v", code, out)
	}
	id, _ := out["id"].(string)
	verified := func() bool {
		var v bool
		if err := e.pool.QueryRow(context.Background(), `SELECT verified FROM users WHERE id::text = $1`, id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if !verified() {
		t.Fatal("prasyarat: akun harus terverifikasi")
	}

	// Mengubah field lain tidak mengubah verified.
	if code, out := e.as(id, "PATCH", usersRecords+"/"+id, map[string]any{"name": "Rani B"}); code != 200 {
		t.Fatalf("ubah nama: %d %v", code, out)
	}
	if !verified() {
		t.Fatal("ubah nama mereset verified")
	}
	// Mengirim email yang sama (beda huruf besar tetap alamat berbeda di body) tidak mereset.
	if code, out := e.as(id, "PATCH", usersRecords+"/"+id, map[string]any{"email": "rani@contoh.id"}); code != 200 {
		t.Fatalf("email sama: %d %v", code, out)
	}
	if !verified() {
		t.Fatal("email yang sama mereset verified")
	}

	// Ganti email oleh pemilik wajib oldPassword (F-04); tanpa itu 400 dan tidak ada yang berubah.
	if code, out := e.as(id, "PATCH", usersRecords+"/"+id, map[string]any{"email": "ceo@perusahaan.id"}); code != 400 {
		t.Fatalf("ganti email tanpa oldPassword: %d %v", code, out)
	}
	if !verified() {
		t.Fatal("penolakan tanpa oldPassword mengubah verified")
	}
	code, out = e.as(id, "PATCH", usersRecords+"/"+id, map[string]any{"email": "ceo@perusahaan.id", "oldPassword": "rahasia123"})
	if code != 200 {
		t.Fatalf("ganti email: %d %v", code, out)
	}
	if verified() || out["verified"] != false {
		t.Fatalf("email baru harus tidak terverifikasi: db=%v respons=%v", verified(), out["verified"])
	}
}

// Inventaris OWASP API1/API5 (#192): SETIAP route admin yang terdaftar di server.go (diambil dari
// sumbernya, jadi route baru otomatis ikut diperiksa) menolak anonim dengan 401 dan pengguna biasa
// dengan 403 sebelum handler berjalan. Satu-satunya pengecualian adalah setup superuser pertama.
func TestEveryAdminRouteRequiresSuperuser(t *testing.T) {
	src, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`admin\.HandleFunc\("([A-Z]+) (/api/admin/[^"]+)"`)
	matches := re.FindAllStringSubmatch(string(src), -1)
	if len(matches) < 50 {
		t.Fatalf("hanya %d route admin ditemukan di server.go; pola pencarian perlu diperbarui", len(matches))
	}
	e := newJWTEnv(t)
	seedSuperuser(e, "admin@contoh.id", "Kancil-12345-aman")
	seedUser(e, "rani@contoh.id", "rahasia123")
	u := loginUser(e, "rani@contoh.id", "rahasia123")["token"].(string)
	id := "11111111-1111-1111-1111-111111111111"
	for _, m := range matches {
		path := regexp.MustCompile(`\{[a-z]+\}`).ReplaceAllString(m[2], id)
		if code, _ := e.send(m[1], path, map[string]any{}, nil); code != 401 {
			t.Errorf("%s %s anonim: %d (harus 401)", m[1], path, code)
		}
		if code, _ := e.send(m[1], path, map[string]any{}, bearer(u)); code != 403 {
			t.Errorf("%s %s pengguna biasa: %d (harus 403)", m[1], path, code)
		}
	}
}
