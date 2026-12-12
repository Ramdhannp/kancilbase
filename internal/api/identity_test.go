package api_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/api"
	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

// newJWTEnv server mode normal: identitas dari access token (tanpa callback test).
func newJWTEnv(t *testing.T) *testEnv {
	t.Helper()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(context.Background(), pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	svc := &collections.Service{Pool: pool, AllowSchemaChanges: true}
	s := &api.Server{Pool: pool, Collections: svc, Records: &records.Service{Pool: pool}}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &testEnv{t: t, pool: pool, srv: srv, svc: svc, api: s}
}

func bearer(tok string) map[string]string { return map[string]string{"Authorization": "Bearer " + tok} }

func reason(out map[string]any) any {
	if d, ok := out["data"].(map[string]any); ok {
		return d["reason"]
	}
	return nil
}

func TestAdminGuardJWT(t *testing.T) {
	e := newJWTEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	su := login(e, "admin@contoh.id", "kancil12345")
	ctx := context.Background()

	hash, _ := auth.HashPassword("rahasia123")
	if _, err := e.pool.Exec(ctx, `INSERT INTO users (email, password_hash) VALUES ('rani@contoh.id', $1)`, hash); err != nil {
		t.Fatal(err)
	}
	_, _, user := e.postRaw("/api/collections/users/auth-with-password", map[string]any{"identity": "rani@contoh.id", "password": "rahasia123"})

	if code, out := e.send("GET", "/api/admin/collections", nil, nil); code != 401 || reason(out) != nil {
		t.Fatalf("tanpa token: %d %v", code, out)
	}
	if code, out := e.send("GET", "/api/admin/collections", nil, bearer("abc.def.ghi")); code != 401 || reason(out) != "invalid" {
		t.Fatalf("token palsu: %d %v", code, out)
	}
	if code, out := e.send("GET", "/api/admin/collections", nil, bearer(su["token"].(string))); code != 200 {
		t.Fatalf("superuser: %d %v", code, out)
	}
	if code, out := e.send("GET", "/api/admin/collections", nil, bearer(user["token"].(string))); code != 403 {
		t.Fatalf("pengguna biasa: %d %v", code, out)
	}

	// Kedaluwarsa: tanda tangan sah, exp lewat.
	secret, _ := auth.LoadOrCreateSecret(ctx, e.pool)
	claims, _ := auth.ParseToken(secret, su["token"].(string), time.Now())
	claims.ExpiresAt = time.Now().Add(-time.Second).Unix()
	old, _ := auth.SignToken(secret, *claims)
	if code, out := e.send("GET", "/api/admin/collections", nil, bearer(old)); code != 401 || reason(out) != "expired" {
		t.Fatalf("kedaluwarsa: %d %v", code, out)
	}
	// Token yang ditandatangani dengan sesi milik akun lain tidak diterima.
	forged := *claims
	forged.ExpiresAt, forged.Subject = time.Now().Add(time.Minute).Unix(), "00000000-0000-0000-0000-000000000001"
	tok, _ := auth.SignToken(secret, forged)
	if code, out := e.send("GET", "/api/admin/collections", nil, bearer(tok)); code != 401 || reason(out) != "revoked" {
		t.Fatalf("subject tidak cocok dengan sesi: %d %v", code, out)
	}

	// Logout langsung berlaku walau access token belum habis.
	e.send("POST", suLogout, nil, bearer(su["token"].(string)))
	if code, out := e.send("GET", "/api/admin/collections", nil, bearer(su["token"].(string))); code != 401 || reason(out) != "revoked" {
		t.Fatalf("setelah logout: %d %v", code, out)
	}
}

func TestUserTokenRulesJWT(t *testing.T) {
	e := newJWTEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	su := bearer(login(e, "admin@contoh.id", "kancil12345")["token"].(string))
	ctx := context.Background()
	if code, out := e.send("POST", "/api/admin/collections", map[string]any{"name": "notes"}, su); code != 201 {
		t.Fatalf("buat collection: %d %v", code, out)
	}
	for _, f := range []map[string]any{{"name": "body", "type": "text"}, {"name": "owner", "type": "relation", "relationTo": "users"}} {
		if code, out := e.send("POST", "/api/admin/collections/notes/fields", f, su); code != 201 {
			t.Fatalf("field: %d %v", code, out)
		}
	}
	rule := "owner = @request.auth.id"
	if code, out := e.send("PATCH", "/api/admin/collections/notes/rules", map[string]any{"rules": map[string]any{"list": rule, "view": rule, "create": rule}}, su); code != 200 {
		t.Fatalf("rules: %d %v", code, out)
	}
	hash, _ := auth.HashPassword("rahasia123")
	var uid string
	if err := e.pool.QueryRow(ctx, `INSERT INTO users (email, password_hash) VALUES ('rani@contoh.id', $1) RETURNING id::text`, hash).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	_, _, user := e.postRaw("/api/collections/users/auth-with-password", map[string]any{"identity": "rani@contoh.id", "password": "rahasia123"})
	rani := bearer(user["token"].(string))

	if code, out := e.send("POST", "/api/collections/notes/records", map[string]any{"body": "punya rani", "owner": uid}, rani); code != 200 && code != 201 {
		t.Fatalf("create sebagai pemilik: %d %v", code, out)
	}
	if code, _ := e.send("POST", "/api/collections/notes/records", map[string]any{"body": "x", "owner": uid}, nil); code != 401 {
		t.Fatalf("create anonim: %d", code)
	}
	code, out := e.send("GET", "/api/collections/notes/records", nil, rani)
	if code != 200 || len(out["items"].([]any)) != 1 {
		t.Fatalf("list pemilik: %d %v", code, out)
	}
	// Superuser melewati rule.
	if code, out := e.send("GET", "/api/collections/notes/records", nil, su); code != 200 || len(out["items"].([]any)) != 1 {
		t.Fatalf("list superuser: %d %v", code, out)
	}
	// Riwayat rule mencatat email superuser sebagai pelaku.
	if _, out := e.send("GET", "/api/admin/rules/history", nil, su); !containsString(out, "admin@contoh.id") {
		t.Fatalf("aktor riwayat rule: %v", out)
	}
	// Akun dihapus → sesinya ikut hilang → token ditolak.
	if _, err := e.pool.Exec(ctx, `DELETE FROM notes`); err != nil {
		t.Fatal(err)
	}
	if code, out := e.send("DELETE", "/api/collections/users/records/"+uid, nil, su); code != 204 {
		t.Fatalf("hapus user: %d %v", code, out)
	}
	if code, out := e.send("GET", "/api/collections/notes/records", nil, rani); code != 401 || reason(out) != "revoked" {
		t.Fatalf("token akun terhapus: %d %v", code, out)
	}
}

func containsString(v any, s string) bool {
	switch x := v.(type) {
	case string:
		return x == s
	case map[string]any:
		for _, e := range x {
			if containsString(e, s) {
				return true
			}
		}
	case []any:
		for _, e := range x {
			if containsString(e, s) {
				return true
			}
		}
	}
	return false
}

// EventSource tidak bisa mengirim header: ?token= dibaca sebagai access token.
func TestRealtimeTokenQueryJWT(t *testing.T) {
	e := newJWTEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	su := login(e, "admin@contoh.id", "kancil12345")["token"].(string)
	if code, out := e.send("POST", "/api/admin/collections", map[string]any{"name": "notes"}, bearer(su)); code != 201 {
		t.Fatalf("collection: %d %v", code, out)
	}
	e.send("PATCH", "/api/admin/collections/notes/rules", map[string]any{"rules": map[string]any{"list": `@request.auth.id != ""`}}, bearer(su))
	startRealtime(e)
	if code, _ := e.send("GET", "/api/realtime?topics=notes&token=abc.def.ghi", nil, nil); code != 401 {
		t.Fatalf("token palsu: %d", code)
	}
	if code, _ := e.send("GET", "/api/realtime?topics=notes", nil, nil); code != 403 && code != 401 {
		t.Fatalf("anonim: %d", code)
	}
	c := e.sse("notes&token="+su, nil)
	e.send("POST", "/api/collections/notes/records", map[string]any{}, bearer(su))
	if ev := c.next(); ev.Data["action"] != "create" {
		t.Fatalf("event: %+v", ev)
	}
}
