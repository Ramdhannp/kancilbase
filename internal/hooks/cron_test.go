package hooks

import (
	"strings"
	"testing"
	"time"
)

func TestParseCronAndNext(t *testing.T) {
	from := time.Date(2026, 12, 7, 10, 7, 30, 0, time.UTC) // Senin
	cases := []struct {
		expr string
		next []string
	}{
		{"0 3 * * *", []string{"2026-12-08T03:00:00Z", "2026-12-09T03:00:00Z"}},
		{"*/15 * * * 1-5", []string{"2026-12-07T10:15:00Z", "2026-12-07T10:30:00Z"}},
		{"@hourly", []string{"2026-12-07T11:00:00Z", "2026-12-07T12:00:00Z"}},
		{"0 0 * * 7", []string{"2026-12-13T00:00:00Z", "2026-12-20T00:00:00Z"}}, // 7 = Minggu
		// Tanggal dan hari sama-sama dibatasi → cukup salah satu (aturan cron standar).
		{"0 9 10 * 3", []string{"2026-12-09T09:00:00Z", "2026-12-10T09:00:00Z", "2026-12-16T09:00:00Z"}},
		{"0 0 29 2 *", []string{"2028-02-29T00:00:00Z"}},
	}
	for _, c := range cases {
		s, err := ParseCron(c.expr)
		if err != nil {
			t.Fatalf("%s: %v", c.expr, err)
		}
		at := from
		for _, want := range c.next {
			at = s.Next(at)
			if got := at.Format(time.RFC3339); got != want {
				t.Fatalf("%s: want %s got %s", c.expr, want, got)
			}
			if !s.Matches(at) {
				t.Fatalf("%s: Matches(%s) false", c.expr, want)
			}
		}
	}
	if s, _ := ParseCron("0 0 31 2 *"); !s.Next(from).IsZero() {
		t.Fatal("31 Februari tidak boleh pernah jalan")
	}
	for expr, want := range map[string]string{
		"0 25 * * 1":  "jam harus 0–23",
		"* * *":       "harus 5 kolom",
		"*/0 * * * *": "langkah menit",
		"5-1 * * * *": "terbalik",
		"a * * * *":   "tidak dikenali",
	} {
		if _, err := ParseCron(expr); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q got %v", expr, want, err)
		}
	}
}

func TestSlowWarning(t *testing.T) {
	at := time.Date(2026, 12, 7, 10, 5, 0, 0, time.UTC)
	if w := slowWarning("* * * * *", at, 50*time.Second); !strings.Contains(w, "mendekati jarak antar jadwal (1m0s)") {
		t.Fatalf("tiap menit 50 detik: %q", w)
	}
	if w := slowWarning("* * * * *", at, 10*time.Second); w != "" {
		t.Fatalf("10 detik tidak lambat: %q", w)
	}
	if w := slowWarning("0 3 * * *", at, 50*time.Second); w != "" {
		t.Fatalf("harian: %q", w)
	}
	if w := slowWarning("0 25 * * *", at, time.Hour); w != "" {
		t.Fatalf("jadwal salah: %q", w)
	}
}
