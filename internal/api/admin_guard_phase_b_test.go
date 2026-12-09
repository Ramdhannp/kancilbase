package api_test

import "testing"

// Endpoint admin baru Fase B: tanpa sesi → 401, pengguna biasa → 403.
func TestPhaseBAdminEndpointsGuard(t *testing.T) {
	e := newJWTEnv(t)
	seedSuperuser(e, "admin@contoh.id", "Kancil-12345-aman")
	seedUser(e, "rani@contoh.id", "rahasia123")
	u := loginUser(e, "rani@contoh.id", "rahasia123")["token"].(string)
	su := login(e, "admin@contoh.id", "Kancil-12345-aman")["token"].(string)
	for _, path := range []string{
		"/api/admin/migrations",
		"/api/admin/plugins/logs/payments",
		"/api/admin/plugins/logs/otp",
		"/api/admin/files",
		"/api/admin/overview",
	} {
		if code, _ := e.send("GET", path, nil, nil); code != 401 {
			t.Errorf("%s anonim: %d", path, code)
		}
		if code, _ := e.send("GET", path, nil, bearer(u)); code != 403 {
			t.Errorf("%s pengguna biasa: %d", path, code)
		}
		if code, _ := e.send("GET", path, nil, bearer(su)); code != 200 {
			t.Errorf("%s superuser: %d", path, code)
		}
	}
}
