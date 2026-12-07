package collections_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func str(s string) *string { return &s }

func TestRulesStorage(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	svc := &collections.Service{Pool: pool, AllowSchemaChanges: true}
	if _, err := svc.Create(ctx, "posts", "base", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddField(ctx, "posts", schema.Field{Name: "owner", Type: schema.FieldRelation, RelationTo: "users"}, false); err != nil {
		t.Fatal(err)
	}

	// Database menolak bentuk rules yang salah.
	for _, bad := range []string{
		`{"list":null}`,
		`{"list":null,"view":null,"create":null,"update":null,"delete":null,"extra":null}`,
		`{"list":true,"view":null,"create":null,"update":null,"delete":null}`,
		`[]`,
	} {
		if _, err := pool.Exec(ctx, `UPDATE _collections SET rules = $1::jsonb WHERE name = 'posts'`, bad); err == nil {
			t.Errorf("constraint should reject %s", bad)
		}
	}

	// Validasi rule terhadap skema.
	svc.AllowSchemaChanges = false // rule tetap boleh diubah walau skema dikunci
	for _, c := range []struct {
		rules schema.Rules
		field string
	}{
		{schema.Rules{List: str("owner = ")}, "rules.list"},
		{schema.Rules{View: str("nope = 1")}, "rules.view"},
		{schema.Rules{Update: str("owner.nope = 'x'")}, "rules.update"},
		{schema.Rules{Delete: str(strings.Repeat("a", collections.MaxRuleLength+1))}, "rules.delete"},
	} {
		_, _, err := svc.UpdateRules(ctx, "posts", c.rules, collections.Actor{Display: "admin@x"}, false)
		var verr *schema.ValidationError
		if !errors.As(err, &verr) || verr.Field != c.field {
			t.Errorf("%+v: want ValidationError %s, got %v", c.rules, c.field, err)
		}
	}

	// Dry run: tidak tersimpan, tidak tercatat.
	_, changes, err := svc.UpdateRules(ctx, "posts", schema.Rules{List: str("@public")}, collections.Actor{Display: "admin@x"}, true)
	if err != nil || len(changes) != 1 {
		t.Fatalf("dry run: %v %v", changes, err)
	}
	if c, _ := svc.Get(ctx, "posts"); c.Rules.List != nil {
		t.Fatal("dry run saved rules")
	}

	// Simpan: rule hidden field boleh (owner.password_hash), string kosong = null.
	c, changes, err := svc.UpdateRules(ctx, "posts", schema.Rules{
		List:   str(" @public "),
		View:   str(`owner = @request.auth.id`),
		Create: str("   "),
		Update: str(`owner.password_hash != ""`),
	}, collections.Actor{Collection: "_superusers", Display: "admin@x"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if *c.Rules.List != "@public" || c.Rules.Create != nil || len(changes) != 3 {
		t.Fatalf("saved: %+v changes=%d", c.Rules, len(changes))
	}
	// Tanpa perubahan: tidak ada entri baru.
	if _, ch, _ := svc.UpdateRules(ctx, "posts", c.Rules, collections.Actor{}, false); len(ch) != 0 {
		t.Fatalf("no-op update logged %d changes", len(ch))
	}
	// Cache ikut diperbarui.
	got, _ := svc.Lookup(ctx, "posts")
	if got.Rules.View == nil || *got.Rules.View != "owner = @request.auth.id" {
		t.Fatalf("cache not invalidated: %+v", got.Rules)
	}

	// Ubah lagi lalu rename: riwayat mengikuti id collection.
	svc.AllowSchemaChanges = true
	if _, _, err := svc.UpdateRules(ctx, "posts", schema.Rules{List: str("@public"), View: str("@public")}, collections.Actor{Display: "rani@x"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Rename(ctx, "posts", "articles", false); err != nil {
		t.Fatal(err)
	}
	hist, err := svc.RuleHistory(ctx, "articles", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 5 {
		t.Fatalf("history entries: %d %+v", len(hist), hist)
	}
	latest := hist[0]
	if latest.Actor != "rani@x" || latest.Op != "update" || latest.Before == nil || latest.After != nil || latest.CollectionID != got.ID || latest.At.IsZero() || latest.ID == "" {
		t.Errorf("latest entry: %+v", latest)
	}
	ops := map[string]int{}
	for _, h := range hist {
		ops[h.Op]++
	}
	if ops["view"] != 2 || ops["update"] != 2 || ops["list"] != 1 {
		t.Errorf("ops: %v", ops)
	}
	var actorCol string
	_ = pool.QueryRow(ctx, `SELECT coalesce(actor_collection,'') FROM _logs WHERE data->>'actor' = 'admin@x' LIMIT 1`).Scan(&actorCol)
	if actorCol != "_superusers" {
		t.Errorf("actor_collection: %q", actorCol)
	}
	if _, _, err := svc.UpdateRules(ctx, "nope", schema.Rules{}, collections.Actor{}, false); !errors.Is(err, collections.ErrNotFound) {
		t.Errorf("unknown collection: %v", err)
	}
}
