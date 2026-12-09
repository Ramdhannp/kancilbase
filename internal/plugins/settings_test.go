package plugins_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func specPlugin(name string, specs ...plugins.SettingSpec) fakePlugin {
	m := manifest(name, "1.0.0")
	m.Settings = specs
	return fakePlugin{m: m, reg: func(*plugins.Registry) error { return nil }}
}

func TestSettingSpecNormalize(t *testing.T) {
	str := plugins.SettingSpec{Key: "k", Label: "K", Type: plugins.TypeString}
	req := plugins.SettingSpec{Key: "k", Label: "K", Type: plugins.TypeString, Required: true}
	cases := []struct {
		name string
		spec plugins.SettingSpec
		in   any
		want any
		err  string
	}{
		{"string trim", str, "  halo ", "halo", ""},
		{"string kosong menghapus", str, "   ", nil, ""},
		{"null menghapus", req, nil, nil, ""},
		{"wajib tidak boleh kosong", req, "", nil, "wajib"},
		{"tipe salah", str, 5.0, nil, "teks"},
		{"kontrol", str, "a\x00b", nil, "kontrol"},
		{"terlalu panjang", str, strings.Repeat("x", plugins.MaxSettingLen+1), nil, "maksimal"},
		{"bool", plugins.SettingSpec{Key: "b", Label: "B", Type: plugins.TypeBool}, true, true, ""},
		{"bool salah", plugins.SettingSpec{Key: "b", Label: "B", Type: plugins.TypeBool}, "true", nil, "true atau false"},
		{"angka", plugins.SettingSpec{Key: "n", Label: "N", Type: plugins.TypeNumber}, 7.0, 7.0, ""},
		{"angka salah", plugins.SettingSpec{Key: "n", Label: "N", Type: plugins.TypeNumber}, "7", nil, "angka"},
		{"enum ok", plugins.SettingSpec{Key: "e", Label: "E", Type: plugins.TypeEnum, Options: []string{"a", "b"}}, "a", "a", ""},
		{"enum salah", plugins.SettingSpec{Key: "e", Label: "E", Type: plugins.TypeEnum, Options: []string{"a", "b"}}, "c", nil, "salah satu"},
		{"url ok", plugins.SettingSpec{Key: "u", Label: "U", Type: plugins.TypeURL}, "https://api.contoh.id/x", "https://api.contoh.id/x", ""},
		{"url kredensial", plugins.SettingSpec{Key: "u", Label: "U", Type: plugins.TypeURL}, "https://a:b@contoh.id", nil, "alamat http"},
		{"url skema", plugins.SettingSpec{Key: "u", Label: "U", Type: plugins.TypeURL}, "ftp://contoh.id", nil, "alamat http"},
		{"validate kustom", plugins.SettingSpec{Key: "v", Label: "V", Type: plugins.TypeString, Validate: func(s string) error {
			if s != "ok" {
				return context.Canceled
			}
			return nil
		}}, "no", nil, "canceled"},
	}
	for _, c := range cases {
		got, err := c.spec.Normalize(c.in)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: err = %v, want memuat %q", c.name, err, c.err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: got %v, %v want %v", c.name, got, err, c.want)
		}
	}
}

func TestLoadRejectsBadSettingSpecs(t *testing.T) {
	good := plugins.SettingSpec{Key: "ok", Label: "Ok", Type: plugins.TypeString}
	bad := map[string][]plugins.SettingSpec{
		"kunci":        {{Key: "Bad-Key", Label: "x", Type: plugins.TypeString}},
		"duplikat":     {good, good},
		"enum":         {{Key: "e", Label: "E", Type: plugins.TypeEnum}},
		"rahasia-tipe": {{Key: "s", Label: "S", Type: plugins.TypeBool, Secret: true}},
		"tanpa-label":  {{Key: "l", Type: plugins.TypeString}},
		"tipe":         {{Key: "t", Label: "T", Type: "aneh"}},
	}
	for name, specs := range bad {
		if err := plugins.NewRegistry().Load(specPlugin("uji", specs...)); err == nil {
			t.Errorf("%s: Load harus menolak skema", name)
		}
	}
	r := plugins.NewRegistry()
	if err := r.Load(specPlugin("uji", good, plugins.SettingSpec{Key: "rahasia", Label: "R", Type: plugins.TypeString, Secret: true})); err != nil {
		t.Fatal(err)
	}
	if len(r.Settings("uji")) != 2 {
		t.Fatalf("settings = %v", r.Settings("uji"))
	}
	if sp, ok := r.SettingSpec("uji", "rahasia"); !ok || !sp.Secret || sp.EnvName("uji") != plugins.EnvName("uji", "rahasia") {
		t.Fatalf("spec = %v %v", sp, ok)
	}
	if _, ok := r.SettingSpec("uji", "tidak-ada"); ok {
		t.Fatal("kunci tak dikenal")
	}
}

func TestSettingSecretNeverReadFromDatabase(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	r := plugins.NewRegistry()
	if err := r.Load(specPlugin("rahasiaku",
		plugins.SettingSpec{Key: "token", Label: "Token", Type: plugins.TypeString, Secret: true},
		plugins.SettingSpec{Key: "mode", Label: "Mode", Type: plugins.TypeString})); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO _plugins (name, version, config) VALUES ('rahasiaku','1.0.0',$1::jsonb)`, `{"token":"dari-db","mode":"live"}`); err != nil {
		t.Fatal(err)
	}
	t.Setenv(plugins.EnvName("rahasiaku", "token"), "")
	if v, ok, err := plugins.Setting(ctx, pool, "rahasiaku", "token"); err != nil || ok || v != "" {
		t.Fatalf("rahasia dibaca dari db: %q %v %v", v, ok, err)
	}
	if v, ok, _ := plugins.Setting(ctx, pool, "rahasiaku", "mode"); !ok || v != "live" {
		t.Fatalf("non-rahasia: %q %v", v, ok)
	}
	t.Setenv(plugins.EnvName("rahasiaku", "token"), "dari-env")
	if v, ok, _ := plugins.Setting(ctx, pool, "rahasiaku", "token"); !ok || v != "dari-env" {
		t.Fatalf("env: %q %v", v, ok)
	}

	// PurgeSecrets: hanya kunci rahasia yang hilang; non-rahasia dan plugin lain utuh; idempoten.
	if _, err := pool.Exec(ctx, `INSERT INTO _plugins (name, version, config) VALUES ('lain','1.0.0',$1::jsonb)`, `{"token":"punya-lain"}`); err != nil {
		t.Fatal(err)
	}
	purged, err := r.PurgeSecrets(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(purged) != 1 || purged[0].Plugin != "rahasiaku" || purged[0].Key != "token" || purged[0].EnvName != plugins.EnvName("rahasiaku", "token") {
		t.Fatalf("purged = %+v", purged)
	}
	cfg := func(name string) map[string]any {
		var raw []byte
		if err := pool.QueryRow(ctx, `SELECT config FROM _plugins WHERE name=$1`, name).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		m := map[string]any{}
		_ = json.Unmarshal(raw, &m)
		return m
	}
	if c := cfg("rahasiaku"); c["token"] != nil || c["mode"] != "live" {
		t.Fatalf("config = %v", c)
	}
	if c := cfg("lain"); c["token"] != "punya-lain" {
		t.Fatalf("plugin lain tersentuh: %v", c)
	}
	if again, err := r.PurgeSecrets(ctx, pool); err != nil || len(again) != 0 {
		t.Fatalf("idempoten: %v %v", again, err)
	}
}
