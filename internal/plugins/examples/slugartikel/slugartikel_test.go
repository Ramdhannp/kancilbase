package slugartikel_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/plugins/examples/slugartikel"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func setup(t *testing.T, o slugartikel.Options) (*pgxpool.Pool, *plugins.Registry) {
	t.Helper()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(context.Background(), pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	reg := plugins.NewRegistry()
	if err := reg.Load(slugartikel.New(o)); err != nil {
		t.Fatal(err)
	}
	return pool, reg
}

func event(pool *pgxpool.Pool, action records.HookAction, collection string, rec map[string]any) *records.HookEvent {
	return &records.HookEvent{Collection: &schema.Collection{Name: collection}, Action: action, Record: rec, DB: pool}
}

func status(err error) int {
	var he *records.HookError
	if errors.As(err, &he) {
		return he.Status
	}
	return 0
}

func TestSlugify(t *testing.T) {
	for in, want := range map[string]string{
		"Belajar Go Itu Asyik":     "belajar-go-itu-asyik",
		"  --Halo,   Dunia!!  ":    "halo-dunia",
		"Kopi & Teh 2026":          "kopi-teh-2026",
		"???":                      "",
		"UPPER_case-mix":           "upper-case-mix",
		"Rp 1.500.000 untuk apa?":  "rp-1-500-000-untuk-apa",
		"Ünïcode jadi pemisah":     "n-code-jadi-pemisah",
		"satu dua tiga empat lima": "satu-dua-tiga",
	} {
		max := 60
		if want == "satu-dua-tiga" {
			max = 14 // "satu-dua-tiga-" dipotong, "-" di ujung dibuang
		}
		if got := slugartikel.Slugify(in, max); got != want {
			t.Errorf("Slugify(%q, %d) = %q, harus %q", in, max, got, want)
		}
	}
	if got := slugartikel.Slugify("abcde fghij", 6); got != "abcde" {
		t.Errorf("pemotongan di batas pemisah = %q", got)
	}
	if got := slugartikel.Slugify("abcdefg", 6); got != "abcdef" {
		t.Errorf("panjang tepat satu di atas batas = %q", got)
	}
	if got := slugartikel.Slugify("abcdef", 6); got != "abcdef" {
		t.Errorf("panjang tepat di batas = %q", got)
	}
}

func TestManifestIsValidAndStartsDisabled(t *testing.T) {
	_, reg := setup(t, slugartikel.Options{})
	if reg.Enabled(slugartikel.Name) {
		t.Fatal("plugin baru harus nonaktif")
	}
	if v, _ := reg.Version(slugartikel.Name); v != slugartikel.Version {
		t.Fatalf("versi = %q", v)
	}
	if rs := reg.Routes(); len(rs) != 1 || rs[0].Path != "/api/plugins/slug-artikel/preview" || rs[0].Auth != plugins.AuthPublic {
		t.Fatalf("route: %+v", rs)
	}
	if len(reg.Routes()) != 1 || len(reg.Jobs()) != 1 || len(reg.List()) != 2 {
		t.Fatalf("kontribusi: %d route, %d job, %d hook", len(reg.Routes()), len(reg.Jobs()), len(reg.List()))
	}
}

