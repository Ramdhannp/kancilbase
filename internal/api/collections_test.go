package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/api"
	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

type testEnv struct {
	t    *testing.T
	pool *pgxpool.Pool
	srv  *httptest.Server
	svc  *collections.Service
	api  *api.Server
}

// superuserHeader menandai request test sebagai superuser.
const superuserHeader = "X-Test-Superuser"

func isSuperuser(r *http.Request) bool { return r.Header.Get(superuserHeader) == "1" }

// userHeader berisi id pengguna yang dianggap login di test.
const userHeader = "X-Test-User"

func authRecord(r *http.Request) (map[string]any, error) {
	id := r.Header.Get(userHeader)
	if id == "" {
		id = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	switch id {
	case "":
		return nil, nil
	case "expired":
		return nil, errors.New("token kedaluwarsa")
	default:
		return map[string]any{"id": id}, nil
	}
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(context.Background(), pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	svc := &collections.Service{Pool: pool, AllowSchemaChanges: true}
	s := &api.Server{Pool: pool, Collections: svc, Records: &records.Service{Pool: pool}, IsSuperuser: isSuperuser, AuthRecord: authRecord}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &testEnv{t: t, pool: pool, srv: srv, svc: svc, api: s}
}

// do mengirim request sebagai superuser.
func (e *testEnv) do(method, path string, body any) (int, map[string]any) {
	e.t.Helper()
	return e.request(method, path, body, true)
}

// anon mengirim request tanpa sesi.
func (e *testEnv) anon(method, path string, body any) (int, map[string]any) {
	e.t.Helper()
	return e.request(method, path, body, false)
}

// as mengirim request sebagai pengguna biasa dengan id tertentu.
func (e *testEnv) as(userID, method, path string, body any) (int, map[string]any) {
	e.t.Helper()
	return e.send(method, path, body, map[string]string{userHeader: userID})
}

func (e *testEnv) request(method, path string, body any, superuser bool) (int, map[string]any) {
	e.t.Helper()
	h := map[string]string{}
	if superuser {
		h[superuserHeader] = "1"
	}
	return e.send(method, path, body, h)
}

func (e *testEnv) send(method, path string, body any, headers map[string]string) (int, map[string]any) {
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
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (e *testEnv) tableExists(name string) bool {
	var ok bool
	_ = e.pool.QueryRow(context.Background(), `SELECT to_regclass($1) IS NOT NULL`, name).Scan(&ok)
	return ok
}

func TestAdminRequiresGuard(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	s := &api.Server{Pool: pool, Collections: &collections.Service{Pool: pool}}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/admin/collections")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", resp.StatusCode)
	}
}

func TestCreateListGetCollection(t *testing.T) {
	e := newEnv(t)

	// Dry-run: SQL kembali, tidak ada tabel dibuat.
	code, body := e.do("POST", "/api/admin/collections?dryRun=true", map[string]any{"name": "posts"})
	if code != 200 || body["dryRun"] != true {
		t.Fatalf("dry run: %d %v", code, body)
	}
	if sql := body["sql"].([]any)[0].(string); !strings.Contains(sql, `CREATE TABLE "posts"`) {
		t.Errorf("unexpected sql %q", sql)
	}
	if e.tableExists("posts") {
		t.Fatal("dry run must not create table")
	}

	code, body = e.do("POST", "/api/admin/collections", map[string]any{"name": "posts", "type": "base"})
	if code != 201 {
		t.Fatalf("create: %d %v", code, body)
	}
	col := body["collection"].(map[string]any)
	rules := col["rules"].(map[string]any)
	for _, op := range []string{"list", "view", "create", "update", "delete"} {
		if rules[op] != nil {
			t.Errorf("new collection rule %s should be locked (null), got %v", op, rules[op])
		}
	}
	if !e.tableExists("posts") {
		t.Fatal("table posts not created")
	}

	code, body = e.do("GET", "/api/admin/collections", nil)
	if code != 200 {
		t.Fatalf("list: %d", code)
	}
	names := []string{}
	for _, it := range body["items"].([]any) {
		names = append(names, it.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "users,posts" {
		t.Errorf("names = %v", names)
	}

	code, body = e.do("GET", "/api/admin/collections/posts", nil)
	if code != 200 || body["recordCount"].(float64) != 0 {
		t.Fatalf("get by name: %d %v", code, body)
	}
	code, _ = e.do("GET", "/api/admin/collections/"+col["id"].(string), nil)
	if code != 200 {
		t.Fatalf("get by id: %d", code)
	}
	code, _ = e.do("GET", "/api/admin/collections/nope", nil)
	if code != 404 {
		t.Fatalf("missing: %d", code)
	}
}

func TestCreateValidation(t *testing.T) {
	e := newEnv(t)
	cases := []struct {
		body map[string]any
		code int
	}{
		{map[string]any{"name": ""}, 400},
		{map[string]any{"name": "_secret"}, 400},
		{map[string]any{"name": "Bad Name"}, 400},
		{map[string]any{"name": "Users"}, 400}, // sudah ada (case-insensitive)
		{map[string]any{"name": "x", "type": "view"}, 400},
		{map[string]any{"name": strings.Repeat("a", 64)}, 400},
	}
	for _, c := range cases {
		code, body := e.do("POST", "/api/admin/collections", c.body)
		if code != c.code {
			t.Errorf("%v: got %d %v", c.body, code, body)
		}
		if body["code"] == nil || body["message"] == nil || body["data"] == nil {
			t.Errorf("error body must have code/message/data: %v", body)
		}
	}
}

func TestCreateAuthCollection(t *testing.T) {
	e := newEnv(t)
	code, body := e.do("POST", "/api/admin/collections", map[string]any{"name": "members", "type": "auth"})
	if code != 201 {
		t.Fatalf("%d %v", code, body)
	}
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO members (email, password_hash) VALUES ('A@b.id', 'x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO members (email, password_hash) VALUES ('a@B.id', 'x')`); err == nil {
		t.Error("expected unique email index")
	}
}

func TestRenameCollectionUpdatesRelations(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"})
	// Tambah relation posts.owner → users langsung (endpoint field menyusul).
	if _, err := e.pool.Exec(ctx, `ALTER TABLE posts ADD COLUMN owner uuid REFERENCES users (id)`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE _collections SET fields = fields || '[{"name":"owner","type":"relation","relationTo":"users"}]'::jsonb WHERE name = 'posts'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO _sessions (collection, record_id, refresh_token_hash, expires_at) VALUES ('users', gen_random_uuid(), 'h', now() + interval '1 day')`); err != nil {
		t.Fatal(err)
	}

	code, body := e.do("PATCH", "/api/admin/collections/users?dryRun=1", map[string]any{"name": "members"})
	if code != 200 || !e.tableExists("users") {
		t.Fatalf("dry-run rename: %d %v", code, body)
	}

	code, body = e.do("PATCH", "/api/admin/collections/users", map[string]any{"name": "members"})
	if code != 200 {
		t.Fatalf("rename: %d %v", code, body)
	}
	if e.tableExists("users") || !e.tableExists("members") {
		t.Fatal("table not renamed")
	}
	posts, _ := e.svc.Get(ctx, "posts")
	if f, _ := posts.Field("owner"); f.RelationTo != "members" {
		t.Errorf("relation not updated: %+v", f)
	}
	var sessions int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM _sessions WHERE collection = 'members'`).Scan(&sessions)
	if sessions != 1 {
		t.Errorf("sessions not moved to new collection name")
	}

	code, _ = e.do("PATCH", "/api/admin/collections/members", map[string]any{"name": "posts"})
	if code != 400 {
		t.Errorf("rename to existing name: %d", code)
	}
}

func TestDeleteCollection(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"})
	_, _ = e.pool.Exec(ctx, `ALTER TABLE posts ADD COLUMN owner uuid REFERENCES users (id)`)
	_, _ = e.pool.Exec(ctx, `UPDATE _collections SET fields = fields || '[{"name":"owner","type":"relation","relationTo":"users"}]'::jsonb WHERE name = 'posts'`)

	code, body := e.do("DELETE", "/api/admin/collections/users", nil)
	if code != 409 || !strings.Contains(body["message"].(string), "posts.owner") {
		t.Fatalf("delete referenced: %d %v", code, body)
	}

	code, _ = e.do("DELETE", "/api/admin/collections/posts?dryRun=true", nil)
	if code != 200 || !e.tableExists("posts") {
		t.Fatal("dry-run delete must keep table")
	}
	code, _ = e.do("DELETE", "/api/admin/collections/posts", nil)
	if code != 200 || e.tableExists("posts") {
		t.Fatalf("delete: %d", code)
	}
	code, _ = e.do("GET", "/api/admin/collections/posts", nil)
	if code != 404 {
		t.Fatalf("after delete get: %d", code)
	}
}

func TestSchemaLockedInProduction(t *testing.T) {
	e := newEnv(t)
	e.svc.AllowSchemaChanges = false
	code, _ := e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"})
	if code != 403 {
		t.Fatalf("create when locked: %d", code)
	}
	// Dry-run tetap boleh untuk pratinjau.
	code, _ = e.do("POST", "/api/admin/collections?dryRun=true", map[string]any{"name": "posts"})
	if code != 200 {
		t.Fatalf("dry run when locked: %d", code)
	}
}
