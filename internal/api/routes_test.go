package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestCollectionRoutesMethodNotAllowed(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)

	req, _ := http.NewRequest("PUT", e.srv.URL+"/api/collections/posts/records", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 405 || resp.Header.Get("Allow") != "GET, POST" {
		t.Fatalf("PUT list: %d allow=%q", resp.StatusCode, resp.Header.Get("Allow"))
	}
	code, body := e.do("POST", "/api/collections/posts/records/abc", map[string]any{})
	if code != 405 || body["code"].(float64) != 405 {
		t.Fatalf("POST item: %d %v", code, body)
	}
}

func TestCollectionRoutesUnknownAndInternal(t *testing.T) {
	e := newEnv(t)
	if code, body := e.do("GET", "/api/collections/nope/records", nil); code != 404 || body["message"] == nil {
		t.Fatalf("unknown: %d %v", code, body)
	}
	// Collection internal tidak dilayani lewat REST publik, walau tercatat di _collections.
	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO _collections (name, type, fields, rules, is_system) VALUES ('_internal', 'base', '[]', DEFAULT, true)`); err != nil {
		t.Fatal(err)
	}
	e.svc.Invalidate()
	if code, _ := e.do("GET", "/api/collections/_internal/records", nil); code != 404 {
		t.Fatalf("internal: %d", code)
	}
}

func TestNewCollectionRoutableImmediately(t *testing.T) {
	e := newEnv(t)
	// Isi cache dulu.
	if code, _ := e.do("GET", "/api/collections/users/records", nil); code != 200 {
		t.Fatalf("users: %d", code)
	}
	e.do("POST", "/api/admin/collections", map[string]any{"name": "notes"})
	if code, body := e.do("GET", "/api/collections/notes/records", nil); code != 200 {
		t.Fatalf("new collection not routable: %d %v", code, body)
	}
	// Rename: nama lama hilang, nama baru langsung jalan.
	e.do("PATCH", "/api/admin/collections/notes", map[string]any{"name": "memos"})
	if code, _ := e.do("GET", "/api/collections/notes/records", nil); code != 404 {
		t.Fatalf("old name still routable: %d", code)
	}
	if code, _ := e.do("GET", "/api/collections/memos/records", nil); code != 200 {
		t.Fatalf("renamed: %d", code)
	}
}

func TestCacheInvalidatedByNotify(t *testing.T) {
	e := newEnv(t)
	e.svc.CacheTTL = time.Hour // hanya NOTIFY yang boleh membuang cache
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = e.svc.Listen(ctx) }()

	if _, err := e.svc.Lookup(ctx, "users"); err != nil {
		t.Fatal(err)
	}
	// Instance lain mengubah metadata lalu NOTIFY.
	if _, err := e.pool.Exec(ctx, `UPDATE _collections SET rules = jsonb_set(rules, '{list}', '"@public"') WHERE name = 'users'`); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // beri waktu LISTEN tersambung
	if _, err := e.pool.Exec(ctx, `SELECT pg_notify('kancil_schema', '')`); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c, err := e.svc.Lookup(ctx, "users")
		if err != nil {
			t.Fatal(err)
		}
		if c.Rules.List != nil && *c.Rules.List == "@public" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("cache tidak dibuang setelah NOTIFY")
}
