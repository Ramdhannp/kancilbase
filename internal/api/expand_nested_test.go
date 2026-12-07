package api_test

import (
	"strings"
	"testing"
)

func TestNestedExpand(t *testing.T) {
	e := newEnv(t)
	alice, bob := seedRead(e)
	// teams ← users.team ; comments.post → posts.owner → users.team → teams
	e.do("POST", "/api/admin/collections", map[string]any{"name": "teams"})
	e.do("POST", "/api/admin/collections/teams/fields", map[string]any{"name": "name", "type": "text"})
	e.do("POST", "/api/admin/collections/teams/fields", map[string]any{"name": "secret_code", "type": "text", "hidden": true})
	if code, b := e.do("POST", "/api/admin/collections/users/fields", map[string]any{"name": "team", "type": "relation", "relationTo": "teams"}); code != 201 {
		t.Fatalf("users.team: %d %v", code, b)
	}
	e.do("POST", "/api/admin/collections", map[string]any{"name": "comments"})
	e.do("POST", "/api/admin/collections/comments/fields", map[string]any{"name": "body", "type": "text"})
	e.do("POST", "/api/admin/collections/comments/fields", map[string]any{"name": "post", "type": "relation", "relationTo": "posts"})

	_, team := e.do("POST", "/api/collections/teams/records", map[string]any{"name": "Kancil", "secret_code": "x"})
	e.do("PATCH", "/api/collections/users/records/"+alice, map[string]any{"team": team["id"]})
	_, posts := e.do("GET", listPath("")+"&sort=title", nil)
	var alicePost, bobPost string
	for _, it := range posts["items"].([]any) {
		p := it.(map[string]any)
		if p["owner"] == alice && alicePost == "" {
			alicePost = p["id"].(string)
		}
		if p["owner"] == bob {
			bobPost = p["id"].(string)
		}
	}
	for _, pid := range []string{alicePost, alicePost, bobPost} {
		e.do("POST", "/api/collections/comments/records", map[string]any{"body": "c", "post": pid})
	}

	for _, c := range []string{"posts", "users", "teams", "comments"} {
		e.setRule(c, "list", "@public")
		e.setRule(c, "view", "@public")
	}
	code, body := e.anon("GET", "/api/collections/comments/records?expand=post.owner.team,post&sort=created_at", nil)
	if code != 200 {
		t.Fatalf("nested expand: %d %v", code, body)
	}
	items := body["items"].([]any)
	get := func(m any, path ...string) any {
		for _, p := range path {
			mm, ok := m.(map[string]any)
			if !ok {
				return nil
			}
			m = mm[p]
		}
		return m
	}
	for _, it := range items {
		owner := get(it, "expand", "post", "expand", "owner")
		if owner == nil {
			t.Fatalf("level 2 missing: %v", it)
		}
		if get(owner, "id") == alice {
			if get(owner, "expand", "team", "name") != "Kancil" {
				t.Errorf("level 3 missing: %v", owner)
			}
			if get(owner, "expand", "team", "secret_code") != nil {
				t.Errorf("hidden field leaked in nested expand")
			}
		} else if get(owner, "expand") != nil {
			t.Errorf("bob has no team; expand should be absent: %v", owner)
		}
		if get(owner, "password_hash") != nil {
			t.Errorf("hidden auth field leaked")
		}
	}

	// Rule view di tingkat dalam tetap berlaku: teams tertutup → tingkat 3 hilang, tingkat 2 tetap.
	e.setRule("teams", "view", "")
	_, body = e.anon("GET", "/api/collections/comments/records?expand=post.owner.team", nil)
	for _, it := range body["items"].([]any) {
		owner := get(it, "expand", "post", "expand", "owner")
		if owner == nil || get(owner, "expand", "team") != nil {
			t.Errorf("teams locked: owner=%v", owner)
		}
	}

	// fields bisa memangkas tingkat pertama dan mempertahankan expand bertingkat.
	_, body = e.anon("GET", "/api/collections/comments/records?expand=post.owner&fields=body,expand.post.title,expand.post.expand", nil)
	first := body["items"].([]any)[0]
	if get(first, "expand", "post", "title") == nil || get(first, "expand", "post", "views") != nil || get(first, "expand", "post", "expand", "owner") == nil {
		t.Errorf("fields with nested expand: %v", first)
	}

	// View satu record juga mendukung expand bertingkat.
	_, one := e.anon("GET", "/api/collections/posts/records/"+alicePost+"?expand=owner.team", nil)
	if get(one, "expand", "owner", "expand") != nil {
		t.Errorf("teams still locked; got %v", get(one, "expand", "owner"))
	}

	for _, bad := range []string{
		"post.nope",                      // relasi tidak ada di tingkat 2
		"post.title",                     // bukan relation
		"post.owner.password_hash",       // hidden
		"post..owner",                    // path kosong
		strings.Repeat("post.", 6) + "x", // > 6 tingkat
	} {
		code, body := e.anon("GET", "/api/collections/comments/records?expand="+bad, nil)
		data, _ := body["data"].(map[string]any)
		if code != 400 || data["expand"] == nil {
			t.Errorf("expand=%s: want 400 data.expand, got %d %v", bad, code, body)
		}
	}
}
