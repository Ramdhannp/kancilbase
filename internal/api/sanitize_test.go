package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// rawReq mengirim request dan mengembalikan status, header, dan body mentah.
func (e *testEnv) rawReq(method, path string, body any, headers map[string]string) (int, http.Header, string) {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, r)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

// Tidak ada jalur respons yang membawa hash password, kolom token internal, atau field hidden.
func TestNoSecretsInResponses(t *testing.T) {
	e := newJWTEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	su := bearer(login(e, "admin@contoh.id", "kancil12345")["token"].(string))
	withHooks(e, map[string]string{"bocor.js": `
routerAdd("GET", "/api/semua-user", (e) => $app.db().query("SELECT * FROM users"));
routerAdd("GET", "/api/saya-lengkap", (e) => { e.json(200, { saya: e.auth, sesi: $app.db().query("SELECT * FROM _sessions") }); }, $apis.requireAuth());
routerAdd("GET", "/api/galat", (e) => { throw new BadRequestError("tidak boleh", { password_hash: "x", ok: 1 }); });
`})
	if code, out := e.send("POST", "/api/admin/collections/users/fields", map[string]any{"name": "pin", "type": "text", "hidden": true}, su); code != 201 {
		t.Fatalf("field hidden: %d %v", code, out)
	}
	if code, out := e.send("POST", "/api/admin/collections", map[string]any{"name": "posts"}, su); code != 201 {
		t.Fatalf("posts: %d %v", code, out)
	}
	e.send("POST", "/api/admin/collections/posts/fields", map[string]any{"name": "owner", "type": "relation", "relationTo": "users"}, su)

	var bodies []string
	secrets := []string{"password_hash", "$argon2id", "refresh_token_hash", "token_hash"}
	// Field hidden melindungi REST otomatis, realtime, dan expand. Query mentah di kode kustom
	// adalah pilihan pengembang sendiri: di sana hanya rahasia internal yang selalu dibuang.
	check := func(name string, code int, body string) {
		t.Helper()
		bad := append(secrets, "pin-rahasia")
		if strings.HasPrefix(name, "route:") {
			bad = secrets
		}
		bodies = append(bodies, body)
		for _, bad := range bad {
			if strings.Contains(body, bad) {
				t.Fatalf("%s (%d) membocorkan %q: %s", name, code, bad, body)
			}
		}
	}
	code, _, body := e.rawReq("POST", "/api/collections/users/records", map[string]any{"email": "rani@contoh.id", "password": "rahasia123", "pin": "pin-rahasia"}, su)
	check("create user", code, body)
	var created map[string]any
	_ = json.Unmarshal([]byte(body), &created)
	uid, _ := created["id"].(string)
	if uid == "" {
		t.Fatalf("create user: %d %s", code, body)
	}
	code, _, body = e.rawReq("PATCH", "/api/collections/users/records/"+uid, map[string]any{"name": "Rani"}, su)
	check("update user", code, body)
	code, _, body = e.rawReq("GET", "/api/collections/users/records", nil, su)
	check("list user", code, body)
	code, _, body = e.rawReq("GET", "/api/collections/users/records/"+uid, nil, su)
	check("view user", code, body)
	e.send("POST", "/api/collections/posts/records", map[string]any{"owner": uid}, su)
	code, _, body = e.rawReq("GET", "/api/collections/posts/records?expand=owner", nil, su)
	check("expand", code, body)
	if !strings.Contains(body, "rani@contoh.id") {
		t.Fatalf("expand tidak berisi user: %s", body)
	}

	code, h, body := e.rawReq("POST", "/api/collections/users/auth-with-password", map[string]any{"identity": "rani@contoh.id", "password": "rahasia123"}, nil)
	check("login", code, body)
	if h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("header respons token: %v", h)
	}
	var sess map[string]any
	_ = json.Unmarshal([]byte(body), &sess)
	user := bearer(sess["token"].(string))

	code, _, body = e.rawReq("GET", "/api/semua-user", nil, nil)
	check("route: baris mentah", code, body)
	if code != 200 || !strings.Contains(body, "rani@contoh.id") {
		t.Fatalf("route baris mentah: %d %s", code, body)
	}
	code, _, body = e.rawReq("GET", "/api/saya-lengkap", nil, user)
	check("route: e.auth + _sessions", code, body)
	if code != 200 || !strings.Contains(body, `"saya":{`) || !strings.Contains(body, uid) {
		t.Fatalf("route e.auth: %d %s", code, body)
	}
	code, _, body = e.rawReq("GET", "/api/galat", nil, nil)
	check("data error hook", code, body)
	if code != 400 || !strings.Contains(body, `"ok":1`) {
		t.Fatalf("galat: %d %s", code, body)
	}
	code, _, body = e.rawReq("GET", "/api/admin/collections/users/api-preview", nil, su)
	check("api-preview", code, body)
}

// Satu IP yang mencoba banyak email berbeda tetap dibatasi.
func TestLoginLimitPerIP(t *testing.T) {
	e := newJWTEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	for i := range 20 {
		code, _, _ := e.postRaw(suLogin, map[string]any{"email": "akun" + strings.Repeat("x", i) + "@contoh.id", "password": "salah"})
		if code != 400 {
			t.Fatalf("percobaan %d: %d", i, code)
		}
	}
	code, h, out := e.postRaw(suLogin, map[string]any{"email": "admin@contoh.id", "password": "kancil12345"})
	if code != 429 || h.Get("Retry-After") == "" {
		t.Fatalf("batas per IP: %d %v", code, out)
	}
}
