package api_test

import "testing"

func TestDeleteWithRule(t *testing.T) {
	e := newEnv(t)
	alice, bob := seedRead(e)
	e.setRule("posts", "list", "@public")
	e.setRule("posts", "view", `status = "published" || owner = @request.auth.id`)
	e.setRule("posts", "delete", `@request.auth.id != "" && owner = @request.auth.id`)

	id := func(filter string) string {
		_, b := e.do("GET", listPath(filter), nil)
		return b["items"].([]any)[0].(map[string]any)["id"].(string)
	}
	alicePub := "/api/collections/posts/records/" + id("owner = '"+alice+"' && status = 'published'")
	aliceDraft := "/api/collections/posts/records/" + id("status = 'draft'")
	bobPub := "/api/collections/posts/records/" + id("owner = '"+bob+"'")

	steps := []struct {
		name, user, path string
		want             int
	}{
		{"anon needs login", "", alicePub, 401},
		{"bob sees but not owner", bob, alicePub, 403},
		{"bob cannot see draft", bob, aliceDraft, 404},
		{"missing record", alice, "/api/collections/posts/records/00000000-0000-0000-0000-000000000000", 404},
		{"invalid id", alice, "/api/collections/posts/records/xyz", 404},
		{"alice deletes own", alice, alicePub, 204},
		{"already deleted", alice, alicePub, 404},
		{"bob deletes own", bob, bobPub, 204},
	}
	for _, s := range steps {
		var code int
		var body map[string]any
		if s.user == "" {
			code, body = e.anon("DELETE", s.path, nil)
		} else {
			code, body = e.as(s.user, "DELETE", s.path, nil)
		}
		if code != s.want {
			t.Errorf("%s: got %d want %d %v", s.name, code, s.want, body)
		}
	}
	// Draft alice masih ada (penolakan tidak menghapus apa pun).
	if code, _ := e.do("GET", aliceDraft, nil); code != 200 {
		t.Fatalf("draft should remain: %d", code)
	}
	// Record auth yang masih dirujuk post → 409 meski rule lolos (superuser).
	if code, _ := e.do("DELETE", "/api/collections/users/records/"+alice, nil); code != 409 {
		t.Fatalf("referenced user: %d", code)
	}
}
