package collections_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func newRegistrySvc(t *testing.T) (*collections.Service, context.Context) {
	t.Helper()
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	svc := &collections.Service{Pool: pool, AllowSchemaChanges: true, CacheTTL: time.Hour}
	if _, err := svc.Create(ctx, "posts", "base", false); err != nil {
		t.Fatal(err)
	}
	for _, f := range []schema.Field{
		{Name: "title", Type: schema.FieldText, Required: true},
		{Name: "owner", Type: schema.FieldRelation, RelationTo: "users", Required: true},
		{Name: "secret", Type: schema.FieldText, Hidden: true},
	} {
		if _, err := svc.AddField(ctx, "posts", f, false); err != nil {
			t.Fatal(err)
		}
	}
	return svc, ctx
}

func TestRegistryMeta(t *testing.T) {
	svc, ctx := newRegistrySvc(t)
	m, err := svc.Meta(ctx, "posts")
	if err != nil {
		t.Fatal(err)
	}
	if !m.Routable || m.LabelField != "title" || m.Collection().Name != "posts" {
		t.Fatalf("meta: %+v", m)
	}
	owner, ok := m.Field("owner")
	if !ok || !owner.Expandable || !owner.Filterable || !owner.Sortable || owner.RelationTo != "users" {
		t.Fatalf("owner: %+v", owner)
	}
	secret, _ := m.Field("secret")
	if secret.Filterable || secret.Sortable || secret.Expandable {
		t.Fatalf("hidden field harus tidak bisa difilter/diurutkan: %+v", secret)
	}
	title, _ := m.Field("title")
	if title.Expandable {
		t.Fatal("text tidak bisa di-expand")
	}

	users, err := svc.Meta(ctx, "users")
	if err != nil {
		t.Fatal(err)
	}
	if len(users.Incoming) != 1 || users.Incoming[0] != (collections.RelationRef{Collection: "posts", Field: "owner", Required: true, Expand: "posts_via_owner"}) {
		t.Fatalf("incoming users: %+v", users.Incoming)
	}
	if users.LabelField != "email" && users.LabelField != "name" {
		t.Fatalf("label users: %s", users.LabelField)
	}
	// Dicari lewat id juga bisa.
	byID, err := svc.Meta(ctx, m.ID)
	if err != nil || byID != m {
		t.Fatalf("meta by id: %v %v", byID, err)
	}
	if _, err := svc.Meta(ctx, "tidak_ada"); err != collections.ErrNotFound {
		t.Fatalf("not found: %v", err)
	}

	snap, err := svc.Registry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(snap.Collections); i++ {
		if snap.Collections[i-1].Name >= snap.Collections[i].Name {
			t.Fatal("registri harus urut nama")
		}
	}
	// Perubahan skema lewat service membangun ulang registri (generasi naik).
	if _, err := svc.AddField(ctx, "posts", schema.Field{Name: "views", Type: schema.FieldNumber}, false); err != nil {
		t.Fatal(err)
	}
	snap2, err := svc.Registry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap2.Generation <= snap.Generation {
		t.Fatalf("generasi tidak naik: %d → %d", snap.Generation, snap2.Generation)
	}
	if m2, _ := svc.Meta(ctx, "posts"); func() bool { _, ok := m2.Field("views"); return !ok }() {
		t.Fatal("field baru tidak muncul di registri")
	}
}

// Banyak request bersamaan setelah cache dibuang hanya memicu satu pembacaan _collections.
func TestRegistrySingleReload(t *testing.T) {
	svc, ctx := newRegistrySvc(t)
	before, err := svc.Registry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	svc.Invalidate()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.Lookup(ctx, "posts"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	after, err := svc.Registry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.Generation != before.Generation+1 {
		t.Fatalf("diharapkan tepat 1 reload, generasi %d → %d", before.Generation, after.Generation)
	}
}

// Perubahan skema (Invalidate) di tengah pemuatan tidak boleh menyimpan metadata lama sebagai segar.
func TestRegistryReloadRaceWithInvalidate(t *testing.T) {
	svc, ctx := newRegistrySvc(t)
	svc.Invalidate()
	once := false
	collections.SetAfterListHook(svc, func() {
		if once {
			return
		}
		once = true
		// Instance lain mengubah rule setelah kita membaca _collections, lalu cache dibuang.
		if _, err := svc.Pool.Exec(ctx, `UPDATE _collections SET rules = jsonb_set(rules, '{list}', '"@public"') WHERE name = 'posts'`); err != nil {
			t.Error(err)
		}
		svc.Invalidate()
	})
	c, err := svc.Lookup(ctx, "posts")
	if err != nil {
		t.Fatal(err)
	}
	if c.Rules.List == nil || *c.Rules.List != "@public" {
		t.Fatalf("cache menyimpan metadata lama: list = %v", c.Rules.List)
	}
}
