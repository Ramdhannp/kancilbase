package auth

import (
	"strings"
	"testing"
)

func TestPasswordPolicy(t *testing.T) {
	const email = "rani.putri@contoh.id"
	cases := []struct {
		name, password string
		want           string // potongan pesan yang diharapkan; "" = lolos
	}{
		{"valid", "Tembok-Biru-48!", ""},
		{"pendek", "Ab1!xyz", "Minimal 10"},
		{"persis 10", "Zq8!kmw2Lp", ""},
		{"sama dengan email", "rani.putri@contoh.id", "email"},
		{"mengandung email", "xx-rani.putri@contoh.id-xx", "email"},
		{"mengandung bagian depan email", "Sebelum-rani.putri-48", "email"},
		{"bagian depan email huruf besar", "RANI.PUTRI-abc-123", "email"},
		{"umum", "password123", "umum"},
		{"umum huruf besar", "PassWord1234", "umum"},
		{"umum + angka belakang", "qwerty!!2024", "umum"},
		{"umum indonesia", "bismillah123", "umum"},
		{"umum persis 10+", "1234567890", "umum"},
		{"berulang", "aaaaaaaaaaaa", "berulang"},
		{"terlalu panjang", strings.Repeat("x1", MaxPasswordBytes), "panjang"},
	}
	for _, c := range cases {
		issues := PasswordIssues(c.password, email)
		got := strings.Join(issues, " | ")
		if c.want == "" && len(issues) != 0 || c.want != "" && !strings.Contains(got, c.want) {
			t.Errorf("%s: %q → %q, mau %q", c.name, c.password, got, c.want)
		}
	}
	// Tanpa email (belum diketahui): pemeriksaan email dilewati, lainnya tetap.
	if got := PasswordIssues("Tembok-Biru-48!", ""); len(got) != 0 {
		t.Errorf("tanpa email: %v", got)
	}
	if got := PasswordIssues("password123", ""); len(got) == 0 {
		t.Error("password umum harus ditolak walau email kosong")
	}
	// Bagian depan email yang pendek (<3) tidak menolak password lain.
	if got := PasswordIssues("Tembok-ab-Biru-48", "ab@contoh.id"); len(got) != 0 {
		t.Errorf("local pendek: %v", got)
	}
}

func TestCommonPasswordListSane(t *testing.T) {
	set := commonPasswords()
	if len(set) < 100 {
		t.Fatalf("daftar terlalu kecil: %d", len(set))
	}
	for w := range set {
		if w != strings.ToLower(w) || strings.TrimSpace(w) != w || w == "" {
			t.Errorf("entri tidak dinormalisasi: %q", w)
		}
	}
	if MinPasswordLen != SuperuserMinPassword {
		t.Error("pengguna dan superuser harus memakai panjang minimum yang sama")
	}
}