func TestHooksFillAndCheckSlug(t *testing.T) {
	pool, reg := setup(t, slugartikel.Options{})
	ctx := context.Background()
	reg.SetEnabled(slugartikel.Name, true)

	// create tanpa slug: diisi dari judul.
	ev := event(pool, records.HookCreate, "artikel", map[string]any{"judul": "Belajar Go Itu Asyik"})
	if err := reg.RunBefore(ctx, ev); err != nil || ev.Record["slug"] != "belajar-go-itu-asyik" {
		t.Fatalf("%v %v", err, ev.Record)
	}
	// create dengan slug sendiri: dibiarkan; slug tidak sah: ditolak 422 dengan field.
	ev = event(pool, records.HookCreate, "artikel", map[string]any{"judul": "x", "slug": "pilihan-saya"})
	if err := reg.RunBefore(ctx, ev); err != nil || ev.Record["slug"] != "pilihan-saya" {
		t.Fatalf("%v %v", err, ev.Record)
	}
	for name, rec := range map[string]map[string]any{
		"tanpa judul":      {},
		"judul kosong":     {"judul": "   "},
		"judul simbol":     {"judul": "???"},
		"slug berspasi":    {"judul": "x", "slug": "tidak sah"},
		"slug kapital":     {"judul": "x", "slug": "Besar"},
		"slug kepanjangan": {"judul": "x", "slug": strings.Repeat("a", 61)},
	} {
		err := reg.RunBefore(ctx, event(pool, records.HookCreate, "artikel", rec))
		var he *records.HookError
		if !errors.As(err, &he) || he.Status != 422 || he.Data["field"] == nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// judul kosong dan judul simbol ditolak dengan pesan yang berbeda dan jelas.
	for rec, want := range map[string]string{"": "wajib diisi", "???": "huruf atau angka"} {
		err := reg.RunBefore(ctx, event(pool, records.HookCreate, "artikel", map[string]any{"judul": rec}))
		var he *records.HookError
		if !errors.As(err, &he) || !strings.Contains(he.Message, want) {
			t.Errorf("judul %q: %v", rec, err)
		}
	}
	// update: slug tidak dibuat ulang; slug yang dikirim diperiksa.
	ev = event(pool, records.HookUpdate, "artikel", map[string]any{"judul": "Judul Baru"})
	if err := reg.RunBefore(ctx, ev); err != nil || ev.Record["slug"] != nil {
		t.Fatalf("update tidak boleh mengisi slug: %v %v", err, ev.Record)
	}
	if status(reg.RunBefore(ctx, event(pool, records.HookUpdate, "artikel", map[string]any{"slug": "Salah Format"}))) != 422 {
		t.Fatal("slug salah saat update harus ditolak")
	}
	// collection lain tidak disentuh.
	ev = event(pool, records.HookCreate, "komentar", map[string]any{"judul": "Halo"})
	if err := reg.RunBefore(ctx, ev); err != nil || ev.Record["slug"] != nil {
		t.Fatalf("collection lain: %v %v", err, ev.Record)
	}
}

func TestDisabledPluginDoesNothing(t *testing.T) {
	pool, reg := setup(t, slugartikel.Options{})
	ev := event(pool, records.HookCreate, "artikel", map[string]any{})
	if err := reg.RunBefore(context.Background(), ev); err != nil || ev.Record["slug"] != nil {
		t.Fatalf("nonaktif: %v %v", err, ev.Record)
	}
	if _, _, found, _, _ := reg.Match("GET", slugartikel.Name, "preview"); found {
		t.Fatal("rute plugin nonaktif harus tidak ada")
	}
}

func TestCustomCollection(t *testing.T) {
	pool, reg := setup(t, slugartikel.Options{Collection: "berita"})
	reg.SetEnabled(slugartikel.Name, true)
	ev := event(pool, records.HookCreate, "berita", map[string]any{"judul": "Kabar Baik"})
	if err := reg.RunBefore(context.Background(), ev); err != nil || ev.Record["slug"] != "kabar-baik" {
		t.Fatalf("%v %v", err, ev.Record)
	}
	ev = event(pool, records.HookCreate, "artikel", map[string]any{"judul": "Kabar Baik"})
	_ = reg.RunBefore(context.Background(), ev)
	if ev.Record["slug"] != nil {
		t.Fatal("collection bawaan tidak boleh ikut")
	}
}

func TestMaxLengthSetting(t *testing.T) {
	pool, reg := setup(t, slugartikel.Options{})
	ctx := context.Background()
	reg.SetEnabled(slugartikel.Name, true)

	// dari _plugins.config
	if _, err := pool.Exec(ctx, `INSERT INTO _plugins (name, version, config) VALUES ($1, $2, '{"max_length": 12}'::jsonb)`, slugartikel.Name, slugartikel.Version); err != nil {
		t.Fatal(err)
	}
	ev := event(pool, records.HookCreate, "artikel", map[string]any{"judul": "Belajar Go Itu Asyik"})
	if err := reg.RunBefore(ctx, ev); err != nil || ev.Record["slug"] != "belajar-go-i" {
		t.Fatalf("config: %v %v", err, ev.Record)
	}
	// variabel lingkungan menang atas config.
	t.Setenv(plugins.EnvName(slugartikel.Name, "max_length"), "10")
	ev = event(pool, records.HookCreate, "artikel", map[string]any{"judul": "Belajar Go Itu Asyik"})
	if err := reg.RunBefore(ctx, ev); err != nil || ev.Record["slug"] != "belajar-go" {
		t.Fatalf("env: %v %v", err, ev.Record)
	}
	// nilai salah: salah konfigurasi menjadi 500 generik, bukan pesan yang bocor ke klien.
	for _, bad := range []string{"abc", "9", "201"} {
		t.Setenv(plugins.EnvName(slugartikel.Name, "max_length"), bad)
		err := reg.RunBefore(ctx, event(pool, records.HookCreate, "artikel", map[string]any{"judul": "Halo"}))
		var he *records.HookError
		if !errors.As(err, &he) || he.Status != 500 || strings.Contains(he.Message, "max_length") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestPreviewEndpoint(t *testing.T) {
	pool, reg := setup(t, slugartikel.Options{})
	reg.SetEnabled(slugartikel.Name, true)
	call := func(q string) (int, map[string]any) {
		rt, params, found, allowed, _ := reg.Match("GET", slugartikel.Name, "preview")
		if !found || !allowed {
			t.Fatal("rute tidak ditemukan")
		}
		vals, _ := url.ParseQuery(q)
		resp, err := reg.Serve(context.Background(), slugartikel.Name, rt, &plugins.Request{Method: "GET", Path: "preview", Params: params, Query: vals, DB: pool})
		if err != nil {
			var pe *plugins.Error
			if errors.As(err, &pe) {
				return pe.Status, nil
			}
			t.Fatal(err)
		}
		return resp.Status, resp.JSON.(map[string]any)
	}
	if st, out := call("judul=Halo+Dunia"); st != 200 || out["slug"] != "halo-dunia" || out["max_length"] != 60 {
		t.Fatalf("%d %v", st, out)
	}
	for q, want := range map[string]int{"": 400, "judul=+++": 400, "judul=" + strings.Repeat("a", 501): 400, "judul=%3F%3F%3F": 422} {
		if st, _ := call(q); st != want {
			t.Errorf("%q = %d, harus %d", q, st, want)
		}
	}
}

func TestReportJobLogsAndRuns(t *testing.T) {
	pool, reg := setup(t, slugartikel.Options{})
	reg.SetEnabled(slugartikel.Name, true)
	s := &plugins.Scheduler{Registry: reg, Pool: pool, Instance: "i1"}
	res, err := s.RunNow(context.Background(), slugartikel.Name, "laporan")
	if err != nil || res.Status != "ok" || len(res.Output) != 1 || !strings.Contains(res.Output[0], "max_length 60") {
		t.Fatalf("%v %+v", err, res)
	}
}
