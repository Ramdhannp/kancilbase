package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// setupPosts membuat collection posts dengan beberapa field.
func setupPosts(e *testEnv) {
	e.t.Helper()
	e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"})
	for _, f := range []map[string]any{
		{"name": "title", "type": "text", "required": true},
		{"name": "status", "type": "select", "options": []string{"draft", "published"}},
		{"name": "views", "type": "number"},
		{"name": "featured", "type": "bool"},
		{"name": "meta", "type": "json"},
		{"name": "published_at", "type": "date"},
		{"name": "owner", "type": "relation", "relationTo": "users"},
		{"name": "secret", "type": "text", "hidden": true},
	} {
		if code, body := e.do("POST", "/api/admin/collections/posts/fields", f); code != 201 {
			e.t.Fatalf("add field %v: %d %v", f["name"], code, body)
		}
	}
}

func (e *testEnv) setRule(collection, op, rule string) {
	e.t.Helper()
	val := "null"
	if rule != "" {
		val = fmt.Sprintf("%q", rule)
	}
	if _, err := e.pool.Exec(context.Background(),
		`UPDATE _collections SET rules = jsonb_set(rules, $1, $2::jsonb) WHERE name = $3`,
		[]string{op}, val, collection); err != nil {
		e.t.Fatal(err)
	}
	e.svc.Invalidate() // ubah langsung di database: buang cache seperti setelah NOTIFY
}

func TestRecordCRUD(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)

	code, user := e.do("POST", "/api/collections/users/records", map[string]any{
		"email": "rani@contoh.id", "password": "rahasia123", "passwordConfirm": "rahasia123", "name": "Rani",
	})
	if code != 200 {
		t.Fatalf("create user: %d %v", code, user)
	}
	if _, leaked := user["password_hash"]; leaked {
		t.Fatal("password_hash must never be returned")
	}

	code, post := e.do("POST", "/api/collections/posts/records", map[string]any{
		"title": "Halo", "status": "published", "views": 12, "featured": true,
		"meta": map[string]any{"tags": []string{"a"}}, "published_at": "2026-12-01T09:00:00Z",
		"owner": user["id"], "secret": "jangan-bocor",
	})
	if code != 200 {
		t.Fatalf("create post: %d %v", code, post)
	}
	if _, leaked := post["secret"]; leaked {
		t.Fatal("hidden field returned")
	}
	if post["views"].(float64) != 12 || post["featured"] != true || post["owner"] != user["id"] {
		t.Errorf("unexpected values: %v", post)
	}
	if post["meta"].(map[string]any)["tags"].([]any)[0] != "a" {
		t.Errorf("json not round-tripped: %v", post["meta"])
	}
	// Nilai hidden tetap tersimpan di database.
	var secret string
	_ = e.pool.QueryRow(context.Background(), `SELECT secret FROM posts WHERE id = $1`, post["id"]).Scan(&secret)
	if secret != "jangan-bocor" {
		t.Errorf("hidden value not stored: %q", secret)
	}

	id := post["id"].(string)
	code, got := e.do("GET", "/api/collections/posts/records/"+id+"?expand=owner", nil)
	if code != 200 {
		t.Fatalf("view: %d", code)
	}
	owner := got["expand"].(map[string]any)["owner"].(map[string]any)
	if owner["email"] != "rani@contoh.id" || owner["password_hash"] != nil {
		t.Errorf("expand owner: %v", owner)
	}

	code, upd := e.do("PATCH", "/api/collections/posts/records/"+id, map[string]any{"title": "Halo lagi", "views": nil})
	if code != 200 || upd["title"] != "Halo lagi" || upd["views"] != nil || upd["status"] != "published" {
		t.Fatalf("update: %d %v", code, upd)
	}

	// User masih dirujuk post → 409.
	code, _ = e.do("DELETE", "/api/collections/users/records/"+user["id"].(string), nil)
	if code != 409 {
		t.Errorf("delete referenced user: %d", code)
	}
	code, _ = e.do("DELETE", "/api/collections/posts/records/"+id, nil)
	if code != 204 {
		t.Fatalf("delete: %d", code)
	}
	code, _ = e.do("GET", "/api/collections/posts/records/"+id, nil)
	if code != 404 {
		t.Errorf("after delete: %d", code)
	}
	code, _ = e.do("GET", "/api/collections/posts/records/bukan-uuid", nil)
	if code != 404 {
		t.Errorf("bad id: %d", code)
	}
}

