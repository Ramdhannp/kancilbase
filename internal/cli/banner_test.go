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
		"Belum ada superuser. Buka http://localhost:8090/_/ untuk membuatnya.",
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

// Pada `kancil dev` (Postgres tertanam) DSN tidak dicetak, padahal `kancil superuser create`
// butuh DATABASE_URL: banner tidak boleh menyarankan perintah yang tidak bisa langsung dijalankan.
func TestPrintStartupSuperuserHint(t *testing.T) {
	render := func(si startupInfo) string {
		var b strings.Builder
		si.Version, si.BaseURL, si.Pending = "v1", "http://localhost:8090", 0
		printStartup(&b, si)
		return b.String()
	}
	const local = "lokal, data di ./kb_data"
	for name, si := range map[string]startupInfo{
		"dev":              {Env: "dev", NeedsSetup: true, Postgres: local},
		"dev dengan token": {Env: "dev", NeedsSetup: true, SetupToken: true, Postgres: local},
	} {
		out := render(si)
		if !strings.Contains(out, "Belum ada superuser. Buka http://localhost:8090/_/") {
			t.Errorf("%s: tanpa petunjuk admin UI:\n%s", name, out)
		}
		if strings.Contains(out, "kancil superuser create") || strings.Contains(out, "DATABASE_URL") || strings.Contains(out, "postgres://") {
			t.Errorf("%s: saran CLI/DSN tak semestinya muncul:\n%s", name, out)
		}
	}
	if out := render(startupInfo{Env: "dev", NeedsSetup: true, SetupToken: true, Postgres: local}); !strings.Contains(out, EnvSetupToken) {
		t.Errorf("token setup harus tetap disebut:\n%s", out)
	}
	// DATABASE_URL sendiri (serve, atau dev dengan DATABASE_URL): CLI tetap berlaku.
	for name, si := range map[string]startupInfo{
		"serve":       {Env: "dev", NeedsSetup: true},
		"serve+token": {Env: "production", NeedsSetup: true, SetupToken: true},
	} {
		if out := render(si); !strings.Contains(out, "kancil superuser create --email") {
			t.Errorf("%s: tanpa saran CLI:\n%s", name, out)
		}
	}
	// Sudah ada superuser: tidak ada petunjuk sama sekali.
	if out := render(startupInfo{Env: "dev", Postgres: local}); strings.Contains(out, "superuser") {
		t.Errorf("superuser sudah ada:\n%s", out)
	}
}

func TestPrintStartupSetupWarning(t *testing.T) {
	render := func(si startupInfo) string {
		var b strings.Builder
		si.Version, si.BaseURL = "v1", "https://api.contoh.id"
		printStartup(&b, si)
		return b.String()
	}
	// Production, tanpa superuser, tanpa token: peringatan tegas berisi cara memakai CLI.
	si := startupInfo{Env: "production", NeedsSetup: true}
	out := render(si)
	for _, want := range []string{"PERINGATAN", "KANCIL_SETUP_TOKEN", "mengambil alih", "kancil superuser create --email"} {
		if !strings.Contains(out, want) {
			t.Errorf("tanpa %q:\n%s", want, out)
		}
	}
	if !si.setupUnprotected() {
		t.Error("harus dianggap tidak terlindungi")
	}
	// Dengan token, di dev, atau setelah ada superuser: tidak ada peringatan.
	for name, si := range map[string]startupInfo{
		"token":     {Env: "production", NeedsSetup: true, SetupToken: true},
		"dev":       {Env: "dev", NeedsSetup: true},
		"superuser": {Env: "production", NeedsSetup: false},
	} {
		if out := render(si); strings.Contains(out, "PERINGATAN") || si.setupUnprotected() {
			t.Errorf("%s: peringatan tak semestinya:\n%s", name, out)
		}
	}
	if out := render(startupInfo{Env: "production", NeedsSetup: true, SetupToken: true}); !strings.Contains(out, "token setup") {
		t.Errorf("petunjuk token:\n%s", out)
	}
}

func TestSetupTokenEnv(t *testing.T) {
	for token, wantErr := range map[string]bool{"": false, "pendek": true, "0123456789abcdef": false} {
		a := &App{Getenv: func(k string) (string, bool) {
			if k == EnvSetupToken && token != "" {
				return token, true
			}
			return "", false
		}}
		got, err := a.setupToken()
		if (err != nil) != wantErr || (err == nil && got != token) {
			t.Errorf("token %q: %q, %v", token, got, err)
		}
	}
}

func TestMetricsTokenEnv(t *testing.T) {
	for token, wantErr := range map[string]bool{"": false, "abc123": true, "0123456789abcdef": false} {
		a := &App{Getenv: func(k string) (string, bool) {
			if k == EnvMetricsToken && token != "" {
				return token, true
			}
			return "", false
		}}
		got, err := a.metricsToken()
		if (err != nil) != wantErr || (err == nil && got != token) {
			t.Errorf("token %q: %q, %v", token, got, err)
		}
		if err != nil && (!strings.Contains(err.Error(), EnvMetricsToken) || strings.Contains(err.Error(), token)) {
			t.Errorf("pesan galat harus menyebut variabel, bukan nilainya: %v", err)
		}
	}
}

func TestPrintStartupMetricsLine(t *testing.T) {
	render := func(metrics bool) string {
		var b strings.Builder
		printStartup(&b, startupInfo{Version: "v1", Env: "production", BaseURL: "https://api.contoh.id", Metrics: metrics})
		return b.String()
	}
	if out := render(false); strings.Contains(out, "Metrics") || !strings.Contains(out, "?ready=1") {
		t.Errorf("tanpa metrik:\n%s", out)
	}
	out := render(true)
	if !strings.Contains(out, "Metrics    https://api.contoh.id/api/metrics") || strings.Contains(out, "0123456789") {
		t.Errorf("dengan metrik:\n%s", out)
	}
}
