package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
)

const usersLogin = "/api/collections/users/auth-with-password"

func seedUser(e *testEnv, email, password string) string {
	e.t.Helper()
	hash, err := auth.HashPassword(password)
	if err != nil {
		e.t.Fatal(err)
	}
	var id string
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO users (email, password_hash) VALUES ($1, $2) RETURNING id::text`, email, hash).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func loginUser(e *testEnv, email, password string) map[string]any {
	e.t.Helper()
	code, _, out := e.postRaw(usersLogin, map[string]any{"identity": email, "password": password})
	if code != 200 {
		e.t.Fatalf("login %s: %d %v", email, code, out)
	}
	return out
}

func sessionItems(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, _ := out["items"].([]any)
	items := make([]map[string]any, len(raw))
	for i, r := range raw {
		items[i] = r.(map[string]any)
	}
	return items
}

func TestListAndRevokeOwnSessions(t *testing.T) {
	e := newJWTEnv(t)
	seedUser(e, "rani@contoh.id", "rahasia123")
	seedUser(e, "bayu@contoh.id", "rahasia123")
	a := loginUser(e, "rani@contoh.id", "rahasia123")
	b := loginUser(e, "rani@contoh.id", "rahasia123")
	other := loginUser(e, "bayu@contoh.id", "rahasia123")
	tokA, tokB := a["token"].(string), b["token"].(string)

	if code, _ := e.send("GET", "/api/collections/users/sessions", nil, nil); code != 401 {
		t.Fatalf("tanpa login: %d", code)
	}
	code, out := e.send("GET", "/api/collections/users/sessions", nil, bearer(tokA))
	if code != 200 {
		t.Fatalf("daftar: %d %v", code, out)
	}
	items := sessionItems(t, out)
	if len(items) != 2 {
		t.Fatalf("sesi rani: %d, seharusnya 2 (sesi bayu tidak ikut)", len(items))
	}
	current, ids := 0, map[string]bool{}
	for _, it := range items {
		ids[it["id"].(string)] = true
		if it["current"] == true {
			current++
		}
		for _, k := range []string{"createdAt", "lastActiveAt", "expiresAt", "ip", "userAgent"} {
			if _, ok := it[k]; !ok {
				t.Errorf("kolom %s hilang", k)
			}
		}
		if _, ok := it["refresh_token_hash"]; ok {
			t.Error("hash token bocor")
		}
	}
	if current != 1 {
		t.Fatalf("current: %d", current)
	}
	// Token superuser tidak berlaku untuk collection users.
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	su := login(e, "admin@contoh.id", "kancil12345")
	if code, _ := e.send("GET", "/api/collections/users/sessions", nil, bearer(su["token"].(string))); code != 401 {
		t.Fatalf("token collection lain: %d", code)
	}
	if code, _ := e.send("GET", "/api/collections/posts/sessions", nil, bearer(tokA)); code != 404 {
		t.Fatalf("collection bukan auth: %d", code)
	}

	// Cabut sesi B dari sesi A: B langsung mati, A tetap hidup.
	var idB string
	for _, it := range sessionItems(t, func() map[string]any {
		_, o := e.send("GET", "/api/collections/users/sessions", nil, bearer(tokB))
		return o
	}()) {
		if it["current"] == true {
			idB = it["id"].(string)
		}
	}
	if code, out := e.send("DELETE", "/api/collections/users/sessions/"+idB, nil, bearer(tokA)); code != http.StatusNoContent {
		t.Fatalf("cabut: %d %v", code, out)
	}
	if code, out := e.send("GET", "/api/collections/users/sessions", nil, bearer(tokB)); code != 401 || reason(out) != "revoked" {
		t.Fatalf("sesi B setelah dicabut: %d %v", code, out)
	}
	if code, _, _ := e.postRaw("/api/collections/users/auth-refresh", map[string]any{"refreshToken": b["refreshToken"]}); code != 401 {
		t.Fatalf("refresh sesi B: %d", code)
	}
	if code, _ := e.send("GET", "/api/collections/users/sessions", nil, bearer(tokA)); code != 200 {
		t.Fatalf("sesi A: %d", code)
	}
	// Mencabut lagi, sesi orang lain, atau id ngawur: 404 yang sama.
	var idOther string
	_, o := e.send("GET", "/api/collections/users/sessions", nil, bearer(other["token"].(string)))
	idOther = sessionItems(t, o)[0]["id"].(string)
	for name, id := range map[string]string{"ulang": idB, "milik orang lain": idOther, "ngawur": "bukan-uuid"} {
		if code, _ := e.send("DELETE", "/api/collections/users/sessions/"+id, nil, bearer(tokA)); code != 404 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if code, _ := e.send("GET", "/api/collections/users/sessions", nil, bearer(other["token"].(string))); code != 200 {
		t.Fatal("sesi orang lain ikut tercabut")
	}
	var reasonB string
	_ = e.pool.QueryRow(context.Background(), `SELECT revoked_reason FROM _sessions WHERE id::text = $1`, idB).Scan(&reasonB)
	if reasonB != auth.RevokeRevoked {
		t.Fatalf("alasan: %q", reasonB)
	}
}

func TestRevokeOtherSessions(t *testing.T) {
	e := newJWTEnv(t)
	seedUser(e, "rani@contoh.id", "rahasia123")
	seedUser(e, "bayu@contoh.id", "rahasia123")
	a := loginUser(e, "rani@contoh.id", "rahasia123")
	b := loginUser(e, "rani@contoh.id", "rahasia123")
	c := loginUser(e, "rani@contoh.id", "rahasia123")
	bayu := loginUser(e, "bayu@contoh.id", "rahasia123")

	code, out := e.send("DELETE", "/api/collections/users/sessions", nil, bearer(a["token"].(string)))
	if code != 200 || out["revoked"] != float64(2) {
		t.Fatalf("cabut lainnya: %d %v", code, out)
	}
	for name, tok := range map[string]map[string]any{"b": b, "c": c} {
		if code, _ := e.send("GET", "/api/collections/users/sessions", nil, bearer(tok["token"].(string))); code != 401 {
			t.Errorf("sesi %s masih hidup: %d", name, code)
		}
	}
	for name, tok := range map[string]map[string]any{"a": a, "bayu": bayu} {
		if code, _ := e.send("GET", "/api/collections/users/sessions", nil, bearer(tok["token"].(string))); code != 200 {
			t.Errorf("sesi %s ikut tercabut: %d", name, code)
		}
	}
	// Mencabut sesi sendiri lewat id sama dengan logout.
	_, o := e.send("GET", "/api/collections/users/sessions", nil, bearer(a["token"].(string)))
	idA := sessionItems(t, o)[0]["id"].(string)
	if code, _ := e.send("DELETE", "/api/collections/users/sessions/"+idA, nil, bearer(a["token"].(string))); code != 204 {
		t.Fatalf("cabut sesi sendiri: %d", code)
	}
	var reason string
	_ = e.pool.QueryRow(context.Background(), `SELECT revoked_reason FROM _sessions WHERE id::text = $1`, idA).Scan(&reason)
	if reason != auth.RevokeLogout {
		t.Fatalf("alasan: %q", reason)
	}
	if code, _ := e.send("GET", "/api/collections/users/sessions", nil, bearer(a["token"].(string))); code != 401 {
		t.Fatalf("setelah mencabut sendiri: %d", code)
	}
}

func TestSessionsExcludeExpired(t *testing.T) {
	e := newJWTEnv(t)
	seedUser(e, "rani@contoh.id", "rahasia123")
	a := loginUser(e, "rani@contoh.id", "rahasia123")
	loginUser(e, "rani@contoh.id", "rahasia123")
	// Sesi kedua kedaluwarsa: tidak muncul di daftar.
	if _, err := e.pool.Exec(context.Background(), `UPDATE _sessions SET expires_at = $1 WHERE refresh_token_hash <> $2`, time.Now().Add(-time.Hour), auth.HashToken(a["refreshToken"].(string))); err != nil {
		t.Fatal(err)
	}
	_, out := e.send("GET", "/api/collections/users/sessions", nil, bearer(a["token"].(string)))
	if n := len(sessionItems(t, out)); n != 1 {
		t.Fatalf("sesi aktif: %d", n)
	}
}

func TestAdminSessions(t *testing.T) {
	e := newJWTEnv(t)
	adminID := seedSuperuser(e, "admin@contoh.id", "kancil12345")
	userID := seedUser(e, "rani@contoh.id", "rahasia123")
	su := login(e, "admin@contoh.id", "kancil12345")
	suTok := su["token"].(string)
	u1 := loginUser(e, "rani@contoh.id", "rahasia123")

	q := "/api/admin/sessions?collection=users&recordId=" + userID
	if code, _ := e.send("GET", q, nil, nil); code != 401 {
		t.Fatalf("tanpa login: %d", code)
	}
	if code, _ := e.send("GET", q, nil, bearer(u1["token"].(string))); code != 403 {
		t.Fatalf("pengguna biasa: %d", code)
	}
	if code, out := e.send("GET", "/api/admin/sessions?collection=users", nil, bearer(suTok)); code != 400 {
		t.Fatalf("tanpa recordId: %d %v", code, out)
	}
	code, out := e.send("GET", q, nil, bearer(suTok))
	items := sessionItems(t, out)
	if code != 200 || len(items) != 1 || items[0]["current"] != false {
		t.Fatalf("daftar sesi pengguna: %d %v", code, out)
	}
	// Sesi superuser sendiri ditandai current.
	_, out = e.send("GET", "/api/admin/sessions?collection=_superusers&recordId="+adminID, nil, bearer(suTok))
	if items := sessionItems(t, out); len(items) != 1 || items[0]["current"] != true {
		t.Fatalf("sesi superuser: %v", out)
	}

	if code, _ := e.send("DELETE", "/api/admin/sessions/"+items[0]["id"].(string)+"x", nil, bearer(suTok)); code != 404 {
		t.Fatalf("id salah: %d", code)
	}
	_, out = e.send("GET", q, nil, bearer(suTok))
	userSession := sessionItems(t, out)[0]["id"].(string)
	if code, out := e.send("DELETE", "/api/admin/sessions/"+userSession, nil, bearer(suTok)); code != 204 {
		t.Fatalf("cabut: %d %v", code, out)
	}
	if code, out := e.send("GET", "/api/collections/users/sessions", nil, bearer(u1["token"].(string))); code != 401 || reason(out) != "revoked" {
		t.Fatalf("sesi pengguna setelah dicabut admin: %d %v", code, out)
	}
	if code, _ := e.send("DELETE", "/api/admin/sessions/"+userSession, nil, bearer(suTok)); code != 404 {
		t.Fatalf("cabut ulang: %d", code)
	}
}

func TestPasswordChangeRevokesOtherSessions(t *testing.T) {
	e := newJWTEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	su := login(e, "admin@contoh.id", "kancil12345")
	suTok := su["token"].(string)
	id := seedUser(e, "rani@contoh.id", "rahasia123")
	bayu := seedUser(e, "bayu@contoh.id", "rahasia123")
	if code, out := e.send("PATCH", "/api/admin/collections/users/rules", map[string]any{"rules": map[string]any{
		"view": "id = @request.auth.id", "update": "id = @request.auth.id"}}, bearer(suTok)); code != 200 {
		t.Fatalf("rules: %d %v", code, out)
	}
	phone := loginUser(e, "rani@contoh.id", "rahasia123")
	laptop := loginUser(e, "rani@contoh.id", "rahasia123")
	bayuSes := loginUser(e, "bayu@contoh.id", "rahasia123")
	_ = bayu

	// Ubah selain password: semua sesi tetap.
	if code, out := e.send("PATCH", "/api/collections/users/records/"+id, map[string]any{"name": "Rani"}, bearer(laptop["token"].(string))); code != 200 {
		t.Fatalf("ubah nama: %d %v", code, out)
	}
	if code, _ := e.send("GET", "/api/collections/users/sessions", nil, bearer(phone["token"].(string))); code != 200 {
		t.Fatalf("sesi phone setelah ubah nama: %d", code)
	}

	code, out := e.send("PATCH", "/api/collections/users/records/"+id,
		map[string]any{"password": "baru-rahasia1", "passwordConfirm": "baru-rahasia1", "oldPassword": "rahasia123"}, bearer(laptop["token"].(string)))
	if code != 200 {
		t.Fatalf("ganti password: %d %v", code, out)
	}
	if code, out := e.send("GET", "/api/collections/users/sessions", nil, bearer(phone["token"].(string))); code != 401 || reason(out) != "revoked" {
		t.Fatalf("sesi lain setelah ganti password: %d %v", code, out)
	}
	if code, _, _ := e.postRaw("/api/collections/users/auth-refresh", map[string]any{"refreshToken": phone["refreshToken"]}); code != 401 {
		t.Fatalf("refresh sesi lain: %d", code)
	}
	if code, _ := e.send("GET", "/api/collections/users/sessions", nil, bearer(laptop["token"].(string))); code != 200 {
		t.Fatalf("sesi yang mengganti password harus tetap: %d", code)
	}
	if code, _ := e.send("GET", "/api/collections/users/sessions", nil, bearer(bayuSes["token"].(string))); code != 200 {
		t.Fatalf("akun lain tidak boleh ikut: %d", code)
	}
	var reasonPhone string
	_ = e.pool.QueryRow(context.Background(), `SELECT revoked_reason FROM _sessions WHERE refresh_token_hash = $1 OR previous_token_hash = $1`, auth.HashToken(phone["refreshToken"].(string))).Scan(&reasonPhone)
	if reasonPhone != auth.RevokePasswordChanged {
		t.Fatalf("alasan: %q", reasonPhone)
	}
	// Password lama tidak lagi bisa masuk; yang baru bisa.
	if code, _, _ := e.postRaw(usersLogin, map[string]any{"identity": "rani@contoh.id", "password": "rahasia123"}); code == 200 {
		t.Fatal("password lama masih berlaku")
	}
	loginUser(e, "rani@contoh.id", "baru-rahasia1")

	// Superuser yang mengganti password pengguna: semua sesi pengguna itu dicabut.
	if code, out := e.send("PATCH", "/api/collections/users/records/"+id,
		map[string]any{"password": "lagi-rahasia12", "passwordConfirm": "lagi-rahasia12"}, bearer(suTok)); code != 200 {
		t.Fatalf("admin ganti password: %d %v", code, out)
	}
	if code, _ := e.send("GET", "/api/collections/users/sessions", nil, bearer(laptop["token"].(string))); code != 401 {
		t.Fatalf("sesi pengguna setelah admin ganti password: %d", code)
	}
	if code, _ := e.send("GET", "/api/admin/collections", nil, bearer(suTok)); code != 200 {
		t.Fatalf("sesi superuser tidak boleh ikut: %d", code)
	}
}
