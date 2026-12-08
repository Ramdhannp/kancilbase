package cli

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

type stubPlugin struct {
	name string
	err  error
}

func (s stubPlugin) Manifest() plugins.Manifest {
	return plugins.Manifest{Name: s.name, Version: "1.0.0", Meta: plugins.Meta{Title: s.name}}
}
func (s stubPlugin) Register(*plugins.Registry) error { return s.err }

// Semua plugin bawaan harus bisa dimuat bersama (nama unik, manifest sah) dan mulai nonaktif.
func TestBuiltinPluginsLoadTogetherDisabled(t *testing.T) {
	reg := plugins.NewRegistry()
	list := builtinPlugins()
	if len(list) == 0 {
		t.Fatal("daftar plugin bawaan kosong")
	}
	for _, p := range list {
		if err := reg.Load(p); err != nil {
			t.Fatalf("%s: %v", p.Manifest().Name, err)
		}
	}
	for _, n := range reg.Names() {
		if reg.Enabled(n) {
			t.Fatalf("%s harus nonaktif", n)
		}
	}
	for _, n := range []string{"midtrans", "xendit", "otp-whatsapp"} {
		if _, ok := reg.Version(n); !ok {
			t.Fatalf("%s belum terdaftar", n)
		}
	}
}

// Plugin yang gagal dimuat dilewati tanpa menghentikan yang lain; yang berhasil dipasang di
// _plugins sebagai nonaktif.
func TestStartPluginsSkipsBrokenAndInstallsRest(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	reg := plugins.NewRegistry()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	startPlugins(ctx, reg, pool, []plugins.Plugin{stubPlugin{name: "rusak", err: errors.New("gagal")}, stubPlugin{name: "baik"}}, log)
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM _plugins WHERE name='baik' AND NOT enabled`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("baik: %d %v", n, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM _plugins WHERE name='rusak'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rusak: %d %v", n, err)
	}
	if got := reg.Names(); len(got) != 1 || got[0] != "baik" {
		t.Fatalf("registri: %v", got)
	}
}
