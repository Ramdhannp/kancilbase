package api_test

import "testing"

// TestStatusCodes memeriksa pembedaan 401 / 404 / 403 / 200 (PRD 2.3).
func TestStatusCodes(t *testing.T) {
	e := newEnv(t)
	alice, bob := seedRead(e)
	_, all := e.do("GET", listPath("owner = '"+bob+"'"), nil)
	bobPost := all["items"].([]any)[0].(map[string]any)["id"].(string)
	rec := "/api/collections/posts/records/" + bobPost
	const missing = "/api/collections/posts/records/00000000-0000-0000-0000-000000000000"

	e.setRule("posts", "list", `@request.auth.id != ""`)
	e.setRule("posts", "view", `@request.auth.id != "" && status = "published"`)
	e.setRule("posts", "create", `@request.auth.id != ""`)
	e.setRule("posts", "update", "")
	e.setRule("posts", "delete", `@request.auth.id = "nobody"`)

	type call struct {
		name   string
		user   string // "" anonim
		method string
		path   string
		body   any
		want   int
	}
	calls := []call{
		// Belum login padahal rule butuh login → 401 (termasuk list).
		{"anon list", "", "GET", listPath(""), nil, 401},
		{"anon view", "", "GET", rec, nil, 401},
		{"anon create", "", "POST", "/api/collections/posts/records", map[string]any{"title": "x"}, 401},
		{"anon delete", "", "DELETE", rec, nil, 401},
		// Token kedaluwarsa → 401 di semua endpoint, bahkan yang publik.
		{"expired list", "expired", "GET", listPath(""), nil, 401},
		// Login: list 200, view sesuai rule.
		{"alice list", alice, "GET", listPath(""), nil, 200},
		{"alice view", alice, "GET", rec, nil, 200},
		{"alice view missing", alice, "GET", missing, nil, 404},
		{"alice create", alice, "POST", "/api/collections/posts/records", map[string]any{"title": "x"}, 200},
		// Rule kosong (update): view lolos → 403; record tidak ada → 404; anonim tanpa view → 404.
		{"alice update", alice, "PATCH", rec, map[string]any{"title": "y"}, 403},
		{"alice update missing", alice, "PATCH", missing, map[string]any{"title": "y"}, 404},
		{"anon update", "", "PATCH", rec, map[string]any{"title": "y"}, 404},
		// Rule delete gagal karena data, bukan karena belum login: view lolos → 403.
		{"alice delete", alice, "DELETE", rec, nil, 403},
		{"alice delete missing", alice, "DELETE", missing, nil, 404},
	}
	for _, c := range calls {
		var code int
		var body map[string]any
		if c.user == "" {
			code, body = e.anon(c.method, c.path, c.body)
		} else {
			code, body = e.as(c.user, c.method, c.path, c.body)
		}
		if code != c.want {
			t.Errorf("%s: got %d want %d (%v)", c.name, code, c.want, body)
		}
		if code >= 400 && (body["code"] == nil || int(body["code"].(float64)) != code || body["message"] == "") {
			t.Errorf("%s: error body not in standard format: %v", c.name, body)
		}
	}

	// Draft milik alice: view gagal karena data → 404, bukan 401/403.
	_, drafts := e.do("GET", listPath("status = 'draft'"), nil)
	draft := drafts["items"].([]any)[0].(map[string]any)["id"].(string)
	if code, _ := e.as(bob, "GET", "/api/collections/posts/records/"+draft, nil); code != 404 {
		t.Errorf("view hidden by data rule: %d", code)
	}
	// Rule kosong + anonim: list tetap 200 (kosong), view 404, create 403 (login pun tidak membantu).
	e.setRule("posts", "list", "")
	e.setRule("posts", "view", "")
	e.setRule("posts", "create", "")
	if code, _ := e.anon("GET", listPath(""), nil); code != 200 {
		t.Errorf("empty list rule anon: %d", code)
	}
	if code, _ := e.anon("GET", rec, nil); code != 404 {
		t.Errorf("empty view rule anon: %d", code)
	}
	if code, _ := e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "x"}); code != 403 {
		t.Errorf("empty create rule anon: %d", code)
	}
}
