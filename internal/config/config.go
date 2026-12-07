// Package config membaca konfigurasi server: mode lingkungan dan folder migrasi.
//
// Urutan prioritas (yang pertama terisi menang):
//  1. flag baris perintah (--env, --migrations-dir)
//  2. variabel lingkungan (KANCIL_ENV, KANCIL_MIGRATIONS_DIR, KANCIL_WRITE_MIGRATIONS,
//     KANCIL_WARN_RULE_DRIFT)
//  3. file kancil.json di folder kerja (atau KANCIL_CONFIG)
//  4. bawaan: dev, ./migrations
//
// Path relatif di flag/env dihitung dari folder kerja; path relatif di kancil.json dihitung
// dari folder file itu, supaya proyek bisa dipindah tanpa mengubah konfigurasi.
package config

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
)

const (
	EnvDev        = "dev"
	EnvProduction = "production"

	DefaultMigrationsDir = "migrations"
	DefaultFile          = "kancil.json"
)

// Config adalah konfigurasi yang sudah di-resolve.
type Config struct {
	Env string `json:"env"`
	// MigrationsDir selalu absolut dan bersih.
	MigrationsDir string `json:"migrationsDir"`
	// MigrationsDirSource: asal nilai MigrationsDir (flag, env, file, default).
	MigrationsDirSource string `json:"migrationsDirSource"`
	// WriteMigrationFiles: mode dev menulis setiap perubahan skema sebagai file migrasi.
	WriteMigrationFiles bool `json:"writeMigrationFiles"`
	// WarnRuleDrift: saat startup, peringatkan rule di database yang berbeda dari file migrasi.
	WarnRuleDrift bool `json:"warnRuleDrift"`
	// ConfigFile: path kancil.json yang dibaca, bila ada.
	ConfigFile string `json:"configFile,omitempty"`
}

// Flags adalah nilai flag baris perintah; string kosong = tidak diisi.
type Flags struct {
	Env           string
	MigrationsDir string
	Config        string
}

// Register mendaftarkan flag standar ke fs.
func (f *Flags) Register(fs *flag.FlagSet) {
	fs.StringVar(&f.Env, "env", "", "mode lingkungan: dev atau production (bawaan: KANCIL_ENV, lalu dev)")
	fs.StringVar(&f.MigrationsDir, "migrations-dir", "", "folder file migrasi (bawaan: KANCIL_MIGRATIONS_DIR, kancil.json, lalu ./migrations)")
	fs.StringVar(&f.Config, "config", "", "path file konfigurasi (bawaan: KANCIL_CONFIG, lalu ./kancil.json)")
}

// fileConfig adalah isi kancil.json.
type fileConfig struct {
	Env                 string `json:"env"`
	MigrationsDir       string `json:"migrationsDir"`
	WriteMigrationFiles *bool  `json:"writeMigrationFiles"`
	WarnRuleDrift       *bool  `json:"warnRuleDrift"`
}

// Error menjelaskan konfigurasi yang tidak valid beserta asalnya.
type Error struct {
	Source string
	Msg    string
}

func (e *Error) Error() string { return "konfigurasi tidak valid (" + e.Source + "): " + e.Msg }

