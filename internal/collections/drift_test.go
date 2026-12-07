package collections_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func TestRuleDriftAndMigrationRuleConflicts(t *testing.T) {
	ctx := context.Background()
	devDB, _ := testutil.NewDB(t)
	prodDB, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, devDB, migrate.System()); err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Up(ctx, prodDB, migrate.System()); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "migrations")
	dev := &collections.Service{Pool: devDB, Env: collections.EnvDev, Migrations: &migrate.Generator{Dir: dir}}
	prod := &collections.Service{Pool: prodDB, Env: collections.EnvProduction}
	read := func() []migrate.Migration {
		migs, err := migrate.FromFS(os.DirFS(dir), ".", "")
		if err != nil {
			t.Fatal(err)
		}
		return migs
	}

	if _, err := dev.Create(ctx, "posts", "base", false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := dev.UpdateRules(ctx, "posts", schema.Rules{List: ptr("@public"), View: ptr("@public")}, collections.Actor{}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.UpChecked(ctx, prodDB, read(), migrate.UpOptions{}); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	if items, err := prod.RuleDrift(ctx, read()); err != nil || len(items) != 0 {
		t.Fatalf("no drift after deploy: %+v %v", items, err)
	}

	// Hotfix langsung di production.
	if _, _, err := prod.UpdateRules(ctx, "posts", schema.Rules{List: ptr("@public"), View: ptr("@request.auth.id != \"\"")}, collections.Actor{Display: "ops@x", Reason: "bocor"}, false); err != nil {
		t.Fatal(err)
	}
	items, err := prod.WarnRuleDrift(ctx, read())
	if err != nil || len(items) != 1 || items[0].Op != "view" || items[0].InFiles != "@public" || items[0].ChangedBy != "ops@x" || items[0].Reason != "bocor" || items[0].Env != "production" {
		t.Fatalf("drift: %+v %v", items, err)
	}

	// Dev mengubah rule lain di collection yang sama; file barunya mengira view masih @public.
	if _, _, err := dev.UpdateRules(ctx, "posts", schema.Rules{List: ptr("id != \"\""), View: ptr("@public")}, collections.Actor{}, false); err != nil {
		t.Fatal(err)
	}
	rep, err := migrate.Preview(ctx, prodDB, read())
	if err != nil || len(rep.Files) != 1 || rep.Blocked {
		t.Fatalf("preview: %+v %v", rep, err)
	}
	conf := rep.Files[0].Conflicts
	if len(conf) != 1 || conf[0].Key != "rules.view" || conf[0].Incoming != "@public" || conf[0].Message == "" {
		t.Fatalf("rule conflicts: %+v", conf)
	}

	var need *migrate.ConfirmationRequired
	if _, err := migrate.UpChecked(ctx, prodDB, read(), migrate.UpOptions{}); !errors.As(err, &need) {
		t.Fatalf("rule conflict must need force: %v", err)
	}
	if ran, err := migrate.UpChecked(ctx, prodDB, read(), migrate.UpOptions{Force: true}); err != nil || len(ran) != 1 {
		t.Fatalf("forced: %v %v", ran, err)
	}
	var n int
	_ = prodDB.QueryRow(ctx, `SELECT count(*) FROM _logs WHERE data->>'kind' = 'rule_overwritten' AND data->>'op' = 'view' AND level = 'warn'`).Scan(&n)
	if n != 1 {
		t.Errorf("overwrite audit rows: %d", n)
	}
	if items, _ := prod.RuleDrift(ctx, read()); len(items) != 0 {
		t.Errorf("drift after forced deploy: %+v", items)
	}
}
