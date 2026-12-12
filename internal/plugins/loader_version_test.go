package plugins

import "testing"

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"1.2.0", "1.1.9", true},
		{"1.1.9", "1.2.0", false},
		{"2.0.0", "1.99.99", true},
		{"1.10.0", "1.9.0", true}, // angka, bukan teks
		{"1.0.0", "1.0.0", false},
		{"1.0.0", "1.0.0-rc.1", true},
		{"1.0.0-rc.1", "1.0.0", false},
		{"1.0.0-rc.2", "1.0.0-rc.1", true},
		{"1.0.0-rc.1", "1.0.0-rc.1", false},
		{"1.0.0+build.5", "1.0.0", false},
		{"1.0.0", "1.0.0+build.5", false},
		{"99999999999999999999.0.0", "1.0.0", true}, // di luar uint64
		{"99999999999999999999.0.0", "99999999999999999998.0.0", true},
		{"bukan", "1.0.0", false},
		{"1.0.0", "bukan", false},
	} {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
