package cli

import (
	"strings"
	"testing"
)

func TestProxyWarning(t *testing.T) {
	cases := []struct {
		env, url string
		trusted  bool
		warn     bool
	}{
		{"production", "https://api.contoh.id", false, true},
		{"production", "https://api.contoh.id", true, false},
		{"production", "http://api.contoh.id", false, false},
		{"production", "", false, false},
		{"dev", "https://api.contoh.id", false, false},
	}
	for _, c := range cases {
		got := proxyWarning(c.env, c.url, c.trusted)
		if (got != "") != c.warn {
			t.Errorf("env=%s url=%q trusted=%v: %q", c.env, c.url, c.trusted, got)
		}
		if c.warn && !strings.Contains(got, "KANCIL_TRUSTED_PROXIES") {
			t.Errorf("peringatan tidak menyebut setelannya: %q", got)
		}
	}
}
