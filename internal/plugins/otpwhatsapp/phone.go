package otpwhatsapp

import (
	"errors"
	"strings"
)

var errPhone = errors.New("nomor telepon tidak valid")

// normalizePhone mengubah nomor ke bentuk E.164 (+<kode negara><nomor>). Spasi, tanda hubung, titik,
// dan tanda kurung dibuang. Awalan "0" dianggap nomor Indonesia (+62); "62…" dianggap sudah memuat
// kode negara; selain itu wajib diawali "+". Hasil 9–15 digit.
func normalizePhone(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 32 {
		return "", errPhone
	}
	var b strings.Builder
	for i, r := range raw {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '+' && i == 0:
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '.' || r == '(' || r == ')':
		default:
			return "", errPhone
		}
	}
	s := b.String()
	switch {
	case strings.HasPrefix(s, "+"):
		s = s[1:]
	case strings.HasPrefix(s, "00"):
		s = s[2:]
	case strings.HasPrefix(s, "0"):
		s = "62" + s[1:]
	case strings.HasPrefix(s, "62"):
	default:
		return "", errPhone
	}
	if len(s) < 9 || len(s) > 15 || s[0] == '0' {
		return "", errPhone
	}
	return "+" + s, nil
}

// maskPhone menyamarkan nomor E.164 sesuai constraint _otp_logs.phone_masked
// (`^\+[0-9]{2,7}\*{3,8}[0-9]{2,4}$`) dan selalu menyembunyikan minimal empat digit tengah.
func maskPhone(e164 string) string {
	d := strings.TrimPrefix(e164, "+")
	n := len(d)
	last := 4
	if n < 10 {
		last = 2
	}
	prefix := n - last - 4
	if prefix > 5 {
		prefix = 5
	}
	if prefix < 2 {
		prefix = 2
	}
	return "+" + d[:prefix] + "****" + d[n-last:]
}
