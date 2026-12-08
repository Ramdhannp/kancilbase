package api_test

import (
	"context"
	"strings"
	"testing"
)

func fieldNames(col map[string]any) string {
	var names []string
	for _, f := range col["fields"].([]any) {
		names = append(names, f.(map[string]any)["name"].(string))
	}
	return strings.Join(names, ",")
}

func (e *testEnv) columnNullable(table, column string) (exists, nullable bool) {
	var isNullable string
	err := e.pool.QueryRow(context.Background(),
		`SELECT is_nullable FROM information_schema.columns WHERE table_name = $1 AND column_name = $2`, table, column).Scan(&isNullable)
	if err != nil {
		return false, false
	}
	return true, isNullable == "YES"
}

func TestAddFieldTypes(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"})

	fields := []map[string]any{
		{"name": "title", "type": "text", "required": true},
		{"name": "views", "type": "number"},
		{"name": "featured", "type": "bool", "required": true}, // required diabaikan untuk bool
		{"name": "published_at", "type": "date"},
		{"name": "meta", "type": "json"},
		{"name": "owner", "type": "relation", "relationTo": "users"},
		{"name": "cover", "type": "file", "mimeTypes": []string{"image/png"}},
		{"name": "status", "type": "select", "options": []string{"draft", "published"}},
		{"name": "secret", "type": "text", "hidden": true},
	}
	for _, f := range fields {
		code, body := e.do("POST", "/api/admin/collections/posts/fields", f)
		if code != 201 {
			t.Fatalf("add %v: %d %v", f["name"], code, body)
		}
	}
	code, body := e.do("GET", "/api/admin/collections/posts", nil)
	if code != 200 {
		t.Fatal(code)
	}
	if got := fieldNames(body); got != "id,title,views,featured,published_at,meta,owner,cover,status,secret,created_at,updated_at" {
		t.Errorf("field order: %s", got)
	}
	if _, nullable := e.columnNullable("posts", "title"); nullable {
		t.Error("title should be NOT NULL")
	}
	// Nilai default file size terisi; bool tidak menyimpan required.
	for _, f := range body["fields"].([]any) {
		m := f.(map[string]any)
		if m["name"] == "cover" && m["maxSizeMB"].(float64) != 5 {
			t.Errorf("cover maxSizeMB = %v", m["maxSizeMB"])
		}
		if m["name"] == "featured" && m["required"] != nil {
			t.Errorf("bool should not be required: %v", m)
		}
	}
	// FK asli ke users.
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO posts (title, owner) VALUES ('x', gen_random_uuid())`); err == nil {
		t.Error("expected foreign key violation")
	}
}

func TestAddFieldValidation(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"})
	e.do("POST", "/api/admin/collections/posts/fields", map[string]any{"name": "title", "type": "text"})
	cases := []map[string]any{
		{"name": "title", "type": "text"},                                  // dobel
		{"name": "created_at", "type": "date"},                             // reserved
		{"name": "Bad", "type": "text"},                                    // format
		{"name": "x", "type": "money"},                                     // tipe
		{"name": "x", "type": "relation"},                                  // tanpa tujuan
		{"name": "x", "type": "relation", "relationTo": "nope"},            // tujuan tidak ada
		{"name": "x", "type": "select", "options": []string{}},             // tanpa opsi
		{"name": "x", "type": "select", "options": []string{"a", "a"}},     // opsi dobel
		{"name": "x", "type": "file", "maxSizeMB": 500},                    // terlalu besar
		{"name": "x", "type": "file", "mimeTypes": []string{"bukan mime"}}, // MIME
	}
	for _, f := range cases {
		if code, body := e.do("POST", "/api/admin/collections/posts/fields", f); code != 400 {
			t.Errorf("%v: %d %v", f, code, body)
		}
	}

	// Field wajib tidak boleh ditambah saat sudah ada record.
	_, _ = e.pool.Exec(context.Background(), `INSERT INTO posts (title) VALUES ('a')`)
	code, body := e.do("POST", "/api/admin/collections/posts/fields", map[string]any{"name": "slug", "type": "text", "required": true})
	if code != 400 || !strings.Contains(body["message"].(string), "1 record") {
		t.Errorf("required with rows: %d %v", code, body)
	}
	// Collection sistem / field di collection tak ada.
	if code, _ := e.do("POST", "/api/admin/collections/nope/fields", map[string]any{"name": "a", "type": "text"}); code != 404 {
		t.Errorf("missing collection: %d", code)
	}
}

func TestUpdateField(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"})
	e.do("POST", "/api/admin/collections/posts/fields", map[string]any{"name": "views", "type": "number"})
	_, _ = e.pool.Exec(ctx, `UPDATE _collections SET rules = jsonb_set(rules, '{list}', '"views > 10"') WHERE name = 'posts'`)
	_, _ = e.pool.Exec(ctx, `INSERT INTO posts (views) VALUES (1), (NULL)`)

	// Jadikan wajib saat ada NULL → ditolak.
	code, body := e.do("PATCH", "/api/admin/collections/posts/fields/views", map[string]any{"name": "views", "type": "number", "required": true})
	if code != 400 || !strings.Contains(body["message"].(string), "1 record") {
		t.Fatalf("required with nulls: %d %v", code, body)
	}
	_, _ = e.pool.Exec(ctx, `UPDATE posts SET views = 0 WHERE views IS NULL`)

	// Dry-run tidak mengubah apa pun.
	code, body = e.do("PATCH", "/api/admin/collections/posts/fields/views?dryRun=1", map[string]any{"name": "view_count", "required": true})
	if code != 200 || len(body["sql"].([]any)) != 2 {
		t.Fatalf("dry run: %d %v", code, body)
	}
	if exists, _ := e.columnNullable("posts", "views"); !exists {
		t.Fatal("dry run renamed column")
	}

	code, body = e.do("PATCH", "/api/admin/collections/posts/fields/views", map[string]any{"name": "view_count", "required": true})
	if code != 200 {
		t.Fatalf("update: %d %v", code, body)
	}
	if exists, nullable := e.columnNullable("posts", "view_count"); !exists || nullable {
		t.Errorf("view_count exists=%v nullable=%v", exists, nullable)
	}
	if w, _ := body["warnings"].([]any); len(w) != 1 {
		t.Errorf("expected rule warning, got %v", body["warnings"])
	}

	// Tipe hanya bisa diubah ke tipe yang kompatibel, dan konversi data butuh konfirmasi.
	if code, _ := e.do("PATCH", "/api/admin/collections/posts/fields/view_count", map[string]any{"name": "view_count", "type": "bool"}); code != 400 {
		t.Errorf("incompatible type change: %d", code)
	}
	if code, body := e.do("PATCH", "/api/admin/collections/posts/fields/view_count", map[string]any{"name": "view_count", "type": "text", "required": true}); code != 409 || body["data"].(map[string]any)["code"] != "confirmation_required" || !strings.Contains(body["message"].(string), "mengubah data") {
		t.Errorf("unconfirmed type change: %d %v", code, body)
	}
	code, body = e.do("PATCH", "/api/admin/collections/posts/fields/view_count?confirm=posts", map[string]any{"name": "view_count", "type": "text", "required": true})
	if code != 200 {
		t.Fatalf("confirmed type change: %d %v", code, body)
	}
	if exists, nullable := e.columnNullable("posts", "view_count"); !exists || nullable {
		t.Errorf("after type change view_count exists=%v nullable=%v", exists, nullable)
	}
	// Field sistem tidak bisa diubah.
	if code, _ := e.do("PATCH", "/api/admin/collections/posts/fields/created_at", map[string]any{"name": "dibuat"}); code != 409 {
		t.Errorf("system field: %d", code)
	}
	if code, _ := e.do("PATCH", "/api/admin/collections/posts/fields/nope", map[string]any{"name": "x"}); code != 404 {
		t.Errorf("missing field: %d", code)
	}
}

func TestDeleteField(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"})
	e.do("POST", "/api/admin/collections/posts/fields", map[string]any{"name": "owner", "type": "relation", "relationTo": "users"})
	_, _ = e.pool.Exec(ctx, `UPDATE _collections SET rules = jsonb_set(rules, '{update}', '"@request.auth.id = owner"') WHERE name = 'posts'`)
	_, _ = e.pool.Exec(ctx, `INSERT INTO users (id, email, password_hash) VALUES ('00000000-0000-4000-8000-000000000001', 'a@b.id', 'x')`)
	_, _ = e.pool.Exec(ctx, `INSERT INTO posts (owner) VALUES ('00000000-0000-4000-8000-000000000001')`)

	code, body := e.do("DELETE", "/api/admin/collections/posts/fields/owner?dryRun=true", nil)
	if code != 200 || len(body["warnings"].([]any)) != 2 {
		t.Fatalf("dry run: %d %v", code, body)
	}
	if exists, _ := e.columnNullable("posts", "owner"); !exists {
		t.Fatal("dry run dropped column")
	}
	// Kolom berisi data: tanpa konfirmasi (atau konfirmasi salah) ditolak 409 dan tidak berubah.
	for _, q := range []string{"", "?confirm=users"} {
		code, body = e.do("DELETE", "/api/admin/collections/posts/fields/owner"+q, nil)
		data, _ := body["data"].(map[string]any)
		if code != 409 || data["code"] != "confirmation_required" || data["confirmWord"] != "posts" || len(data["impacts"].([]any)) != 1 {
			t.Fatalf("unconfirmed delete %q: %d %v", q, code, body)
		}
		if exists, _ := e.columnNullable("posts", "owner"); !exists {
			t.Fatal("unconfirmed delete dropped column")
		}
	}
	code, body = e.do("DELETE", "/api/admin/collections/posts/fields/owner?confirm=posts", nil)
	if code != 200 || fieldNames(body["collection"].(map[string]any)) != "id,created_at,updated_at" {
		t.Fatalf("delete: %d %v", code, body)
	}
	if exists, _ := e.columnNullable("posts", "owner"); exists {
		t.Fatal("column still exists")
	}
	// Setelah relation hilang, users boleh dihapus (FK ikut hilang).
	if code, _ := e.do("DELETE", "/api/admin/collections/posts/fields/id", nil); code != 409 {
		t.Errorf("delete system field: %d", code)
	}
}
