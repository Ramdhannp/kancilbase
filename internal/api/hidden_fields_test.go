package api_test

import (
	"context"
	"strings"
	"testing"
)

// TestHiddenFieldProtection: field hidden tidak pernah keluar (juga ke superuser), tidak bisa
// dipakai lewat fields/filter/sort, dan hanya bisa diisi superuser atau hook. Bagi pemanggil
// lain field hidden tidak bisa dibedakan dari field yang tidak ada.
func TestHiddenFieldProtection(t *testing.T) {
	e := newEnv(t)
	setupPosts(e) // posts.secret hidden
	if code, b := e.do("POST", "/api/admin/collections/users/fields", map[string]any{"name": "role", "type": "text", "hidden": true}); code != 201 {
		t.Fatalf("users.role: %d %v", code, b)
	}
	for _, op := range []string{"list", "view", "create", "update"} {
		e.setRule("posts", op, "@public")
	}
	e.setRule("users", "view", "id = @request.auth.id")
	e.setRule("users", "update", "id = @request.auth.id")
	_, u := e.do("POST", "/api/collections/users/records", map[string]any{
		"email": "rani@contoh.id", "password": "rahasia123", "passwordConfirm": "rahasia123", "role": "member"})
	uid := u["id"].(string)
	dbVal := func(table, col, id string) any {
		t.Helper()
		var v any
		if err := e.pool.QueryRow(context.Background(), `SELECT `+col+` FROM `+table+` WHERE id = $1`, id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}

	t.Run("pengguna tidak bisa memalsukan field hidden", func(t *testing.T) {
		code, out := e.as(uid, "PATCH", "/api/collections/users/records/"+uid, map[string]any{"role": "admin"})
		if code != 400 {
			t.Fatalf("status %d: %v", code, out)
		}
		_, unknown := e.as(uid, "PATCH", "/api/collections/users/records/"+uid, map[string]any{"nope": "admin"})
		if out["message"] != unknown["message"] {
			t.Errorf("pesan field hidden %q harus sama dengan field tak dikenal %q", out["message"], unknown["message"])
		}
		if v := dbVal("users", "role", uid); v != "member" {
			t.Fatalf("role berubah jadi %v", v)
		}
		if code, out := e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "a", "secret": "x"}); code != 400 {
			t.Fatalf("anon create dengan secret: %d %v", code, out)
		}
	})

	t.Run("superuser bisa mengisi tapi tidak menerima nilainya", func(t *testing.T) {
		code, out := e.do("PATCH", "/api/collections/users/records/"+uid, map[string]any{"role": "admin"})
		if code != 200 {
			t.Fatalf("%d %v", code, out)
		}
		if _, leaked := out["role"]; leaked {
			t.Fatalf("role ikut dikirim ke superuser: %v", out)
		}
		if v := dbVal("users", "role", uid); v != "admin" {
			t.Fatalf("role %v", v)
		}
		for _, path := range []string{"/api/collections/users/records/" + uid, "/api/collections/users/records?fields=*"} {
			code, _, raw := e.rawReq("GET", path, nil, map[string]string{superuserHeader: "1"})
			if code != 200 || strings.Contains(raw, `"role"`) || strings.Contains(raw, "password_hash") {
				t.Fatalf("%s membocorkan field hidden: %s", path, raw)
			}
		}
	})

	t.Run("hook boleh mengisi field hidden", func(t *testing.T) {
		withHooks(e, map[string]string{"posts.js": `
onRecordBeforeCreate((e) => { e.record.set("secret", "dari-hook"); e.next(); }, "posts");
`})
		defer func() { e.api.Hooks, e.api.Records.Hooks = nil, nil }()
		code, out := e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "lewat hook"})
		if code != 200 {
			t.Fatalf("%d %v", code, out)
		}
		if _, leaked := out["secret"]; leaked {
			t.Fatalf("secret ikut dikirim: %v", out)
		}
		if v := dbVal("posts", "secret", out["id"].(string)); v != "dari-hook" {
			t.Fatalf("secret %v", v)
		}
	})

	t.Run("hidden tidak bisa dibaca lewat fields, expand, filter, sort", func(t *testing.T) {
		for _, q := range []string{
			"fields=secret", "fields=id,expand.owner.password_hash&expand=owner", "fields=id,expand.owner.role&expand=owner",
			"filter=secret%3D%22x%22", "filter=owner.role%3D%22admin%22", "sort=secret",
		} {
			code, out := e.do("GET", "/api/collections/posts/records?"+q, nil)
			if code != 400 {
				t.Errorf("%s: %d %v", q, code, out)
			}
		}
		_, nope := e.do("GET", "/api/collections/posts/records?fields=nope", nil)
		_, sec := e.do("GET", "/api/collections/posts/records?fields=secret", nil)
		if nope["message"] != "Field “nope” tidak ada." || sec["message"] != "Field “secret” tidak ada." {
			t.Errorf("fields hidden harus seperti field tak ada: %v / %v", nope["message"], sec["message"])
		}
	})

	t.Run("relasi balik lewat field relation hidden ditolak", func(t *testing.T) {
		e.do("POST", "/api/admin/collections", map[string]any{"name": "audits"})
		e.do("POST", "/api/admin/collections/audits/fields", map[string]any{"name": "post", "type": "relation", "relationTo": "posts", "hidden": true})
		code, out := e.do("GET", "/api/collections/posts/records?expand=audits_via_post", nil)
		if code != 400 {
			t.Fatalf("expand lewat FK hidden: %d %v", code, out)
		}
	})
}
