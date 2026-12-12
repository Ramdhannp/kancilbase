package migrate_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
)

// Kontrak bentuk _plugins (PRD 6.1 + updated_at): API admin plugin dan UI bergantung padanya.
func TestPluginsSchemaShape(t *testing.T) {
	ctx, pool := filesDB(t)
	want := map[string]colInfo{
		"id": {"uuid", false, true}, "name": {"text", false, false}, "version": {"text", false, false},
		"config": {"jsonb", false, true}, "enabled": {"boolean", false, true},
		"created_at": {"timestamp with time zone", false, true}, "updated_at": {"timestamp with time zone", false, true},
	}
	got := columns(t, ctx, pool, "_plugins")
	for name, w := range want {
		if g, ok := got[name]; !ok || g != w {
			t.Errorf("_plugins.%s: ada %+v, harus %+v (ada=%v)", name, g, w, ok)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("_plugins punya kolom tak terdaftar %q: perbarui kontrak, site/id/reference/plugins-schema.md, dan PRD", name)
		}
	}
	// id adalah primary key dan name unik (lewat constraint, bukan hanya indeks biasa).
	for _, c := range []struct{ typ, col string }{{"p", "id"}, {"u", "name"}} {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_constraint k JOIN pg_attribute a ON a.attrelid = k.conrelid AND a.attnum = ANY (k.conkey)
			WHERE k.conrelid = '_plugins'::regclass AND k.contype = $1 AND a.attname = $2`, c.typ, c.col).Scan(&n); err != nil || n != 1 {
			t.Errorf("constraint %s pada %s: %d (err=%v)", c.typ, c.col, n, err)
		}
	}
}

func TestPluginsDefaults(t *testing.T) {
	ctx, pool := filesDB(t)
	var id, config string
	var enabled bool
	var created, updated time.Time
	if err := pool.QueryRow(ctx, `INSERT INTO _plugins (name, version) VALUES ('midtrans', '0.5.0') RETURNING id, config::text, enabled, created_at, updated_at`).
		Scan(&id, &config, &enabled, &created, &updated); err != nil {
		t.Fatal(err)
	}
	if id == "" || config != "{}" {
		t.Errorf("default: id=%q config=%q", id, config)
	}
	// Plugin baru nonaktif: memasang tidak langsung membuka endpoint atau menjalankan hook.
	if enabled {
		t.Error("plugin baru harus nonaktif")
	}
	if time.Since(created) > time.Minute || time.Since(updated) > time.Minute {
		t.Errorf("waktu default: %v %v", created, updated)
	}
	// Konfigurasi nested dan boolean tersimpan apa adanya.
	if _, err := pool.Exec(ctx, `UPDATE _plugins SET config = '{"production": false, "provider": {"name": "fonnte"}}', enabled = true WHERE name = 'midtrans'`); err != nil {
		t.Fatal(err)
	}
	var prod bool
	if err := pool.QueryRow(ctx, `SELECT (config->>'production')::boolean FROM _plugins WHERE name = 'midtrans' AND enabled`).Scan(&prod); err != nil || prod {
		t.Errorf("config: %v %v", prod, err)
	}
}

func TestPluginsConstraints(t *testing.T) {
	ctx, pool := filesDB(t)
	ins := func(name, version string) error {
		_, err := pool.Exec(ctx, `INSERT INTO _plugins (name, version) VALUES ($1, $2)`, name, version)
		return err
	}
	for _, name := range []string{"a", "midtrans", "otp-whatsapp", "slack-notify", "p2p-v2", "a1", strings.Repeat("a", 40)} {
		if err := ins(name, "1.0.0"); err != nil {
			t.Errorf("nama %q harus sah: %v", name, err)
		}
	}
	for _, name := range []string{"", "Midtrans", "MIDTRANS", "1abc", "-abc", "abc-", "a--b", "a_b", "a b", "a/b", "a.b", "ünik", "a\n", strings.Repeat("a", 41), "../etc"} {
		if err := ins(name, "1.0.0"); err == nil {
			t.Errorf("nama %q harus ditolak", name)
		}
	}
	for _, v := range []string{"0.5.0", "1.2.3", "10.20.30", "1.0.0-rc.1", "1.0.0-alpha-2", "1.0.0+build.5", "1.0.0-rc.1+sha.abc"} {
		if err := ins("v"+strings.NewReplacer(".", "x", "+", "p", "-", "d").Replace(v), v); err != nil {
			t.Errorf("versi %q harus sah: %v", v, err)
		}
	}
	for _, v := range []string{"", "1", "1.0", "v1.0.0", "1.0.0.0", "1.0.x", "1.0.0 ", "latest", "1.0.0-", "1.0.0-rc 1", "1.0.0\n"} {
		if err := ins("badver", v); err == nil {
			t.Errorf("versi %q harus ditolak", v)
		}
	}
	// Unik: nama kedua ditolak, juga dengan huruf besar (ditolak format) dan tanpa pembeda versi.
	if err := ins("midtrans", "9.9.9"); err == nil {
		t.Error("nama duplikat harus ditolak")
	}
	// Konfigurasi harus objek JSON dan tidak boleh NULL.
	for _, cfg := range []string{`'[]'`, `'"teks"'`, `'42'`, `'null'`, `'true'`, `NULL`} {
		if _, err := pool.Exec(ctx, `INSERT INTO _plugins (name, version, config) VALUES ('cfgbad', '1.0.0', `+cfg+`)`); err == nil {
			t.Errorf("config %s harus ditolak", cfg)
		}
		if _, err := pool.Exec(ctx, `UPDATE _plugins SET config = `+cfg+` WHERE name = 'midtrans'`); err == nil {
			t.Errorf("update config %s harus ditolak", cfg)
		}
	}
	for _, col := range []string{"name", "version", "enabled", "created_at", "updated_at"} {
		if _, err := pool.Exec(ctx, `UPDATE _plugins SET `+col+` = NULL WHERE name = 'midtrans'`); err == nil {
			t.Errorf("%s tidak boleh NULL", col)
		}
	}
}

// Instalasi lama (tanpa _plugins) naik ke skema baru hanya dengan menjalankan file sistem yang
// belum ada: tabel dan data lain tidak tersentuh, dan riwayatnya tercatat sebagai migrasi sistem.
func TestPluginsMigrationUpgradesExistingInstall(t *testing.T) {
	ctx, pool := filesDB(t)
	all := migrate.System()
	var last migrate.Migration
	for _, m := range all {
		if strings.HasSuffix(m.Name, "_plugins.sql") {
			last = m
		}
	}
	if last.Name == "" {
		t.Fatal("0014_plugins.sql tidak ada di migrate.System()")
	}
	// Mundurkan ke keadaan sebelum plugin: tabel dan catatan riwayatnya dihapus, data lain tetap.
	if _, err := pool.Exec(ctx, `DROP TABLE _plugins`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM _migrations WHERE file = $1`, last.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO _superusers (email, password_hash) VALUES ('admin@contoh.id', 'x')`); err != nil {
		t.Fatal(err)
	}
	ran, err := migrate.Up(ctx, pool, all)
	if err != nil {
		t.Fatal(err)
	}
	if len(ran) != 1 || ran[0] != last.Name {
		t.Fatalf("hanya file plugin yang berjalan: %v", ran)
	}
	var via string
	if err := pool.QueryRow(ctx, `SELECT applied_via FROM _migrations WHERE file = $1`, last.Name).Scan(&via); err != nil || via != "system" {
		t.Errorf("applied_via: %q %v", via, err)
	}
	var admins int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM _superusers`).Scan(&admins); err != nil || admins != 1 {
		t.Errorf("data lain harus utuh: %d %v", admins, err)
	}
	if ran, err := migrate.Up(ctx, pool, all); err != nil || len(ran) != 0 {
		t.Errorf("up kedua idempoten: %v %v", ran, err)
	}
	// Dijalankan ulang terhadap tabel yang sudah ada tidak gagal (CREATE TABLE IF NOT EXISTS) dan tidak menghapus baris.
	if _, err := pool.Exec(ctx, `INSERT INTO _plugins (name, version) VALUES ('xendit', '0.5.0')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, last.SQL); err != nil {
		t.Fatalf("file bisa dijalankan ulang: %v", err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM _plugins`).Scan(&n); err != nil || n != 1 {
		t.Errorf("baris tetap ada: %d %v", n, err)
	}
}
