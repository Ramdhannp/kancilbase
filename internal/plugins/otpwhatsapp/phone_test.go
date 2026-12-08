package otpwhatsapp

import (
	"regexp"
	"strings"
	"testing"
)

func TestNormalizePhone(t *testing.T) {
	for in, want := range map[string]string{
		"081234567890":      "+6281234567890",
		"+6281234567890":    "+6281234567890",
		"6281234567890":     "+6281234567890",
		"006281234567890":   "+6281234567890",
		" 0812-3456 7890 ":  "+6281234567890",
		"(0812) 3456.7890":  "+6281234567890",
		"+1 (415) 555-2671": "+14155552671",
		"+44 20 7946 0958":  "+442079460958",
		"0812345678":        "+62812345678",
	} {
		got, err := normalizePhone(in)
		if err != nil || got != want {
			t.Errorf("normalizePhone(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", " ", "abc", "0812abc", "+", "+0812345678", "12345678", "81234567890", "+62", "0812345",
		"+6281234567890123456", "08123456789012345678901234567890123", "++6281234567890",
		"62+81234567890", "0812 3456\n7890", "０８１２３４５６７８９０", "+62-0812345678-x", "0000000000",
	} {
		if got, err := normalizePhone(in); err == nil {
			t.Errorf("normalizePhone(%q) = %q; harus ditolak", in, got)
		}
	}
}

func TestMaskPhoneMatchesDatabaseConstraintAndHidesDigits(t *testing.T) {
	re := regexp.MustCompile(`^\+[0-9]{2,7}\*{3,8}[0-9]{2,4}$`)
	for n := 8; n <= 15; n++ {
		d := strings.Repeat("9", 0) + "6" + strings.Repeat("1", n-1)
		got := maskPhone("+" + d)
		if !re.MatchString(got) {
			t.Fatalf("n=%d: %q tidak lolos constraint", n, got)
		}
		shown := len(got) - len("+") - len("****")
		if hidden := n - shown; hidden < 4 {
			t.Errorf("n=%d: %q hanya menyembunyikan %d digit", n, got, hidden)
		}
		if strings.Contains(got, d) {
			t.Errorf("n=%d: nomor lengkap bocor", n)
		}
	}
	if got := maskPhone("+6285712342681"); got != "+62857****2681" {
		t.Errorf("contoh PRD: %q", got)
	}
	if got := maskPhone("+6281234567890"); got != "+62812****7890" {
		t.Errorf("%q", got)
	}
}
