package collections_test

import (
	"bytes"
	"context"
	"log/slog"
	"regexp"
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

// Rule tulis yang terbuka untuk anonim dilaporkan saat startup (dan jadi peringatan di production);
// pendaftaran di collection auth tidak dianggap. Drift tetap menyebut pelaku walau collection
// di-rename setelah rule diubah.
func TestStartupCheckPublicWritesAndRenamedDrift(t *testing.T) {
	ctx := context.Background()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	svc := &collections.Service{Pool: pool, Env: collections.EnvProduction, Logger: slog.New(slog.NewTextHandler(&logs, nil))}
	dev := &collections.Service{Pool: pool, Env: collections.EnvDev, Logger: slog.New(slog.NewTextHandler(&logs, nil))}
	for _, name := range []string{"posts", "notes"} {
		if _, err := dev.Create(ctx, name, "base", false); err != nil {
			t.Fatal(err)
		}
	}
	open := func(name string, r schema.Rules) {
		t.Helper()
		if _, _, err := svc.UpdateRules(ctx, name, r, collections.Actor{Display: "ops"}, false); err != nil {
			t.Fatal(err)
		}
	}
	open("posts", schema.Rules{List: ptr("@public"), Create: ptr("@public"), Update: ptr("@public")})
	open("notes", schema.Rules{List: ptr("@public"), View: ptr("@public")})
	open("users", schema.Rules{Create: ptr("@public")})

	logs.Reset()
	rep := svc.StartupCheck(ctx, nil, collections.StartupOptions{})
	if len(rep.PublicWrites) != 1 || rep.PublicWrites[0].Collection != "posts" ||
		strings.Join(rep.PublicWrites[0].Ops, ",") != "create,update" {
		t.Fatalf("publicWrites: %+v", rep.PublicWrites)
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "collection=posts") || len(rep.Warnings) < 1 {
		t.Errorf("production harus memperingatkan:\n%s", logs.String())
	}
	open("users", schema.Rules{Update: ptr("@public")})
	if rep := svc.StartupCheck(ctx, nil, collections.StartupOptions{}); len(rep.PublicWrites) != 2 {
		t.Errorf("update users publik harus dilaporkan: %+v", rep.PublicWrites)
	}

	// Di dev dilaporkan tetapi tidak jadi peringatan log.
	logs.Reset()
	if rep := dev.StartupCheck(ctx, nil, collections.StartupOptions{}); len(rep.PublicWrites) != 2 || len(rep.Warnings) != 0 || strings.Contains(logs.String(), "terbuka untuk siapa pun") {
		t.Errorf("dev: %+v\n%s", rep, logs.String())
	}

	// Drift: pelaku dicari lewat id collection, jadi tetap ketemu setelah rename. Baseline cukup
	// dibaca dari file (tidak perlu dijalankan).
	if _, err := dev.Create(ctx, "items", "base", false); err != nil {
		t.Fatal(err)
	}
	open("items", schema.Rules{List: ptr("@public")})
	open("items", schema.Rules{List: nil})
	if _, err := dev.Rename(ctx, "items", "barang", false); err != nil {
		t.Fatal(err)
	}
	file := migrate.NewFile([]string{"SELECT 1;"}, []migrate.MetaChange{{
		Collection: "barang", Op: migrate.OpCreate,
		After: &migrate.CollectionState{Name: "barang", Type: "base", Fields: schema.DefaultFields("base"), Rules: &schema.Rules{List: ptr("@public")}},
	}})
	drift, err := svc.RuleDrift(ctx, []migrate.Migration{{Name: "0001_barang.sql", SQL: file.Render()}})
	if err != nil {
		t.Fatal(err)
	}
	var got *collections.RuleDriftItem
	for i := range drift {
		if drift[i].Collection == "barang" {
			got = &drift[i]
		}
	}
	if got == nil || got.Op != "list" || got.ChangedBy != "ops" || got.ChangedAt == nil {
		t.Fatalf("drift setelah rename: %+v", drift)
	}
}

// File yang tercatat di _migrations tetapi tidak ada di folder (folder tidak ikut ter-deploy)
// dilaporkan sebagai peringatan, tidak menghentikan startup, dan file system/ tidak dihitung.
func TestStartupCheckReportsMissingMigrationFiles(t *testing.T) {
	ctx := context.Background()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	svc := &collections.Service{Pool: pool, Env: collections.EnvProduction, Logger: slog.New(slog.NewTextHandler(&logs, nil))}
	m1 := migrate.Migration{Name: "0001_a.sql", SQL: "SELECT 1;"}
	if _, err := migrate.Up(ctx, pool, []migrate.Migration{m1}); err != nil {
		t.Fatal(err)
	}

	rep := svc.StartupCheck(ctx, []migrate.Migration{m1}, collections.StartupOptions{})
	if len(rep.Missing) != 0 || len(rep.Warnings) != 0 {
		t.Fatalf("folder lengkap: %+v", rep)
	}
	rep = svc.StartupCheck(ctx, nil, collections.StartupOptions{})
	if len(rep.Missing) != 1 || rep.Missing[0] != "0001_a.sql" || len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "migrations/") {
		t.Fatalf("folder kosong: %+v", rep)
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "0001_a.sql") {
		t.Errorf("logs:\n%s", logs.String())
	}
}

