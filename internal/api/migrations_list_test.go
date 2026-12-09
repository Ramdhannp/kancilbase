package api_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/config"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
)

func TestListMigrationsStatuses(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	e.api.MigrationsDir = dir
	ctx := context.Background()
	write := func(name, sql string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(sql), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("0001_a.sql", "CREATE TABLE a1 (id int);")
	write("0002_b.sql", "CREATE TABLE b1 (id int);")
	write("0004_gone.sql", "CREATE TABLE d1 (id int);")
	migs, err := config.ReadMigrations(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.UpChecked(ctx, e.pool, migs, migrate.UpOptions{Via: migrate.ViaUI, Force: true}); err != nil {
		t.Fatal(err)
	}
	// 0002 berubah, 0003 baru, 0004 dihapus dari folder.
	write("0002_b.sql", "CREATE TABLE b1 (id int, x int);")
	write("0003_c.sql", "CREATE TABLE c1 (id int);")
	if err := os.Remove(filepath.Join(dir, "0004_gone.sql")); err != nil {
		t.Fatal(err)
	}

	code, body := e.do("GET", "/api/admin/migrations", nil)
	if code != 200 {
		t.Fatalf("list: %d %v", code, body)
	}
	items := body["items"].([]any)
	got := map[string]map[string]any{}
	var order []string
	for _, it := range items {
		m := it.(map[string]any)
		name := m["name"].(string)
		if strings.HasPrefix(name, "system/") || m["scope"] != "project" {
			t.Errorf("file sistem bocor ke daftar proyek: %v", m)
		}
		got[name] = m
		order = append(order, name)
	}
	want := map[string]string{"0001_a.sql": "applied", "0002_b.sql": "changed", "0003_c.sql": "pending", "0004_gone.sql": "missing"}
	if len(got) != len(want) {
		t.Fatalf("items: %v", order)
	}
	for name, status := range want {
		if got[name] == nil || got[name]["status"] != status {
			t.Errorf("%s: want %s, got %v", name, status, got[name])
		}
	}
	for i := 1; i < len(order); i++ {
		if order[i-1] >= order[i] {
			t.Errorf("tidak terurut: %v", order)
		}
	}
	a := got["0001_a.sql"]
	if a["appliedVia"] != "ui" || a["appliedAt"] == nil || a["recordedChecksum"] != a["currentChecksum"] || a["durationMs"] == nil {
		t.Errorf("applied: %v", a)
	}
	if b := got["0002_b.sql"]; b["recordedChecksum"] == b["currentChecksum"] {
		t.Errorf("changed harus punya dua checksum berbeda: %v", b)
	}
	if c := got["0003_c.sql"]; c["appliedAt"] != nil || c["recordedChecksum"] != nil {
		t.Errorf("pending belum tercatat: %v", c)
	}
	if g := got["0004_gone.sql"]; g["currentChecksum"] != nil || g["recordedChecksum"] == nil {
		t.Errorf("missing: %v", g)
	}
	counts := body["counts"].(map[string]any)
	if counts["applied"] != float64(1) || counts["pending"] != float64(1) || counts["changed"] != float64(1) || counts["missing"] != float64(1) {
		t.Errorf("counts: %v", counts)
	}

	// scope=system: ditandai terpisah, semua applied.
	code, body = e.do("GET", "/api/admin/migrations?scope=system", nil)
	sys := body["items"].([]any)
	if code != 200 || len(sys) != len(migrate.System()) {
		t.Fatalf("system: %d %d", code, len(sys))
	}
	for _, it := range sys {
		if m := it.(map[string]any); m["scope"] != "system" || m["status"] != "applied" || m["appliedVia"] != "system" {
			t.Errorf("system item: %v", m)
		}
	}
	if code, body := e.do("GET", "/api/admin/migrations?scope=all", nil); code != 200 || len(body["items"].([]any)) != len(sys)+4 {
		t.Errorf("all: %d", code)
	}
	if code, _ := e.do("GET", "/api/admin/migrations?scope=x", nil); code != 400 {
		t.Errorf("scope tidak valid: %d", code)
	}
	if code, _ := e.anon("GET", "/api/admin/migrations", nil); code != 401 {
		t.Errorf("anon: %d", code)
	}
}
