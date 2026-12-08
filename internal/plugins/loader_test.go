package plugins_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/records"
)

type fakePlugin struct {
	m   plugins.Manifest
	reg func(r *plugins.Registry) error
}

func (f fakePlugin) Manifest() plugins.Manifest         { return f.m }
func (f fakePlugin) Register(r *plugins.Registry) error { return f.reg(r) }

func manifest(name, version string) plugins.Manifest {
	return plugins.Manifest{Name: name, Version: version, Meta: plugins.Meta{Title: strings.ToUpper(name), Author: "Kancil", Official: true}}
}

func fullPlugin(name, version string) fakePlugin {
	return fakePlugin{m: manifest(name, version), reg: func(r *plugins.Registry) error {
		if err := r.Register(name, plugins.Hook{Event: "onRecordAfterCreate", Collection: "*", Run: func(context.Context, *records.HookEvent) error { return nil }}); err != nil {
			return err
		}
		return r.RegisterJobs(name, plugins.Job{Name: "tugas", Schedule: "* * * * *", Run: noop})
	}}
}

func TestLoadRegistersAndDescribes(t *testing.T) {
	r := plugins.NewRegistry()
	if err := r.Load(fullPlugin("midtrans", "1.2.0")); err != nil {
		t.Fatal(err)
	}
	if v, ok := r.Version("midtrans"); !ok || v != "1.2.0" {
		t.Fatalf("version %q %v", v, ok)
	}
	if m, _ := r.Meta("midtrans"); m.Title != "MIDTRANS" || !m.Official {
		t.Fatalf("meta %v", m)
	}
	if len(r.List()) != 1 || len(r.Jobs()) != 1 || r.Enabled("midtrans") {
		t.Fatal("kontribusi harus terdaftar dan plugin nonaktif")
	}
	// Plugin tanpa kontribusi tetap tercatat.
	if err := r.Load(fakePlugin{m: manifest("kosong", "0.1.0"), reg: func(*plugins.Registry) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Meta("kosong"); !ok {
		t.Fatal("plugin kosong harus tercatat")
	}
	// Didaftarkan langsung = tanpa versi.
	_ = r.Register("langsung")
	if _, ok := r.Version("langsung"); ok {
		t.Fatal("Register langsung tidak punya versi")
	}
}

func TestLoadIsAllOrNothing(t *testing.T) {
	r := plugins.NewRegistry()
	boom := errors.New("meledak")
	cases := map[string]fakePlugin{
		"nama":  {m: manifest("Bukan Nama", "1.0.0"), reg: func(*plugins.Registry) error { return nil }},
		"versi": {m: manifest("a", "1.0"), reg: func(*plugins.Registry) error { return nil }},
		"judul": {m: plugins.Manifest{Name: "a", Version: "1.0.0"}, reg: func(*plugins.Registry) error { return nil }},
		"error": {m: manifest("a", "1.0.0"), reg: func(r *plugins.Registry) error {
			_ = r.RegisterJobs("a", plugins.Job{Name: "j", Schedule: "* * * * *", Run: noop})
			return boom
		}},
		"hook salah": {m: manifest("a", "1.0.0"), reg: func(r *plugins.Registry) error { return r.Register("a", plugins.Hook{Event: "x"}) }},
		"panic":      {m: manifest("a", "1.0.0"), reg: func(r *plugins.Registry) error { _ = r.Register("a"); panic("kaboom") }},
	}
	for name, p := range cases {
		if err := r.Load(p); err == nil {
			t.Fatalf("%s: harus gagal", name)
		}
		if len(r.Names()) != 0 || len(r.Jobs()) != 0 || len(r.List()) != 0 {
			t.Fatalf("%s: sisa kontribusi: %v", name, r.Names())
		}
	}
	// Setelah gagal, nama bisa dipakai lagi.
	if err := r.Load(fullPlugin("a", "1.0.0")); err != nil {
		t.Fatal(err)
	}
}

func TestLoadDuplicateKeepsExistingPlugin(t *testing.T) {
	r := plugins.NewRegistry()
	if err := r.Load(fullPlugin("midtrans", "1.0.0")); err != nil {
		t.Fatal(err)
	}
	r.SetEnabled("midtrans", true)
	if err := r.Load(fullPlugin("midtrans", "2.0.0")); err == nil || !strings.Contains(err.Error(), "sudah dimuat") {
		t.Fatalf("duplikat: %v", err)
	}
	if v, _ := r.Version("midtrans"); v != "1.0.0" || !r.Enabled("midtrans") || len(r.List()) != 1 || len(r.Jobs()) != 1 {
		t.Fatal("plugin yang ada tidak boleh tersentuh oleh Load duplikat yang gagal")
	}
	// Load bersamaan untuk nama sama: tepat satu yang menang.
	r2 := plugins.NewRegistry()
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r2.Load(fullPlugin("x", "1.0.0")) == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 1 || len(r2.List()) != 1 {
		t.Fatalf("pemenang=%d hooks=%d", ok, len(r2.List()))
	}
}

func loaderEnv(t *testing.T) (*plugins.Loader, *plugins.Registry, func(string, ...any) int) {
	pool := jobsEnv(t)
	reg := plugins.NewRegistry()
	l := &plugins.Loader{Registry: reg, Pool: pool}
	return l, reg, func(sql string, a ...any) int { return count(t, pool, sql, a...) }
}

func TestLoaderInstallsNewPluginsDisabled(t *testing.T) {
	l, reg, n := loaderEnv(t)
	_ = reg.Load(fullPlugin("midtrans", "1.2.0"))
	_ = reg.Load(fullPlugin("otp-whatsapp", "0.3.0"))
	_ = reg.Register("langsung") // tidak dikelola

	rep, err := l.Sync(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(rep.Installed, ",") != "midtrans,otp-whatsapp" || rep.Changed() == false {
		t.Fatalf("report %+v", rep)
	}
	if n(`SELECT count(*) FROM _plugins`) != 2 || n(`SELECT count(*) FROM _plugins WHERE enabled`) != 0 {
		t.Fatal("baris baru harus nonaktif; plugin tanpa versi tidak dipasang")
	}
	if n(`SELECT count(*) FROM _plugins WHERE name='midtrans' AND version='1.2.0'`) != 1 {
		t.Fatal("versi tercatat")
	}
	// Putaran kedua: tidak ada yang berubah.
	rep, err = l.Sync(context.Background())
	if err != nil || rep.Changed() {
		t.Fatalf("idempotent: %+v %v", rep, err)
	}
}

func TestLoaderAppliesDatabaseStateIncludingOtherInstances(t *testing.T) {
	l, reg, n := loaderEnv(t)
	ctx := context.Background()
	_ = reg.Load(fullPlugin("midtrans", "1.0.0"))
	_, _ = l.Sync(ctx)
	if reg.Enabled("midtrans") {
		t.Fatal("awal nonaktif")
	}
	// Instance lain mengaktifkan.
	if _, err := l.Pool.Exec(ctx, `UPDATE _plugins SET enabled = true WHERE name='midtrans'`); err != nil {
		t.Fatal(err)
	}
	rep, err := l.Sync(ctx)
	if err != nil || strings.Join(rep.Enabled, ",") != "midtrans" || !reg.Enabled("midtrans") {
		t.Fatalf("aktif: %+v %v", rep, err)
	}
	// Dan menonaktifkan lagi.
	_, _ = l.Pool.Exec(ctx, `UPDATE _plugins SET enabled = false WHERE name='midtrans'`)
	rep, _ = l.Sync(ctx)
	if strings.Join(rep.Disabled, ",") != "midtrans" || reg.Enabled("midtrans") {
		t.Fatalf("nonaktif: %+v", rep)
	}
	// Restart: instance baru membaca status tersimpan.
	_, _ = l.Pool.Exec(ctx, `UPDATE _plugins SET enabled = true WHERE name='midtrans'`)
	reg2 := plugins.NewRegistry()
	_ = reg2.Load(fullPlugin("midtrans", "1.0.0"))
	if _, err := (&plugins.Loader{Registry: reg2, Pool: l.Pool}).Sync(ctx); err != nil || !reg2.Enabled("midtrans") {
		t.Fatalf("restart: %v", err)
	}
	if n(`SELECT count(*) FROM _plugins`) != 1 {
		t.Fatal("tidak boleh menggandakan baris")
	}
}

func TestLoaderVersionOnlyMovesForwardAndKeepsConfig(t *testing.T) {
	l, reg, n := loaderEnv(t)
	ctx := context.Background()
	_ = reg.Load(fullPlugin("midtrans", "1.0.0"))
	_, _ = l.Sync(ctx)
	_, _ = l.Pool.Exec(ctx, `UPDATE _plugins SET config='{"merchant":"M1"}', enabled=true WHERE name='midtrans'`)

	// Binary lebih baru.
	reg2 := plugins.NewRegistry()
	_ = reg2.Load(fullPlugin("midtrans", "1.1.0"))
	rep, err := (&plugins.Loader{Registry: reg2, Pool: l.Pool}).Sync(ctx)
	if err != nil || strings.Join(rep.Upgraded, ",") != "midtrans" {
		t.Fatalf("upgrade: %+v %v", rep, err)
	}
	if n(`SELECT count(*) FROM _plugins WHERE version='1.1.0' AND enabled AND config->>'merchant'='M1'`) != 1 {
		t.Fatal("versi naik, status dan config utuh")
	}
	// Instance lama (rolling deploy) tidak menurunkan versi.
	rep, _ = l.Sync(ctx)
	if len(rep.Upgraded) != 0 || n(`SELECT count(*) FROM _plugins WHERE version='1.1.0'`) != 1 {
		t.Fatalf("tidak boleh turun: %+v", rep)
	}
}

func TestLoaderLeavesOrphansAlone(t *testing.T) {
	l, reg, n := loaderEnv(t)
	ctx := context.Background()
	_ = reg.Load(fullPlugin("midtrans", "1.0.0"))
	_, _ = l.Pool.Exec(ctx, `INSERT INTO _plugins (name, version, config, enabled) VALUES ('lama','0.1.0','{"k":"v"}',true)`)
	rep, err := l.Sync(ctx)
	if err != nil || strings.Join(rep.Orphans, ",") != "lama" {
		t.Fatalf("%+v %v", rep, err)
	}
	if n(`SELECT count(*) FROM _plugins WHERE name='lama' AND enabled AND version='0.1.0' AND config->>'k'='v'`) != 1 {
		t.Fatal("baris yatim tidak boleh diubah")
	}
	if reg.Enabled("lama") {
		t.Fatal("registri tidak boleh mengenal plugin yatim")
	}
}

func TestLoaderStartLogsOrphansAndFailureKeepsPluginsDisabled(t *testing.T) {
	l, reg, _ := loaderEnv(t)
	var buf bytes.Buffer
	l.Logger = slog.New(slog.NewTextHandler(&buf, nil))
	ctx := context.Background()
	_ = reg.Load(fullPlugin("midtrans", "1.0.0"))
	_, _ = l.Pool.Exec(ctx, `INSERT INTO _plugins (name, version, enabled) VALUES ('lama','0.1.0',true)`)
	if _, err := l.Start(ctx); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "tanpa kode") || !strings.Contains(out, "lama") || !strings.Contains(out, "dipasang") {
		t.Fatalf("log: %s", out)
	}
	// Database gagal: kesalahan dikembalikan dan status memori tidak berubah.
	l.Pool.Close()
	reg.SetEnabled("midtrans", true)
	if _, err := l.Sync(ctx); err == nil {
		t.Fatal("harus gagal")
	}
	if !reg.Enabled("midtrans") {
		t.Fatal("status memori tidak boleh berubah saat database gagal")
	}
}

func TestLoaderRunPicksUpChangesAndStops(t *testing.T) {
	l, reg, _ := loaderEnv(t)
	l.Interval = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	_ = reg.Load(fullPlugin("midtrans", "1.0.0"))
	if _, err := l.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { l.Run(ctx); close(done) }()
	_, _ = l.Pool.Exec(context.Background(), `UPDATE _plugins SET enabled = true WHERE name='midtrans'`)
	deadline := time.Now().Add(3 * time.Second)
	for !reg.Enabled("midtrans") {
		if time.Now().After(deadline) {
			t.Fatal("Run tidak menerapkan perubahan database")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run tidak berhenti")
	}
}

// Sync yang bersamaan dengan perubahan status tidak boleh menyisakan registri berbeda dari database.
func TestLoaderSyncRacingWithToggles(t *testing.T) {
	l, reg, _ := loaderEnv(t)
	ctx := context.Background()
	_ = reg.Load(fullPlugin("midtrans", "1.0.0"))
	if _, err := l.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(2)
		go func(on bool) {
			defer wg.Done()
			tx, err := l.Pool.Begin(ctx)
			if err != nil {
				t.Error(err)
				return
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, `SELECT 1 FROM _plugins WHERE name='midtrans' FOR UPDATE`); err != nil {
				t.Error(err)
				return
			}
			_, _ = tx.Exec(ctx, `UPDATE _plugins SET enabled=$1 WHERE name='midtrans'`, on)
			reg.SetEnabled("midtrans", on)
			_ = tx.Commit(ctx)
		}(i%2 == 0)
		go func() {
			defer wg.Done()
			if _, err := l.Sync(ctx); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if _, err := l.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	var db bool
	_ = l.Pool.QueryRow(ctx, `SELECT enabled FROM _plugins WHERE name='midtrans'`).Scan(&db)
	if db != reg.Enabled("midtrans") {
		t.Fatalf("db=%v registri=%v", db, reg.Enabled("midtrans"))
	}
}

// Sync menunggu perubahan status yang sedang berjalan (baris terkunci) dan membaca hasil akhirnya,
// bukan nilai lama.
func TestLoaderSyncWaitsForRowLock(t *testing.T) {
	l, reg, _ := loaderEnv(t)
	ctx := context.Background()
	_ = reg.Load(fullPlugin("midtrans", "1.0.0"))
	if _, err := l.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	tx, err := l.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE _plugins SET enabled = true WHERE name='midtrans'`); err != nil {
		t.Fatal(err)
	}
	done := make(chan SyncResult, 1)
	go func() {
		rep, err := l.Sync(ctx)
		done <- SyncResult{rep, err}
	}()
	select {
	case <-done:
		t.Fatal("Sync tidak boleh selesai selagi baris dikunci")
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err != nil || !reg.Enabled("midtrans") {
			t.Fatalf("setelah commit: %v enabled=%v", r.err, reg.Enabled("midtrans"))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Sync tidak lanjut setelah kunci lepas")
	}
}

type SyncResult struct {
	rep plugins.SyncReport
	err error
}
