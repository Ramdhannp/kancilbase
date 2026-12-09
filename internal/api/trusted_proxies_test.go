package api_test

import (
	"net/http/httptest"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/clientip"
)

// behindProxy memasang daftar proxy tepercaya pada server uji. Klien uji terhubung dari 127.0.0.1.
func (e *testEnv) behindProxy(cidrs string) {
	e.t.Helper()
	res, err := clientip.Parse(cidrs)
	if err != nil {
		e.t.Fatal(err)
	}
	e.api.TrustedProxies = res
	e.srv = httptest.NewServer(e.api.Handler())
	e.t.Cleanup(e.srv.Close)
}

func (e *testEnv) loginFrom(ip, email, password string) int {
	e.t.Helper()
	code, _ := e.send("POST", suLogin, map[string]any{"email": email, "password": password}, map[string]string{"X-Forwarded-For": ip})
	return code
}

// Di belakang proxy tepercaya, rate limit login membedakan klien lewat X-Forwarded-For: klien yang sudah
// terkunci tidak mengunci klien lain, walau keduanya datang dari alamat proxy yang sama.
func TestLoginRateLimitSeparatesClientsBehindTrustedProxy(t *testing.T) {
	e := newEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	e.behindProxy("127.0.0.0/8,::1/128")

	for range 5 {
		if code := e.loginFrom("198.51.100.1", "admin@contoh.id", "salah"); code != 400 {
			t.Fatalf("gagal login: %d", code)
		}
	}
	if code := e.loginFrom("198.51.100.1", "admin@contoh.id", "kancil12345"); code != 429 {
		t.Fatalf("klien A seharusnya terkunci: %d", code)
	}
	// Klien B (alamat lain, email sama) tidak terdampak dan bisa login.
	if code := e.loginFrom("198.51.100.2", "admin@contoh.id", "salah"); code != 400 {
		t.Fatalf("klien B ikut terkunci: %d", code)
	}
	if code := e.loginFrom("198.51.100.2", "admin@contoh.id", "kancil12345"); code != 200 {
		t.Fatalf("klien B tidak bisa login: %d", code)
	}
	// Klien yang memalsukan entri kiri tidak lolos: yang dihitung entri paling kanan yang bukan proxy.
	if code := e.loginFrom("203.0.113.77, 198.51.100.1", "admin@contoh.id", "kancil12345"); code != 429 {
		t.Fatalf("pemalsuan entri kiri melewati pembatas: %d", code)
	}
}

// Tanpa setelan (bawaan) atau dari klien yang bukan proxy tepercaya, X-Forwarded-For diabaikan: mengganti-ganti
// header tidak melewati pembatas, semua request dihitung sebagai satu alamat.
func TestLoginRateLimitIgnoresSpoofedForwardedFor(t *testing.T) {
	for name, cidrs := range map[string]string{"tanpa setelan": "", "klien bukan proxy tepercaya": "10.0.0.0/8"} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			seedSuperuser(e, "admin@contoh.id", "kancil12345")
			if cidrs != "" {
				e.behindProxy(cidrs)
			}
			for i := range 5 {
				if code := e.loginFrom("198.51.100."+string(rune('1'+i)), "admin@contoh.id", "salah"); code != 400 {
					t.Fatalf("gagal login %d: %d", i, code)
				}
			}
			if code := e.loginFrom("198.51.100.99", "admin@contoh.id", "kancil12345"); code != 429 {
				t.Fatalf("header palsu melewati pembatas: %d", code)
			}
		})
	}
}

// Alamat yang tercatat di sesi/log mengikuti alamat klien, dan skema URL contoh API mengikuti X-Forwarded-Proto.
func TestTrustedProxyAddressAndSchemeInRecordsAndURLs(t *testing.T) {
	e := newJWTEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	e.behindProxy("127.0.0.0/8")
	if code := e.loginFrom("198.51.100.5", "admin@contoh.id", "kancil12345"); code != 200 {
		t.Fatalf("login: %d", code)
	}
	var ip string
	if err := e.pool.QueryRow(t.Context(), `SELECT ip FROM _sessions ORDER BY created_at DESC LIMIT 1`).Scan(&ip); err != nil {
		t.Fatal(err)
	}
	if ip != "198.51.100.5" {
		t.Fatalf("ip sesi = %q", ip)
	}

	su := login(e, "admin@contoh.id", "kancil12345")
	if code, out := e.send("POST", "/api/admin/collections", map[string]any{"name": "catatan"}, bearer(su["token"].(string))); code != 201 {
		t.Fatalf("buat collection: %d %v", code, out)
	}
	hdr := bearer(su["token"].(string))
	hdr["X-Forwarded-Proto"] = "https"
	code, out := e.send("GET", "/api/admin/collections/catatan/api-preview", nil, hdr)
	if code != 200 {
		t.Fatalf("api-preview: %d %v", code, out)
	}
	if base, _ := out["baseUrl"].(string); len(base) < 8 || base[:8] != "https://" {
		t.Fatalf("baseUrl = %q, mau skema https", out["baseUrl"])
	}
}
