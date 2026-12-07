package collections_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func TestStartupCheckWarnsAboutRuleDiffAndPendingFiles(t *testing.T) {
	ctx := context.Background()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	svc := &collections.Service{Pool: pool, Env: collections.EnvProduction, Logger: slog.New(slog.NewTextHandler(&logs, nil))}

	create := migrate.NewFile(schema.CreateTableSQL("posts", schema.DefaultFields("base")), []migrate.MetaChange{{
		Collection: "posts", Op: migrate.OpCreate,
		After: &migrate.CollectionState{Name: "posts", Type: "base", Fields: schema.DefaultFields("base"), Rules: &schema.Rules{List: ptr("@public")}},
	}})
	m1 := migrate.Migration{Name: "0001_create_posts.sql", SQL: create.Render()}
	if _, err := migrate.Up(ctx, pool, []migrate.Migration{m1}); err != nil {
		t.Fatal(err)
	}
	m2 := migrate.Migration{Name: "0002_later.sql", SQL: "SELECT 1;"}

	// Bersih: tidak ada drift; m2 belum dijalankan.
	rep := svc.StartupCheck(ctx, []migrate.Migration{m1, m2}, collections.StartupOptions{WarnRuleDrift: true})
	if !rep.RuleDriftChecked || len(rep.RuleDrift) != 0 || len(rep.Pending) != 1 || rep.Pending[0] != "0002_later.sql" || len(rep.Warnings) != 1 {
		t.Fatalf("clean: %+v", rep)
	}

	// Rule diubah langsung di database (production) → peringatan drift, bukan error.
	if _, _, err := svc.UpdateRules(ctx, "posts", schema.Rules{List: ptr("@request.auth.id != \"\"")}, collections.Actor{Display: "ops"}, false); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	rep = svc.StartupCheck(ctx, []migrate.Migration{m1}, collections.StartupOptions{WarnRuleDrift: true})
	if len(rep.RuleDrift) != 1 || rep.RuleDrift[0].Op != "list" || rep.RuleDrift[0].ChangedBy != "ops" || len(rep.Pending) != 0 {
		t.Fatalf("drift: %+v", rep)
	}
	out := logs.String()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, "collection=posts") || !strings.Contains(out, "op=list") {
		t.Errorf("logs:\n%s", out)
	}

	// Setting dimatikan → drift tidak diperiksa.
	if rep := svc.StartupCheck(ctx, []migrate.Migration{m1}, collections.StartupOptions{}); rep.RuleDriftChecked || len(rep.RuleDrift) != 0 {
		t.Errorf("disabled: %+v", rep)
	}

	// File yang sudah dijalankan lalu diubah.
	edited := m1
	edited.SQL += "\n-- ubah"
	if rep := svc.StartupCheck(ctx, []migrate.Migration{edited}, collections.StartupOptions{}); len(rep.Drifted) != 1 {
		t.Errorf("drifted file: %+v", rep)
	}
}
