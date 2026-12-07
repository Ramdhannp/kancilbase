package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// TestStatusMatrix memeriksa status setiap operasi untuk setiap jenis pemanggil pada
// beberapa konfigurasi rule (PRD 2.3): 401 belum login / token tidak valid, 404 tanpa akses
// view, 403 terlihat tapi operasi ditolak (dan create ditolak), list selalu 200.
func TestStatusMatrix(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	mkUser := func(email string) string {
		_, u := e.do("POST", "/api/collections/users/records", map[string]any{"email": email, "password": "rahasia123"})
		return u["id"].(string)
	}
	owner, other := mkUser("owner@x.id"), mkUser("other@x.id")

	const (
		authed    = `@request.auth.id != ""`
		ownerOnly = `@request.auth.id != "" && owner = @request.auth.id`
	)
	type cfg struct {
		name                               string
		list, view, create, update, delete string // "-" = rule kosong
	}
	configs := []cfg{
		{"locked", "-", "-", "-", "-", "-"},
		{"public", "@public", "@public", "@public", "@public", "@public"},
		{"login", authed, authed, authed, authed, authed},
		{"owner", ownerOnly, ownerOnly, authed, ownerOnly, ownerOnly},
		{"public read owner write", "@public", "@public", authed, ownerOnly, ownerOnly},
	}
	callers := []string{"anon", "expired", "owner", "other", "superuser"}
	ops := []string{"list", "view", "create", "update", "delete"}
	// want[config][caller] = status list/view/create/update/delete
	want := map[string]map[string][5]int{
		"locked": {
			"anon": {200, 404, 403, 404, 404}, "expired": {401, 401, 401, 401, 401},
			"owner": {200, 404, 403, 404, 404}, "other": {200, 404, 403, 404, 404},
			"superuser": {200, 200, 200, 200, 204},
		},
		"public": {
			"anon": {200, 200, 200, 200, 204}, "expired": {401, 401, 401, 401, 401},
			"owner": {200, 200, 200, 200, 204}, "other": {200, 200, 200, 200, 204},
			"superuser": {200, 200, 200, 200, 204},
		},
		"login": {
			"anon": {401, 401, 401, 401, 401}, "expired": {401, 401, 401, 401, 401},
			"owner": {200, 200, 200, 200, 204}, "other": {200, 200, 200, 200, 204},
			"superuser": {200, 200, 200, 200, 204},
		},
		"owner": {
			"anon": {401, 401, 401, 401, 401}, "expired": {401, 401, 401, 401, 401},
			"owner": {200, 200, 200, 200, 204}, "other": {200, 404, 200, 404, 404},
			"superuser": {200, 200, 200, 200, 204},
		},
		"public read owner write": {
			"anon": {200, 200, 401, 401, 401}, "expired": {401, 401, 401, 401, 401},
			"owner": {200, 200, 200, 200, 204}, "other": {200, 200, 200, 403, 403},
			"superuser": {200, 200, 200, 200, 204},
		},
	}

	send := func(caller, method, path string, body any) (int, map[string]any) {
		switch caller {
		case "anon":
			return e.anon(method, path, body)
		case "superuser":
			return e.do(method, path, body)
		case "expired":
			return e.as("expired", method, path, body)
		case "owner":
			return e.as(owner, method, path, body)
		default:
			return e.as(other, method, path, body)
		}
	}
	rule := func(v string) string {
		if v == "-" {
			return ""
		}
		return v
	}
	for _, cf := range configs {
		e.setRule("posts", "list", rule(cf.list))
		e.setRule("posts", "view", rule(cf.view))
		e.setRule("posts", "create", rule(cf.create))
		e.setRule("posts", "update", rule(cf.update))
		e.setRule("posts", "delete", rule(cf.delete))
		for _, caller := range callers {
			// Record segar milik owner untuk setiap pemanggil.
			_, rec := e.do("POST", "/api/collections/posts/records", map[string]any{"title": "milik owner", "owner": owner})
			path := "/api/collections/posts/records/" + rec["id"].(string)
			createBody := map[string]any{"title": "baru"}
			if caller == "owner" || caller == "other" {
				createBody["owner"] = map[string]string{"owner": owner, "other": other}[caller]
			}
			got := [5]int{}
			for i, op := range ops {
				var code int
				var body map[string]any
				switch op {
				case "list":
					code, body = send(caller, "GET", "/api/collections/posts/records", nil)
				case "view":
					code, body = send(caller, "GET", path, nil)
				case "create":
					code, body = send(caller, "POST", "/api/collections/posts/records", createBody)
				case "update":
					code, body = send(caller, "PATCH", path, map[string]any{"title": "ubah"})
				case "delete":
					code, body = send(caller, "DELETE", path, nil)
				}
				got[i] = code
				if code >= 400 && (body == nil || int(body["code"].(float64)) != code || strings.TrimSpace(body["message"].(string)) == "") {
					t.Errorf("%s/%s/%s: non-standard error body %v", cf.name, caller, op, body)
				}
			}
			if got != want[cf.name][caller] {
				t.Errorf("%-24s %-9s got %v want %v (list,view,create,update,delete)", cf.name, caller, got, want[cf.name][caller])
			}
		}
	}

	// 401 membawa WWW-Authenticate dan diputuskan sebelum body dibaca (JSON rusak tetap 401).
	e.setRule("posts", "create", authed)
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/collections/posts/records", strings.NewReader("{bukan json"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 || !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Bearer") {
		t.Errorf("pre-check before body: %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
}
