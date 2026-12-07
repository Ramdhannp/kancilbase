package api_test

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/records"
)

// countingRunner menghitung berapa kali hook before* benar-benar dijalankan.
type countingRunner struct {
	records.HookRunner
	before atomic.Int32
}

func (c *countingRunner) RunBefore(ctx context.Context, ev *records.HookEvent) error {
	c.before.Add(1)
	return c.HookRunner.RunBefore(ctx, ev)
}

// Akses ditolak (401/403/404) → hook before* tidak pernah dipanggil; efek sampingnya tidak terjadi.
func TestBeforeHooksSkippedWhenDenied(t *testing.T) {
	e := newEnv(t)
	alice, bob := seedRead(e)
	withHooks(e, map[string]string{"all.js": `
onRecordBeforeCreate((e) => e.next(), "posts");
onRecordBeforeUpdate((e) => e.next(), "posts");
onRecordBeforeDelete((e) => e.next(), "posts");
`})
	counter := &countingRunner{HookRunner: e.api.Records.Hooks}
	e.api.Records.Hooks = counter

	e.setRule("posts", "list", "@public")
	e.setRule("posts", "view", `status = "published" || owner = @request.auth.id`)
	e.setRule("posts", "create", `@request.auth.id != "" && owner = @request.auth.id`)
	e.setRule("posts", "update", `@request.auth.id != "" && owner = @request.auth.id`)
	e.setRule("posts", "delete", "") // hanya superuser

	_, all := e.do("GET", listPath("owner = '"+alice+"'"), nil)
	var published, draft string
	for _, it := range all["items"].([]any) {
		p := it.(map[string]any)
		if p["status"] == "published" {
			published = "/api/collections/posts/records/" + p["id"].(string)
		} else {
			draft = "/api/collections/posts/records/" + p["id"].(string)
		}
	}

	check := func(name string, want, got int) {
		if got != want {
			t.Errorf("%s: want %d got %d", name, want, got)
		}
	}
	code, _ := e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "x"})
	check("create anonim", 401, code)
	code, _ = e.anon("PATCH", published, map[string]any{"title": "x"})
	check("update anonim", 401, code)
	code, _ = e.as(bob, "PATCH", draft, map[string]any{"title": "x"})
	check("update tanpa view", 404, code)
	code, _ = e.as(bob, "PATCH", published, map[string]any{"title": "x"})
	check("update bukan pemilik", 403, code)
	code, _ = e.as(alice, "DELETE", published, nil)
	check("delete rule kosong", 403, code)
	code, _ = e.as(bob, "DELETE", draft, nil)
	check("delete tanpa view", 404, code)
	code, _ = e.as(alice, "PATCH", "/api/collections/posts/records/00000000-0000-0000-0000-000000000000", map[string]any{"title": "x"})
	check("update record tidak ada", 404, code)

	if n := counter.before.Load(); n != 0 {
		t.Fatalf("hook before* dipanggil %d kali padahal akses ditolak", n)
	}

	// Akses sah → hook berjalan tepat sekali per operasi.
	if code, _ := e.as(alice, "PATCH", published, map[string]any{"title": "sah"}); code != 200 {
		t.Fatalf("update sah: %d", code)
	}
	if code, _ := e.do("DELETE", draft, nil); code != 204 {
		t.Fatalf("delete superuser: %d", code)
	}
	if n := counter.before.Load(); n != 2 {
		t.Fatalf("hook dipanggil %d kali, harus 2", n)
	}
}
