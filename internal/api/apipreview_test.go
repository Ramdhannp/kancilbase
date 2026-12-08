package api_test

import (
	"strings"
	"testing"
)

func endpointsByID(t *testing.T, body map[string]any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, e := range body["endpoints"].([]any) {
		m := e.(map[string]any)
		out[m["id"].(string)] = m
	}
	return out
}

func TestAPIPreview(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	e.setRule("posts", "list", "@public")
	e.setRule("posts", "view", `@request.auth.id != ""`)
	e.setRule("posts", "update", "owner = @request.auth.id")

	if code, _ := e.anon("GET", "/api/admin/collections/posts/api-preview", nil); code != 401 {
		t.Fatalf("anon: %d, want 401", code)
	}

	// Tanpa record: nilai contoh.
	code, body := e.do("GET", "/api/admin/collections/posts/api-preview", nil)
	if code != 200 {
		t.Fatalf("preview: %d %v", code, body)
	}
	if !strings.HasPrefix(body["baseUrl"].(string), "http://127.0.0.1") {
		t.Fatalf("baseUrl %v", body["baseUrl"])
	}
	eps := endpointsByID(t, body)
	if len(eps) != 5 {
		t.Fatalf("want 5 endpoints, got %d", len(eps))
	}
	access := func(id string) string { return eps[id]["access"].(map[string]any)["kind"].(string) }
	for id, want := range map[string]string{"list": "public", "view": "login", "update": "conditional", "create": "locked", "delete": "locked"} {
		if got := access(id); got != want {
			t.Errorf("%s access %s, want %s", id, got, want)
		}
	}
	if strings.Contains(eps["list"]["curl"].(string), "Authorization") {
		t.Error("public list must not need a token")
	}
	if !strings.Contains(eps["create"]["curl"].(string), "Authorization") || !strings.Contains(eps["create"]["curl"].(string), `"title"`) {
		t.Errorf("create curl: %s", eps["create"]["curl"])
	}
	// fetch & JS SDK: login mengikuti rule (publik → tanpa token, login → users, kosong → superuser).
	str := func(id, key string) string { return eps[id][key].(string) }
	if strings.Contains(str("list", "fetch"), "Authorization") || strings.Contains(str("list", "sdk"), "authWithPassword") {
		t.Errorf("public list snippets need no login: %s\n%s", str("list", "fetch"), str("list", "sdk"))
	}
	if !strings.Contains(str("view", "sdk"), `kb.collection("users").authWithPassword`) || !strings.Contains(str("view", "sdk"), `kb.collection("posts").getOne(`) {
		t.Errorf("view sdk: %s", str("view", "sdk"))
	}
	if !strings.Contains(str("create", "sdk"), "kb.admins.authWithPassword") || !strings.Contains(str("create", "sdk"), `"title"`) {
		t.Errorf("locked create sdk: %s", str("create", "sdk"))
	}
	if f := str("create", "fetch"); !strings.Contains(f, `method: "POST"`) || !strings.Contains(f, "Bearer ${token}") || !strings.Contains(f, "JSON.stringify({") {
		t.Errorf("create fetch: %s", f)
	}
	if f := str("delete", "fetch"); strings.Contains(f, "const data") {
		t.Errorf("delete fetch reads a body: %s", f)
	}
	view := eps["view"]["response"].(map[string]any)
	if _, ok := view["secret"]; ok {
		t.Error("hidden field leaked in sample")
	}
	if strings.Contains(str("create", "sdk"), "secret") || strings.Contains(str("create", "fetch"), "secret") {
		t.Error("hidden field leaked in snippets")
	}
	if view["status"] != "draft" {
		t.Errorf("select sample %v", view["status"])
	}

	// Dengan record: response memakai data asli, tetap tanpa field hidden.
	if code, b := e.do("POST", "/api/collections/posts/records", map[string]any{"title": "Halo", "secret": "x"}); code != 200 {
		t.Fatalf("create: %d %v", code, b)
	}
	_, body = e.do("GET", "/api/admin/collections/posts/api-preview", nil)
	eps = endpointsByID(t, body)
	view = eps["view"]["response"].(map[string]any)
	if view["title"] != "Halo" {
		t.Errorf("view sample %v", view)
	}
	if _, ok := view["secret"]; ok {
		t.Error("hidden field leaked")
	}
	if !strings.Contains(eps["view"]["curl"].(string), view["id"].(string)) {
		t.Error("curl should use real id")
	}
	if list := eps["list"]["response"].(map[string]any); list["totalItems"].(float64) != 1 {
		t.Errorf("list sample %v", list)
	}

	// Auth collection: endpoint login/refresh/logout, password tidak bocor.
	_, body = e.do("GET", "/api/admin/collections/users/api-preview", nil)
	eps = endpointsByID(t, body)
	for _, id := range []string{"auth-with-password", "auth-refresh", "auth-logout"} {
		if eps[id] == nil {
			t.Errorf("missing %s", id)
		}
	}
	if _, ok := eps["view"]["response"].(map[string]any)["password_hash"]; ok {
		t.Error("password_hash leaked")
	}
	if !strings.Contains(eps["create"]["curl"].(string), "passwordConfirm") {
		t.Error("auth create body needs passwordConfirm")
	}

	if code, _ := e.do("GET", "/api/admin/collections/nope/api-preview", nil); code != 404 {
		t.Errorf("unknown collection: %d", code)
	}
}