// Load membaca konfigurasi. getenv biasanya os.LookupEnv; workDir folder kerja proses.
func Load(f Flags, getenv func(string) (string, bool), workDir string) (Config, error) {
	if getenv == nil {
		getenv = func(string) (string, bool) { return "", false }
	}
	env := func(k string) string {
		v, _ := getenv(k)
		return strings.TrimSpace(v)
	}
	if !filepath.IsAbs(workDir) {
		abs, err := filepath.Abs(workDir)
		if err != nil {
			return Config{}, err
		}
		workDir = abs
	}

	cfg := Config{Env: EnvDev, WriteMigrationFiles: true, WarnRuleDrift: true}

	// 3. File konfigurasi.
	var fc fileConfig
	path, explicit := f.Config, f.Config != ""
	if path == "" {
		if path = env("KANCIL_CONFIG"); path != "" {
			explicit = true
		} else {
			path = DefaultFile
		}
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(workDir, path)
	}
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		dec := json.NewDecoder(strings.NewReader(string(b)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&fc); err != nil {
			return Config{}, &Error{Source: path, Msg: err.Error()}
		}
		cfg.ConfigFile = path
	case errors.Is(err, fs.ErrNotExist) && !explicit:
		// kancil.json opsional.
	default:
		return Config{}, &Error{Source: path, Msg: err.Error()}
	}

	// Env (mode lingkungan).
	for _, c := range []struct{ v, src string }{{f.Env, "--env"}, {env("KANCIL_ENV"), "KANCIL_ENV"}, {fc.Env, cfg.ConfigFile}} {
		if c.v == "" {
			continue
		}
		v := strings.ToLower(c.v)
		if v == "prod" {
			v = EnvProduction
		}
		if v != EnvDev && v != EnvProduction {
			return Config{}, &Error{Source: c.src, Msg: fmt.Sprintf("env %q harus dev atau production", c.v)}
		}
		cfg.Env = v
		break
	}

	// Folder migrasi.
	dir, base, src := DefaultMigrationsDir, workDir, "default"
	switch {
	case f.MigrationsDir != "":
		dir, src = f.MigrationsDir, "flag"
	case env("KANCIL_MIGRATIONS_DIR") != "":
		dir, src = env("KANCIL_MIGRATIONS_DIR"), "env"
	case fc.MigrationsDir != "":
		dir, base, src = fc.MigrationsDir, filepath.Dir(cfg.ConfigFile), "file"
	}
	if cfg.MigrationsDir, err = resolveDir(dir, base); err != nil {
		return Config{}, &Error{Source: src, Msg: err.Error()}
	}
	cfg.MigrationsDirSource = src

	// Penulisan file migrasi otomatis hanya berlaku di dev.
	if fc.WriteMigrationFiles != nil {
		cfg.WriteMigrationFiles = *fc.WriteMigrationFiles
	}
	if v := env("KANCIL_WRITE_MIGRATIONS"); v != "" {
		on, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, &Error{Source: "KANCIL_WRITE_MIGRATIONS", Msg: "harus true atau false"}
		}
		cfg.WriteMigrationFiles = on
	}
	if fc.WarnRuleDrift != nil {
		cfg.WarnRuleDrift = *fc.WarnRuleDrift
	}
	if v := env("KANCIL_WARN_RULE_DRIFT"); v != "" {
		on, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, &Error{Source: "KANCIL_WARN_RULE_DRIFT", Msg: "harus true atau false"}
		}
		cfg.WarnRuleDrift = on
	}
	if cfg.Env != EnvDev {
		cfg.WriteMigrationFiles = false
	}
	return cfg, nil
}

// resolveDir membuat path absolut dan memastikan path itu (bila sudah ada) adalah folder.
func resolveDir(dir, base string) (string, error) {
	dir = strings.TrimSpace(dir)
	if strings.HasPrefix(dir, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, dir[2:])
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(base, dir)
	}
	dir = filepath.Clean(dir)
	st, err := os.Stat(dir)
	switch {
	case err == nil && !st.IsDir():
		return "", fmt.Errorf("folder migrasi %s adalah file, bukan folder", dir)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return "", err
	}
	return dir, nil
}

// AllowSchemaChanges: perubahan skema dari admin UI selalu boleh di dev; di production
// hanya bila diizinkan eksplisit (setting allowSchemaChangesInProduction).
func (c Config) AllowSchemaChanges(allowInProduction bool) bool {
	return c.Env == EnvDev || allowInProduction
}

// Generator mengembalikan penulis file migrasi untuk mode dev, atau nil bila penulisan
// file dimatikan (production, atau writeMigrationFiles=false).
func (c Config) Generator() *migrate.Generator {
	if !c.WriteMigrationFiles {
		return nil
	}
	return &migrate.Generator{Dir: c.MigrationsDir}
}

// Migrations membaca file migrasi pengguna dari MigrationsDir (kosong bila folder belum ada).
func (c Config) Migrations() ([]migrate.Migration, error) {
	return ReadMigrations(c.MigrationsDir)
}

// ReadMigrations membaca file .sql di dir; folder yang belum ada berarti belum ada migrasi.
func ReadMigrations(dir string) ([]migrate.Migration, error) {
	migs, err := migrate.FromFS(os.DirFS(dir), ".", "")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return migs, err
}

// FileContent menghasilkan isi kancil.json untuk konfigurasi ini, supaya pengaturan yang
// sekarang berlaku (mis. dari flag atau env) bisa disimpan ke repositori. migrationsDir
// ditulis relatif terhadap baseDir (folder tempat kancil.json akan disimpan) bila berada di
// dalamnya. Mode lingkungan sengaja tidak ditulis: production diatur per server lewat
// KANCIL_ENV, bukan lewat file yang di-commit.
func (c Config) FileContent(baseDir string) []byte {
	dir := c.MigrationsDir
	if baseDir != "" {
		if rel, err := filepath.Rel(baseDir, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			dir = "./" + filepath.ToSlash(rel)
		}
	}
	b, _ := json.MarshalIndent(map[string]any{
		"migrationsDir":       dir,
		"writeMigrationFiles": c.WriteMigrationFiles || c.Env == EnvProduction,
		"warnRuleDrift":       c.WarnRuleDrift,
	}, "", "  ")
	return append(b, '\n')
}
