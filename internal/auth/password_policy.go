package auth

import (
	"bufio"
	_ "embed"
	"strings"
	"sync"
	"unicode"
)

//go:embed common_passwords.txt
var commonPasswordsRaw string

var (
	commonOnce sync.Once
	common     map[string]bool
)

func commonPasswords() map[string]bool {
	commonOnce.Do(func() {
		common = map[string]bool{}
		sc := bufio.NewScanner(strings.NewReader(commonPasswordsRaw))
		for sc.Scan() {
			if w := strings.TrimSpace(sc.Text()); w != "" && !strings.HasPrefix(w, "#") {
				common[w] = true
			}
		}
	})
	return common
}

// isCommonPassword true bila password (tanpa membedakan huruf besar/kecil) ada di daftar password
// umum, atau berupa entri umum sepanjang ≥ 6 karakter dengan angka/tanda baca di belakangnya
// ("qwerty!!", "Password2024").
func isCommonPassword(password string) bool {
	set := commonPasswords()
	lower := strings.ToLower(password)
	if set[lower] {
		return true
	}
	root := strings.TrimRightFunc(lower, func(r rune) bool { return unicode.IsDigit(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) })
	return len(root) >= 6 && root != lower && set[root]
}

// PasswordIssues alasan password ditolak (kosong = boleh). Satu kebijakan untuk pengguna biasa
// dan superuser (pendaftaran, setup, ganti, dan reset password):
//
//   - minimal MinPasswordLen karakter dan tidak melebihi MaxPasswordBytes;
//   - tidak sama dengan atau mengandung email, atau bagian depan email (sebelum @) bila ≥ 3 karakter;
//   - tidak ada di daftar password umum yang ditanam di binary;
//   - bukan satu karakter yang diulang.
//
// Pesannya sama dengan pemeriksaan di admin UI (lib/auth.ts checkPassword). email boleh kosong bila
// belum diketahui.
func PasswordIssues(password, email string) []string {
	var issues []string
	if len([]rune(password)) < MinPasswordLen {
		issues = append(issues, "Minimal 10 karakter.")
	}
	if len(password) > MaxPasswordBytes {
		issues = append(issues, "Password terlalu panjang.")
	}
	lowerPw, lowerEmail := strings.ToLower(password), strings.ToLower(strings.TrimSpace(email))
	local, _, _ := strings.Cut(lowerEmail, "@")
	if (lowerEmail != "" && strings.Contains(lowerPw, lowerEmail)) || (len(local) >= 3 && strings.Contains(lowerPw, local)) {
		issues = append(issues, "Jangan memakai bagian dari email.")
	}
	if isCommonPassword(password) {
		issues = append(issues, "Password terlalu umum. Pilih yang lebih unik.")
	}
	if r := []rune(password); len(r) > 1 && strings.Count(password, string(r[0])) == len(r) {
		issues = append(issues, "Jangan satu karakter berulang.")
	}
	return issues
}