func TestRecordValidation(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	cases := []struct {
		body  map[string]any
		field string
	}{
		{map[string]any{}, "title"},
		{map[string]any{"title": ""}, "title"},
		{map[string]any{"title": "a", "status": "lain"}, "status"},
		{map[string]any{"title": "a", "views": "banyak"}, "views"},
		{map[string]any{"title": "a", "featured": "ya"}, "featured"},
		{map[string]any{"title": "a", "published_at": "kemarin"}, "published_at"},
		{map[string]any{"title": "a", "owner": "bukan-uuid"}, "owner"},
		{map[string]any{"title": "a", "owner": "00000000-0000-4000-8000-000000000000"}, "owner"}, // FK
		{map[string]any{"title": "a", "nope": 1}, "nope"},
		{map[string]any{"title": "a", "created_at": "2020-01-01T00:00:00Z", "id": "x"}, ""}, // diabaikan
	}
	for _, c := range cases {
		code, body := e.do("POST", "/api/collections/posts/records", c.body)
		if c.field == "" {
			if code != 200 {
				t.Errorf("%v: expected ok, got %d %v", c.body, code, body)
			}
			continue
		}
		if code != 400 {
			t.Errorf("%v: got %d %v", c.body, code, body)
			continue
		}
		if _, ok := body["data"].(map[string]any)[c.field]; !ok {
			t.Errorf("%v: expected error on %s, got %v", c.body, c.field, body["data"])
		}
	}

	// Auth: password, email unik, password_hash tidak bisa ditulis.
	authCases := []struct {
		body  map[string]any
		field string
	}{
		{map[string]any{"email": "a@b.id"}, "password"},
		{map[string]any{"email": "a@b.id", "password": "pendek"}, "password"},
		{map[string]any{"email": "a@b.id", "password": "rahasia123", "passwordConfirm": "lain12345"}, "passwordConfirm"},
		{map[string]any{"email": "bukan-email", "password": "rahasia123"}, "email"},
		{map[string]any{"email": "a@b.id", "password": "rahasia123", "password_hash": "x"}, "password_hash"},
	}
	for _, c := range authCases {
		code, body := e.do("POST", "/api/collections/users/records", c.body)
		if code != 400 || body["data"].(map[string]any)[c.field] == nil {
			t.Errorf("%v: %d %v", c.body, code, body)
		}
	}
	e.do("POST", "/api/collections/users/records", map[string]any{"email": "Dup@b.id", "password": "rahasia123"})
	code, body := e.do("POST", "/api/collections/users/records", map[string]any{"email": "dup@B.id", "password": "rahasia123"})
	if code != 400 || body["data"].(map[string]any)["email"] == nil {
		t.Errorf("duplicate email: %d %v", code, body)
	}
}

func TestRecordListPaginationSortFields(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	for i := 1; i <= 25; i++ {
		code, body := e.do("POST", "/api/collections/posts/records", map[string]any{"title": fmt.Sprintf("post %02d", i), "views": i})
		if code != 200 {
			t.Fatalf("seed: %d %v", code, body)
		}
	}

	code, body := e.do("GET", "/api/collections/posts/records?page=2&perPage=10&sort=-views", nil)
	if code != 200 {
		t.Fatalf("list: %d %v", code, body)
	}
	if body["page"].(float64) != 2 || body["perPage"].(float64) != 10 || body["totalItems"].(float64) != 25 || body["totalPages"].(float64) != 3 {
		t.Errorf("paging meta: %v", body)
	}
	items := body["items"].([]any)
	if len(items) != 10 || items[0].(map[string]any)["views"].(float64) != 15 {
		t.Errorf("page 2 desc should start at 15, got %v", items[0])
	}

	code, body = e.do("GET", "/api/collections/posts/records?perPage=3&sort=title&fields=id,title", nil)
	first := body["items"].([]any)[0].(map[string]any)
	if code != 200 || first["title"] != "post 01" || len(first) != 2 {
		t.Errorf("fields/sort: %d %v", code, first)
	}

	for _, q := range []string{"sort=secret", "sort=nope", "fields=secret", "expand=title", "page=0", "perPage=1000", "page=abc"} {
		if code, body := e.do("GET", "/api/collections/posts/records?"+q, nil); code != 400 {
			t.Errorf("%s: %d %v", q, code, body)
		}
	}
	if code, _ := e.do("GET", "/api/collections/nope/records", nil); code != 404 {
		t.Errorf("unknown collection: %d", code)
	}
}

