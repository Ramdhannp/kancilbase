package api_test

import "testing"

// TestRelationTargetVisibility: pengguna non-superuser hanya bisa mengisi relasi ke record yang
// lolos rule view collection tujuan. Record yang tidak terlihat dibalas sama persis dengan id yang
// tidak ada; menunjuk record auth sendiri selalu boleh.
func TestRelationTargetVisibility(t *testing.T) {
	e := newEnv(t)
	setupPosts(e) // posts.owner → users
	e.do("POST", "/api/admin/collections", map[string]any{"name": "comments"})
	e.do("POST", "/api/admin/collections/comments/fields", map[string]any{"name": "body", "type": "text"})
	e.do("POST", "/api/admin/collections/comments/fields", map[string]any{"name": "post", "type": "relation", "relationTo": "posts"})
	for _, op := range []string{"list", "view", "create", "update"} {
		e.setRule("comments", op, "@public")
		e.setRule("posts", op, `status = "published" || owner = @request.auth.id`)
	}
	mkUser := func(email string) string {
		_, u := e.do("POST", "/api/collections/users/records", map[string]any{"email": email, "password": "rahasia123", "passwordConfirm": "rahasia123"})
		return u["id"].(string)
	}
	alice, bob := mkUser("alice@contoh.id"), mkUser("bob@contoh.id") // rule view users: null (tertutup)
	_, draft := e.do("POST", "/api/collections/posts/records", map[string]any{"title": "draft bob", "status": "draft", "owner": bob})
	_, pub := e.do("POST", "/api/collections/posts/records", map[string]any{"title": "terbit", "status": "published"})
	const missing = "00000000-0000-4000-8000-0000000000ff"

	_, gone := e.as(alice, "POST", "/api/collections/comments/records", map[string]any{"body": "x", "post": missing})
	code, hidden := e.as(alice, "POST", "/api/collections/comments/records", map[string]any{"body": "x", "post": draft["id"]})
	if code != 400 || hidden["message"] != gone["message"] || hidden["message"] == nil {
		t.Fatalf("relasi ke draft orang lain: %d %v (id tak ada: %v)", code, hidden, gone)
	}
	if code, out := e.as(alice, "POST", "/api/collections/comments/records", map[string]any{"body": "x", "post": pub["id"]}); code != 200 {
		t.Fatalf("relasi ke post terlihat: %d %v", code, out)
	}
	_, cm := e.anon("POST", "/api/collections/comments/records", map[string]any{"body": "tanpa post"})
	if code, out := e.anon("PATCH", "/api/collections/comments/records/"+cm["id"].(string), map[string]any{"post": draft["id"]}); code != 400 {
		t.Fatalf("update relasi ke draft: %d %v", code, out)
	}
	if code, out := e.as(bob, "POST", "/api/collections/comments/records", map[string]any{"body": "punya bob", "post": draft["id"]}); code != 200 {
		t.Fatalf("pemilik draft: %d %v", code, out)
	}

	// Record auth sendiri selalu boleh; user lain butuh rule view users.
	if code, out := e.as(alice, "POST", "/api/collections/posts/records", map[string]any{"title": "milik alice", "owner": alice}); code != 200 {
		t.Fatalf("owner = diri sendiri: %d %v", code, out)
	}
	if code, out := e.as(alice, "POST", "/api/collections/posts/records", map[string]any{"title": "untuk bob", "owner": bob}); code != 400 {
		t.Fatalf("owner = user tak terlihat: %d %v", code, out)
	}
	e.setRule("users", "view", `@request.auth.id != ""`)
	if code, out := e.as(alice, "POST", "/api/collections/posts/records", map[string]any{"title": "untuk bob", "status": "published", "owner": bob}); code != 200 {
		t.Fatalf("owner = user terlihat: %d %v", code, out)
	}

	// Superuser tidak dibatasi.
	if code, out := e.do("POST", "/api/collections/comments/records", map[string]any{"body": "su", "post": draft["id"]}); code != 200 {
		t.Fatalf("superuser: %d %v", code, out)
	}
}
