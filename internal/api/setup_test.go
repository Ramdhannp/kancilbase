package api_test

import (
	"sync"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/auth"
)

func TestSetupFirstSuperuser(t *testing.T) {
	e := newEnv(t)
	if code, out := e.anon("GET", "/api/admin/setup", nil); code != 200 || out["needsSetup"] != true {
		t.Fatalf("status awal: %d %v", code, out)
	}
	cases := []struct {
		body  map[string]any
		field string
	}{
		{map[string]any{"email": "", "password": "Kancil-12345"}, "email"},
		{map[string]any{"email": "admin@", "password": "Kancil-12345"}, "email"},
		{map[string]any{"email": "admin@contoh.id", "password": "pendek"}, "password"},
		{map[string]any{"email": "rani@contoh.id", "password": "rani-kancil-99"}, "password"},
		{map[string]any{"email": "admin@contoh.id", "password": "aaaaaaaaaaaa"}, "password"},
		{map[string]any{"email": "admin@contoh.id", "password": "Kancil-12345", "confirm": "Kancil-1234"}, "confirm"},
	}
	for _, c := range cases {
		code, out := e.anon("POST", "/api/admin/setup", c.body)
		if code != 400 || out["data"].(map[string]any)[c.field] == nil {
			t.Fatalf("%v: %d %v", c.body, code, out)
		}
	}
	code, out := e.anon("POST", "/api/admin/setup", map[string]any{"email": " Admin@Contoh.id", "password": "Kancil-12345", "confirm": "Kancil-12345"})
	if code != 201 || out["token"] == nil || out["refreshToken"] == nil || out["record"].(map[string]any)["email"] != "admin@contoh.id" {
		t.Fatalf("setup: %d %v", code, out)
	}
	// Langsung bisa login dengan akun itu.
	login(e, "admin@contoh.id", "Kancil-12345")

	if code, out := e.anon("GET", "/api/admin/setup", nil); code != 200 || out["needsSetup"] != false {
		t.Fatalf("status setelah setup: %d %v", code, out)
	}
	code, out = e.anon("POST", "/api/admin/setup", map[string]any{"email": "lain@contoh.id", "password": "Kancil-67890"})
	if code != 403 || out["data"].(map[string]any)["code"] != "setup_done" {
		t.Fatalf("setup kedua: %d %v", code, out)
	}
	// Route admin lain tetap terkunci.
	if code, _ := e.anon("GET", "/api/admin/collections", nil); code != 401 {
		t.Fatalf("admin tanpa sesi: %d", code)
	}
}

// Setup bersamaan (mis. dua tab, atau CLI pada saat yang sama): tepat satu yang berhasil.
func TestSetupConcurrent(t *testing.T) {
	e := newEnv(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for i := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, _ := e.anon("POST", "/api/admin/setup", map[string]any{"email": "admin" + string(rune('a'+i)) + "@contoh.id", "password": "Kancil-12345"})
			mu.Lock()
			codes[code]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if codes[201] != 1 || codes[403] != 5 {
		t.Fatalf("hasil: %v", codes)
	}
}

func TestPasswordIssues(t *testing.T) {
	if got := auth.PasswordIssues("Kancil-12345", "admin@contoh.id"); len(got) != 0 {
		t.Fatalf("password bagus ditolak: %v", got)
	}
	if got := auth.PasswordIssues("xy", "a@b.co"); len(got) != 1 {
		t.Fatalf("pendek: %v", got)
	}
}
