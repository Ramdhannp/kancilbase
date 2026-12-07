package config_test

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/config"
)

func envMap(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestLoadDefaults(t *testing.T) {
	wd := t.TempDir()
	cfg, err := config.Load(config.Flags{}, nil, wd)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.WarnRuleDrift {
		t.Error("warnRuleDrift defaults to true")
	}
	if cfg.Env != "dev" || cfg.MigrationsDir != filepath.Join(wd, "migrations") || cfg.MigrationsDirSource != "default" || !cfg.WriteMigrationFiles || cfg.ConfigFile != "" {
		t.Errorf("defaults: %+v", cfg)
	}
	if g := cfg.Generator(); g == nil || g.Dir != cfg.MigrationsDir {
		t.Errorf("generator: %+v", g)
	}
}

func TestLoadPrecedence(t *testing.T) {
	wd := t.TempDir()
	sub := filepath.Join(wd, "conf")
	_ = os.MkdirAll(sub, 0o755)
	cfgFile := filepath.Join(sub, "kancil.json")
	if err := os.WriteFile(cfgFile, []byte(`{"migrationsDir": "db/migrations", "env": "dev", "writeMigrationFiles": false}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// File: path relatif dihitung dari folder file konfigurasi.
	cfg, err := config.Load(config.Flags{}, envMap(map[string]string{"KANCIL_CONFIG": cfgFile}), wd)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MigrationsDir != filepath.Join(sub, "db", "migrations") || cfg.MigrationsDirSource != "file" || cfg.WriteMigrationFiles || cfg.Generator() != nil {
		t.Errorf("file: %+v", cfg)
	}

	// Env mengalahkan file; relatif terhadap folder kerja.
	env := map[string]string{"KANCIL_CONFIG": cfgFile, "KANCIL_MIGRATIONS_DIR": "schema", "KANCIL_WRITE_MIGRATIONS": "true"}
	cfg, err = config.Load(config.Flags{}, envMap(env), wd)
	if err != nil || cfg.MigrationsDir != filepath.Join(wd, "schema") || cfg.MigrationsDirSource != "env" || !cfg.WriteMigrationFiles {
		t.Errorf("env: %+v %v", cfg, err)
	}

	// Flag mengalahkan env; path absolut dipakai apa adanya.
	abs := filepath.Join(t.TempDir(), "m")
	fs := flag.NewFlagSet("kancil", flag.ContinueOnError)
	var f config.Flags
	f.Register(fs)
	if err := fs.Parse([]string{"--migrations-dir", abs + "/./", "--env", "production"}); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load(f, envMap(env), wd)
	if err != nil || cfg.MigrationsDir != abs || cfg.MigrationsDirSource != "flag" || cfg.Env != "production" {
		t.Errorf("flag: %+v %v", cfg, err)
	}
	// Production tidak pernah menulis file migrasi otomatis.
	if cfg.WriteMigrationFiles || cfg.Generator() != nil {
		t.Error("production must not write migration files")
	}
}

func TestLoadInvalid(t *testing.T) {
	wd := t.TempDir()
	file := filepath.Join(wd, "not-a-dir")
	_ = os.WriteFile(file, []byte("x"), 0o644)
	var cerr *config.Error

	cases := map[string]struct {
		f   config.Flags
		env map[string]string
	}{
		"dir is file":      {f: config.Flags{MigrationsDir: file}},
		"bad env":          {env: map[string]string{"KANCIL_ENV": "staging"}},
		"bad bool":         {env: map[string]string{"KANCIL_WRITE_MIGRATIONS": "kadang"}},
		"missing explicit": {f: config.Flags{Config: "nope.json"}},
	}
	for name, c := range cases {
		if _, err := config.Load(c.f, envMap(c.env), wd); !errors.As(err, &cerr) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_ = os.WriteFile(filepath.Join(wd, "kancil.json"), []byte(`{"migrationDir": "typo"}`), 0o644)
	if _, err := config.Load(config.Flags{}, nil, wd); !errors.As(err, &cerr) {
		t.Errorf("unknown key must be rejected: %v", err)
	}
}

func TestReadMigrationsFromCustomDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db", "migrations")
	if migs, err := config.ReadMigrations(dir); err != nil || len(migs) != 0 {
		t.Fatalf("missing dir: %v %v", migs, err)
	}
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "0002_b.sql"), []byte("SELECT 2;"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "0001_a.sql"), []byte("SELECT 1;"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("x"), 0o644)
	cfg := config.Config{MigrationsDir: dir}
	migs, err := cfg.Migrations()
	if err != nil || len(migs) != 2 || migs[0].Name != "0001_a.sql" {
		t.Fatalf("read: %+v %v", migs, err)
	}
}

func TestLoadWarnRuleDrift(t *testing.T) {
	wd := t.TempDir()
	_ = os.WriteFile(filepath.Join(wd, "kancil.json"), []byte(`{"warnRuleDrift": false}`), 0o644)
	cfg, err := config.Load(config.Flags{}, nil, wd)
	if err != nil || cfg.WarnRuleDrift {
		t.Fatalf("file: %+v %v", cfg, err)
	}
	cfg, err = config.Load(config.Flags{}, envMap(map[string]string{"KANCIL_WARN_RULE_DRIFT": "true"}), wd)
	if err != nil || !cfg.WarnRuleDrift {
		t.Fatalf("env: %+v %v", cfg, err)
	}
}

func TestFileContentRelativeDir(t *testing.T) {
	base := t.TempDir()
	cfg := config.Config{MigrationsDir: filepath.Join(base, "db", "migrations"), WriteMigrationFiles: true, WarnRuleDrift: false}
	got := string(cfg.FileContent(base))
	if !strings.Contains(got, `"migrationsDir": "./db/migrations"`) || !strings.Contains(got, `"warnRuleDrift": false`) || strings.Contains(got, "env") {
		t.Errorf("content:\n%s", got)
	}
	// Folder di luar base ditulis absolut, dan hasilnya bisa dibaca ulang oleh Load.
	other := filepath.Join(t.TempDir(), "m")
	cfg.MigrationsDir = other
	_ = os.WriteFile(filepath.Join(base, "kancil.json"), cfg.FileContent(base), 0o644)
	back, err := config.Load(config.Flags{}, nil, base)
	if err != nil || back.MigrationsDir != other || back.WarnRuleDrift {
		t.Errorf("round trip: %+v %v", back, err)
	}
}