func TestRecordAccessDefaults(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	_, post := e.do("POST", "/api/collections/posts/records", map[string]any{"title": "rahasia"})
	id := post["id"].(string)

	// Collection baru terkunci: anonim tidak melihat apa pun, tanpa bocor keberadaan.
	code, body := e.anon("GET", "/api/collections/posts/records", nil)
	if code != 200 || body["totalItems"].(float64) != 0 || len(body["items"].([]any)) != 0 {
		t.Errorf("locked list: %d %v", code, body)
	}
	if code, _ := e.anon("GET", "/api/collections/posts/records/"+id, nil); code != 404 {
		t.Errorf("locked view: %d", code)
	}
	if code, _ := e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "x"}); code != 403 {
		t.Errorf("locked create: %d", code)
	}
	if code, _ := e.anon("PATCH", "/api/collections/posts/records/"+id, map[string]any{"title": "x"}); code != 404 {
		t.Errorf("locked update without view: %d", code)
	}
	if code, _ := e.anon("DELETE", "/api/collections/posts/records/"+id, nil); code != 404 {
		t.Errorf("locked delete without view: %d", code)
	}

	// list/view publik, update/delete tetap terkunci → 403 karena record terlihat.
	e.setRule("posts", "list", "@public")
	e.setRule("posts", "view", "@public")
	code, body = e.anon("GET", "/api/collections/posts/records", nil)
	if code != 200 || body["totalItems"].(float64) != 1 {
		t.Errorf("public list: %d %v", code, body)
	}
	if code, _ := e.anon("PATCH", "/api/collections/posts/records/"+id, map[string]any{"title": "x"}); code != 403 {
		t.Errorf("update with view: %d", code)
	}
	if code, _ := e.anon("DELETE", "/api/collections/posts/records/00000000-0000-4000-8000-000000000000", nil); code != 404 {
		t.Errorf("delete missing record: %d", code)
	}

	// Rule bersyarat belum dievaluasi → ditolak (deny by default).
	e.setRule("posts", "create", `@request.auth.id != ""`)
	if code, _ := e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "x"}); code != 403 {
		t.Errorf("conditional create: %d", code)
	}
	e.setRule("posts", "create", "@public")
	code, body = e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "dari publik"})
	if code != 200 {
		t.Errorf("public create: %d %v", code, body)
	}

	// Expand ke collection yang tidak boleh dilihat: diam-diam tidak di-expand.
	_, user := e.do("POST", "/api/collections/users/records", map[string]any{"email": "a@b.id", "password": "rahasia123"})
	e.do("PATCH", "/api/collections/posts/records/"+id, map[string]any{"owner": user["id"]})
	code, body = e.anon("GET", "/api/collections/posts/records/"+id+"?expand=owner", nil)
	if code != 200 || body["expand"] != nil {
		t.Errorf("expand of locked users should be skipped: %d %v", code, body)
	}

	// Anonim tidak boleh mengisi field sistem "verified" di collection auth.
	e.setRule("users", "create", "@public")
	code, body = e.anon("POST", "/api/collections/users/records", map[string]any{"email": "b@b.id", "password": "rahasia123", "verified": true})
	if code != 400 || !strings.Contains(fmt.Sprint(body["data"]), "verified") {
		t.Errorf("anon verified: %d %v", code, body)
	}
}

func TestDeleteAuthRecordCleansSessions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, user := e.do("POST", "/api/collections/users/records", map[string]any{"email": "a@b.id", "password": "rahasia123", "verified": true})
	if user["verified"] != true {
		t.Errorf("superuser should be able to set verified: %v", user)
	}
	id := user["id"].(string)
	_, _ = e.pool.Exec(ctx, `INSERT INTO _sessions (collection, record_id, refresh_token_hash, expires_at) VALUES ('users', $1, 'h1', now() + interval '1 day')`, id)
	_, _ = e.pool.Exec(ctx, `INSERT INTO _auth_tokens (collection, record_id, type, token_hash, expires_at) VALUES ('users', $1, 'otp', 't1', now() + interval '1 hour')`, id)
	if code, _ := e.do("DELETE", "/api/collections/users/records/"+id, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM _sessions) + (SELECT count(*) FROM _auth_tokens)`).Scan(&n)
	if n != 0 {
		t.Errorf("sessions/tokens left: %d", n)
	}
}
