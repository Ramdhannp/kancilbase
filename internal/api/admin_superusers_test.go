package api_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
)

const suAdmins = "/api/admin/superusers"

func TestSuperuserManagement(t *testing.T) {
	e := newJWTEnv(t)
	first := seedSuperuser(e, "admin@contoh.id", "kancil12345")
	su := login(e, "admin@contoh.id", "kancil12345")
	tok := su["token"].(string)

	code, out := e.send("GET", suAdmins, nil, bearer(tok))
	items := sessionItems(t, out)
	if code != 200 || len(items) != 1 || items[0]["email"] != "admin@contoh.id" || items[0]["current"] != true {
		t.Fatalf("daftar: %d %v", code, out)
	}
	for _, it := range items {
		if _, ok := it["password_hash"]; ok {
			t.Fatal("hash bocor")
		}
	}

	bad := map[string]map[string]any{
		"email kosong":    {"email": "", "password": "Kancil-12345"},
		"email salah":     {"email": "admin@", "password": "Kancil-12345"},
		"password pendek": {"email": "baru@contoh.id", "password": "pendek"},
		"memuat email":    {"email": "rani@contoh.id", "password": "rani-kancil-99"},
		"konfirmasi beda": {"email": "baru@contoh.id", "password": "Kancil-12345", "confirm": "Kancil-1234"},
		"email sudah ada": {"email": " ADMIN@contoh.id ", "password": "Kancil-12345"},
	}
	for name, body := range bad {
		if code, out := e.send("POST", suAdmins, body, bearer(tok)); code != 400 || out["data"] == nil {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	code, out = e.send("POST", suAdmins, map[string]any{"email": "Baru@Contoh.id", "password": "Kancil-12345", "confirm": "Kancil-12345"}, bearer(tok))
	if code != http.StatusCreated || out["email"] != "baru@contoh.id" || out["id"] == nil {
		t.Fatalf("tambah: %d %v", code, out)
	}
	second := out["id"].(string)
	other := login(e, "baru@contoh.id", "Kancil-12345")
	if e.logs("superuser.create") != 1 {
		t.Fatalf("log: %d", e.logs("superuser.create"))
	}
	var leaked int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _logs WHERE data::text ILIKE '%baru@contoh.id%'`).Scan(&leaked)
	if leaked != 0 {
		t.Fatal("email target tidak boleh masuk _logs")
	}

	// Hapus superuser lain: sesinya ikut mati, yang menghapus tetap hidup.
	if code, out := e.send("DELETE", suAdmins+"/"+second, nil, bearer(tok)); code != http.StatusNoContent {
		t.Fatalf("hapus: %d %v", code, out)
	}
	if code, _ := e.send("GET", "/api/admin/collections", nil, bearer(other["token"].(string))); code != 401 {
		t.Fatalf("sesi superuser terhapus: %d", code)
	}
	var left int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _sessions WHERE record_id::text = $1`, second).Scan(&left)
	if left != 0 {
		t.Fatalf("sesi yatim: %d", left)
	}
	if code, _, _ := e.postRaw(suLogin, map[string]any{"email": "baru@contoh.id", "password": "Kancil-12345"}); code == 200 {
		t.Fatal("akun terhapus masih bisa masuk")
	}
	if code, _ := e.send("GET", "/api/admin/collections", nil, bearer(tok)); code != 200 {
		t.Fatalf("penghapus harus tetap hidup: %d", code)
	}
	// Sudah tidak ada: 404.
	if code, _ := e.send("DELETE", suAdmins+"/"+second, nil, bearer(tok)); code != 404 {
		t.Fatalf("hapus ulang: %d", code)
	}
	if code, _ := e.send("DELETE", suAdmins+"/bukan-uuid", nil, bearer(tok)); code != 404 {
		t.Fatalf("id ngawur: %d", code)
	}
	// Superuser terakhir tidak bisa dihapus, termasuk oleh dirinya sendiri.
	code, out = e.send("DELETE", suAdmins+"/"+first, nil, bearer(tok))
	if code != 409 || out["data"].(map[string]any)["code"] != "last_superuser" {
		t.Fatalf("terakhir: %d %v", code, out)
	}
	if code, _ := e.send("GET", "/api/admin/collections", nil, bearer(tok)); code != 200 {
		t.Fatalf("sesi harus tetap hidup setelah penghapusan ditolak: %d", code)
	}
}

func TestSuperuserDeleteSelfWhenOthersExist(t *testing.T) {
	e := newJWTEnv(t)
	a := seedSuperuser(e, "a-admin@contoh.id", "kancil12345")
	seedSuperuser(e, "b-admin@contoh.id", "kancil12345")
	su := login(e, "a-admin@contoh.id", "kancil12345")
	if code, _ := e.send("DELETE", suAdmins+"/"+a, nil, bearer(su["token"].(string))); code != 204 {
		t.Fatalf("hapus diri sendiri: %d", code)
	}
	if code, out := e.send("GET", "/api/admin/collections", nil, bearer(su["token"].(string))); code != 401 || reason(out) != "revoked" {
		t.Fatalf("sesi setelah hapus diri: %d %v", code, out)
	}
	if e.logs("superuser.delete") != 1 {
		t.Fatalf("log: %d", e.logs("superuser.delete"))
	}
}

// Dua penghapusan bersamaan tidak boleh sama-sama lolos dan mengosongkan tabel.
func TestSuperuserDeleteRaceKeepsOne(t *testing.T) {
	e := newJWTEnv(t)
	a := seedSuperuser(e, "a-admin@contoh.id", "kancil12345")
	b := seedSuperuser(e, "b-admin@contoh.id", "kancil12345")
	su := login(e, "a-admin@contoh.id", "kancil12345")
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for _, id := range []string{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, _ := e.send("DELETE", suAdmins+"/"+id, nil, bearer(su["token"].(string)))
			mu.Lock()
			codes[code]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _superusers`).Scan(&n)
	if n != 1 || codes[204] != 1 {
		t.Fatalf("sisa %d superuser, hasil %v", n, codes)
	}
}

func TestSuperuserManagementNeedsSuperuser(t *testing.T) {
	e := newJWTEnv(t)
	id := seedSuperuser(e, "admin@contoh.id", "kancil12345")
	seedUser(e, "rani@contoh.id", "rahasia123")
	u := loginUser(e, "rani@contoh.id", "rahasia123")
	for name, hdr := range map[string]map[string]string{"anonim": nil, "pengguna": bearer(u["token"].(string)), "token palsu": bearer("abc.def.ghi")} {
		for _, req := range []struct{ method, path string }{{"GET", suAdmins}, {"POST", suAdmins}, {"DELETE", suAdmins + "/" + id}} {
			code, _ := e.send(req.method, req.path, map[string]any{"email": "x@contoh.id", "password": "Kancil-12345"}, hdr)
			if code != 401 && code != 403 {
				t.Errorf("%s %s %s: %d", name, req.method, req.path, code)
			}
		}
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _superusers`).Scan(&n)
	if n != 1 {
		t.Fatalf("jumlah superuser berubah: %d", n)
	}
}

// Semua yang berawalan /api/admin/ dijaga, termasuk path yang tidak terdaftar dan variasi path;
// hanya GET/POST /api/admin/setup yang terbuka.
func TestAdminGuardSweep(t *testing.T) {
	e := newJWTEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	seedUser(e, "rani@contoh.id", "rahasia123")
	u := loginUser(e, "rani@contoh.id", "rahasia123")
	su := login(e, "admin@contoh.id", "kancil12345")

	paths := []string{
		"/api/admin/collections", "/api/admin/collections/users", "/api/admin/nope", "/api/admin/", "/api/admin",
		"/api/admin/settings/storage", "/api/admin/settings/email", "/api/admin/settings/oauth2", "/api/admin/settings/schema",
		"/api/admin/sessions", "/api/admin/superusers", "/api/admin/hooks", "/api/admin/migrations/run",
		"/api/admin/setup/", "/api/admin/setup/x", "/api/admin/rules/history", "/api/admin/%73etup%2f..%2fcollections",
	}
	methods := []string{"GET", "POST", "PATCH", "PUT", "DELETE", "HEAD", "OPTIONS"}
	for _, p := range paths {
		for _, m := range methods {
			for who, hdr := range map[string]map[string]string{"anonim": nil, "pengguna": bearer(u["token"].(string)), "kedaluwarsa/palsu": bearer("abc.def.ghi")} {
				req, _ := http.NewRequest(m, e.srv.URL+p, strings.NewReader("{}"))
				req.Header.Set("Content-Type", "application/json")
				for k, v := range hdr {
					req.Header.Set(k, v)
				}
				resp, err := noRedirect.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode < 300 || resp.StatusCode == 304 {
					t.Errorf("%s %s sebagai %s: %d (seharusnya ditolak)", m, p, who, resp.StatusCode)
				}
			}
		}
	}
	// Superuser memang boleh.
	if code, _ := e.send("GET", "/api/admin/collections", nil, bearer(su["token"].(string))); code != 200 {
		t.Fatalf("superuser: %d", code)
	}
	// Token superuser kedaluwarsa dibalas 401 dengan alasan.
	secret, _ := auth.LoadOrCreateSecret(context.Background(), e.pool)
	claims, _ := auth.ParseToken(secret, su["token"].(string), time.Now())
	claims.ExpiresAt = time.Now().Add(-time.Second).Unix()
	old, _ := auth.SignToken(secret, *claims)
	if code, out := e.send("GET", "/api/admin/collections", nil, bearer(old)); code != 401 || reason(out) != "expired" {
		t.Fatalf("kedaluwarsa: %d %v", code, out)
	}
	// Setelah ada superuser, setup tertutup dan tidak membuka jalan lain.
	if code, _ := e.anon("POST", "/api/admin/setup", map[string]any{"email": "x@contoh.id", "password": "Kancil-12345"}); code != 403 {
		t.Fatalf("setup setelah ada superuser: %d", code)
	}
}