// Server production yang kunci skemanya sedang dibuka diingatkan di tiap startup; terkunci
// (default) dan dev tidak menghasilkan peringatan itu.
func TestStartupCheckWarnsWhenProductionSchemaUnlocked(t *testing.T) {
	ctx := context.Background()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	svc := &collections.Service{Pool: pool, Env: collections.EnvProduction, Logger: slog.New(slog.NewTextHandler(&logs, nil))}
	if rep := svc.StartupCheck(ctx, nil, collections.StartupOptions{}); rep.SchemaUnlocked || len(rep.Warnings) != 0 {
		t.Fatalf("locked by default: %+v", rep)
	}
	if _, err := svc.SetAllowInProduction(ctx, true, true, collections.Actor{Display: "ops"}); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	rep := svc.StartupCheck(ctx, nil, collections.StartupOptions{})
	if !rep.SchemaUnlocked || len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "ops") || !strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("unlocked: %+v\n%s", rep, logs.String())
	}
	dev := &collections.Service{Pool: pool, Env: collections.EnvDev, Logger: slog.New(slog.NewTextHandler(&logs, nil))}
	if rep := dev.StartupCheck(ctx, nil, collections.StartupOptions{}); rep.SchemaUnlocked || len(rep.Warnings) != 0 {
		t.Errorf("dev: %+v", rep)
	}
}

// Peringatan startup hanya boleh menyebut subperintah `kancil migrate` yang benar-benar ada di CLI
// (lihat switch di internal/cli/migrate.go: up, down, status, snapshot). Sebelumnya peringatan
// menyarankan `kancil migrate preview` yang tidak ada (#257).
func TestStartupPendingWarningOnlyMentionsExistingMigrateSubcommands(t *testing.T) {
	ctx := context.Background()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	svc := &collections.Service{Pool: pool, Env: collections.EnvProduction, Logger: slog.New(slog.NewTextHandler(&logs, nil))}

	rep := svc.StartupCheck(ctx, []migrate.Migration{{Name: "0001_later.sql", SQL: "SELECT 1;"}}, collections.StartupOptions{})
	if len(rep.Pending) != 1 || len(rep.Warnings) == 0 {
		t.Fatalf("harus ada peringatan file tertunda: %+v", rep)
	}

	// Subperintah `kancil migrate` yang dikenal CLI; perbarui bersama internal/cli/migrate.go.
	known := map[string]bool{"up": true, "down": true, "status": true, "snapshot": true}
	mention := regexp.MustCompile("`kancil\\s+migrate(?:\\s+([a-z][a-z-]*))?")

	mentioned := map[string]bool{}
	texts := append([]string{logs.String()}, rep.Warnings...)
	for _, text := range texts {
		for _, m := range mention.FindAllStringSubmatch(text, -1) {
			if m[1] == "" {
				t.Errorf("peringatan menyebut `kancil migrate` tanpa subperintah: %q", text)
				continue
			}
			mentioned[m[1]] = true
			if !known[m[1]] {
				t.Errorf("peringatan menyarankan `kancil migrate %s` yang tidak ada di CLI: %q", m[1], text)
			}
		}
	}
	if !mentioned["up"] || !mentioned["status"] {
		t.Errorf("peringatan harus menyebut `kancil migrate up` dan `kancil migrate status`, dapat %v", mentioned)
	}
}
