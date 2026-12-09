package cli

import (
	"net"
	"strings"
	"testing"
)

func TestBaseURL(t *testing.T) {
	cases := map[string]string{
		"0.0.0.0:8090":   "http://localhost:8090",
		"[::]:8090":      "http://localhost:8090",
		"127.0.0.1:9000": "http://127.0.0.1:9000",
	}
	for in, want := range cases {
		addr, _ := net.ResolveTCPAddr("tcp", in)
		if got := baseURL("", addr); got != want {
			t.Errorf("%s: %s, mau %s", in, got, want)
		}
	}
	addr, _ := net.ResolveTCPAddr("tcp", "0.0.0.0:8090")
	if got := baseURL("https://api.contoh.id/", addr); got != "https://api.contoh.id" {
		t.Errorf("public url: %s", got)
	}
}

func TestPrintStartup(t *testing.T) {
	var b strings.Builder
	printStartup(&b, startupInfo{Version: "v0.1.0", Env: "dev", BaseURL: "http://localhost:8090", NeedsSetup: true,
		MigrationsDir: "./migrations", Pending: 2, HooksDir: "./kb_hooks", Hooks: 3, Watching: true, Postgres: "lokal, data di ./kb_data"})
	out := b.String()
	for _, want := range []string{
		"KancilBase v0.1.0 berjalan (mode dev)",
		"Admin UI   http://localhost:8090/_/",
		"REST API   http://localhost:8090/api/",
		"Belum ada superuser",
		"kancil superuser create",
		"2 tertunda: kancil migrate up",
		"3 file, dimuat ulang otomatis",
		"Postgres   lokal, data di ./kb_data",
		"CORS       nonaktif",
		"Ctrl+C",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("tanpa %q:\n%s", want, out)
		}
	}
	b.Reset()
	printStartup(&b, startupInfo{Version: "v0.1.0", Env: "production", BaseURL: "https://api.contoh.id", Pending: 0,
		CORS: "https://app.contoh.id", TrustedProxies: "10.0.0.0/8,127.0.0.1/32"})
	out = b.String()
	for _, want := range []string{"CORS       https://app.contoh.id", "Proxy      10.0.0.0/8, 127.0.0.1/32 dipercaya"} {
		if !strings.Contains(out, want) {
			t.Errorf("tanpa %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "superuser") || strings.Contains(out, "Postgres ") || !strings.Contains(out, "tidak aktif") || !strings.Contains(out, "semua sudah dijalankan") {
		t.Errorf("production:\n%s", out)
	}
}
