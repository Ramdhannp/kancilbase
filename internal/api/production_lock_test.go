package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
)

func TestProductionSchemaLock(t *testing.T) {
	e := newEnv(t)
	e.svc.Env = "production"
	ctx := context.Background()

	code, body := e.do("GET", "/api/admin/settings/schema", nil)
	if code != 200 || body["env"] != "production" || body["allowSchemaChanges"] != false || body["allowSchemaChangesInProduction"] != false {
		t.Fatalf("locked by default: %d %v", code, body)
	}
	// Perubahan skema ditolak; dry run tetap boleh (untuk pratinjau).
	if code, _ := e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"}); code != 403 || e.tableExists("posts") {
		t.Fatalf("locked create: %d", code)
	}
	if code, _ := e.do("POST", "/api/admin/collections?dryRun=true", map[string]any{"name": "posts"}); code != 200 {
		t.Errorf("dry run: %d", code)
	}
	// Rule bukan perubahan skema: tetap boleh diubah di production.
	if code, _ := e.do("PATCH", "/api/admin/collections/users/rules", map[string]any{"rules": map[string]any{"view": "id = @request.auth.id"}}); code != 200 {
		t.Errorf("rules in production: %d", code)
	}

	// Mode lingkungan tidak bisa diubah dari UI.
	if code, _ := e.do("PATCH", "/api/admin/settings/schema", map[string]any{"env": "dev"}); code != 400 {
		t.Errorf("env change: %d", code)
	}
	if code, _ := e.do("PATCH", "/api/admin/settings/schema", map[string]any{"allowSchemaChangesInProduction": "ya"}); code != 400 {
		t.Errorf("bad value: %d", code)
	}
	if code, _ := e.anon("PATCH", "/api/admin/settings/schema", map[string]any{"allowSchemaChangesInProduction": true}); code != 401 {
		t.Errorf("guard: %d", code)
	}

	code, body = e.do("PATCH", "/api/admin/settings/schema", map[string]any{"allowSchemaChangesInProduction": true, "confirm": true})
	if code != 200 || body["allowSchemaChanges"] != true || body["changedBy"] != "superuser" {
		t.Fatalf("unlock: %d %v", code, body)
	}
	if code, _ := e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"}); code != 201 {
		t.Fatalf("unlocked create: %d", code)
	}
	if code, body := e.do("PATCH", "/api/admin/settings/schema", map[string]any{"allowSchemaChangesInProduction": false}); code != 200 || body["allowSchemaChanges"] != false {
		t.Fatalf("relock: %d %v", code, body)
	}
	if code, _ := e.do("POST", "/api/admin/collections/posts/fields", map[string]any{"name": "title", "type": "text"}); code != 403 {
		t.Errorf("relocked add field: %d", code)
	}

	// Setiap perubahan izin tercatat di _logs; membuka kunci berlevel warn.
	var levels string
	_ = e.pool.QueryRow(ctx, `SELECT string_agg(level, ',' ORDER BY id) FROM _logs WHERE data->>'kind' = 'schema_lock_change'`).Scan(&levels)
	if levels != "warn,info" {
		t.Errorf("audit: %q", levels)
	}

	// Di dev, skema selalu bisa diubah walau setting production mati.
	e.svc.Env = "dev"
	if code, body := e.do("GET", "/api/admin/settings/schema", nil); code != 200 || body["allowSchemaChanges"] != true {
		t.Errorf("dev: %d %v", code, body)
	}
}

func TestProductionRuleChangesAreAudited(t *testing.T) {
	e := newEnv(t)
	e.svc.Env = "production"
	ctx := context.Background()

	code, body := e.do("PATCH", "/api/admin/collections/users/rules", map[string]any{
		"rules": map[string]any{"view": "id = @request.auth.id"}, "reason": "hotfix: pengguna hanya melihat profil sendiri",
	})
	if code != 200 {
		t.Fatalf("update: %d %v", code, body)
	}
	ch := body["changes"].([]any)[0].(map[string]any)
	if ch["env"] != "production" || ch["reason"] == "" || ch["ip"] == "" || ch["recordedIn"] != nil {
		t.Errorf("change: %v", ch)
	}
	var level, method, path string
	_ = e.pool.QueryRow(ctx, `SELECT level, method, path FROM _logs WHERE data->>'kind' = 'rule_change'`).Scan(&level, &method, &path)
	if level != "warn" || method != "PATCH" || path != "/api/admin/collections/users/rules" {
		t.Errorf("log row: %s %s %s", level, method, path)
	}

	// Riwayat lintas collection: hanya perubahan production yang belum masuk file migrasi.
	code, body = e.do("GET", "/api/admin/rules/history?env=production&unrecorded=true", nil)
	items, _ := body["items"].([]any)
	if code != 200 || len(items) != 1 || items[0].(map[string]any)["collection"] != "users" || items[0].(map[string]any)["reason"] == "" {
		t.Fatalf("audit: %d %v", code, body)
	}
	if code, body := e.do("GET", "/api/admin/rules/history?env=dev", nil); code != 200 || len(body["items"].([]any)) != 0 {
		t.Errorf("dev filter: %d %v", code, body)
	}
	if code, _ := e.do("GET", "/api/admin/rules/history?env=staging", nil); code != 400 {
		t.Errorf("bad env: %d", code)
	}
	if code, _ := e.do("GET", "/api/admin/rules/history?unrecorded=kadang", nil); code != 400 {
		t.Errorf("bad unrecorded: %d", code)
	}
	if code, _ := e.do("GET", "/api/admin/collections/users/rules/history", nil); code != 200 {
		t.Errorf("per collection history: %d", code)
	}
}

// Setiap jalur ubah skema (create, rename, delete, tambah/ubah/hapus field) ditolak di production
// dengan kode yang bisa dibaca klien, tanpa mengubah apa pun; dry run (pratinjau) tetap jalan.
func TestProductionLocksEverySchemaChangePath(t *testing.T) {
	e := newEnv(t)
	// Siapkan collection lengkap dengan field saat masih dev.
	if code, _ := e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"}); code != 201 {
		t.Fatalf("setup create: %d", code)
	}
	if code, _ := e.do("POST", "/api/admin/collections/posts/fields", map[string]any{"name": "title", "type": "text"}); code != 201 {
		t.Fatalf("setup field: %d", code)
	}
	e.svc.Env = "production"

	columns := func() string {
		var cols string
		_ = e.pool.QueryRow(context.Background(), `SELECT coalesce(string_agg(column_name || ':' || data_type, ',' ORDER BY column_name), '') FROM information_schema.columns WHERE table_name = 'posts'`).Scan(&cols)
		return cols
	}
	before := columns()
	paths := []struct {
		name, method, path string
		body               any
	}{
		{"create", "POST", "/api/admin/collections", map[string]any{"name": "baru"}},
		{"rename", "PATCH", "/api/admin/collections/posts", map[string]any{"name": "artikel"}},
		{"delete", "DELETE", "/api/admin/collections/posts", nil},
		{"add field", "POST", "/api/admin/collections/posts/fields", map[string]any{"name": "body", "type": "text"}},
		{"update field", "PATCH", "/api/admin/collections/posts/fields/title", map[string]any{"name": "title", "type": "text", "required": true}},
		{"delete field", "DELETE", "/api/admin/collections/posts/fields/title", nil},
	}
	for _, p := range paths {
		code, body := e.do(p.method, p.path, p.body)
		data, _ := body["data"].(map[string]any)
		if code != 403 || data["code"] != "schema_locked" {
			t.Errorf("%s: %d %v", p.name, code, body)
		}
		// Sama untuk token superuser berbasis header lain (tanpa sesi) dan tetap tertolak bagi anonim.
		if code, _ := e.anon(p.method, p.path, p.body); code != 401 {
			t.Errorf("%s anon: %d", p.name, code)
		}
		if code, _ := e.do(p.method, p.path+"?dryRun=true", p.body); code != 200 {
			t.Errorf("%s dry run: %d", p.name, code)
		}
	}
	if columns() != before || e.tableExists("baru") || e.tableExists("artikel") || !e.tableExists("posts") {
		t.Errorf("schema changed while locked: %q → %q", before, columns())
	}
	// Daftar collection dan metadata ikut tidak berubah.
	if code, body := e.do("GET", "/api/admin/collections/posts", nil); code != 200 || body["name"] != "posts" {
		t.Errorf("metadata: %d %v", code, body)
	}
	// Data collection tetap bisa dipakai: kunci hanya untuk skema.
	if code, _ := e.do("POST", "/api/collections/posts/records", map[string]any{"title": "x"}); code != 200 {
		t.Errorf("records while locked: %d", code)
	}
}

// Izin yang dicabut saat request perubahan skema sedang menunggu lock migrasi tetap dihormati:
// izin dicek ulang setelah lock didapat, bukan hanya di awal.
func TestProductionLockRecheckedAfterWaitingForMigrationLock(t *testing.T) {
	e := newEnv(t)
	e.svc.Env = "production"
	ctx := context.Background()
	if code, _ := e.do("PATCH", "/api/admin/settings/schema", map[string]any{"allowSchemaChangesInProduction": true, "confirm": true}); code != 200 {
		t.Fatal("unlock")
	}
	holder, err := e.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrate.LockKey); err != nil {
		t.Fatal(err)
	}

	type reply struct {
		code int
		body map[string]any
	}
	done := make(chan reply, 1)
	go func() {
		code, body := e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"})
		done <- reply{code, body}
	}()
	time.Sleep(300 * time.Millisecond) // request sudah lolos cek awal dan menunggu lock
	// Dikunci kembali langsung di database (SetAllowInProduction ikut antre di lock yang sama).
	if _, err := e.pool.Exec(ctx, `UPDATE _settings SET value = '{"allowChangesInProduction": false}' WHERE key = 'schema'`); err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_unlock($1)`, migrate.LockKey); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.code != 403 || e.tableExists("posts") {
			t.Fatalf("revoked while waiting: %d %v", r.code, r.body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("request never finished")
	}
}

// Setting yang rusak atau tidak dikenali dibaca sebagai terkunci (gagal tertutup), dan izin tidak
// bisa dibuka dari server dev supaya tidak ikut terbawa saat database disalin ke production.
func TestProductionLockFailsClosedAndCannotBeOpenedFromDev(t *testing.T) {
	e := newEnv(t)
	e.svc.Env = "production"
	ctx := context.Background()
	for name, raw := range map[string]string{
		"string":      `"ya"`,
		"tipe salah":  `{"allowChangesInProduction": "true"}`,
		"angka":       `1`,
		"kunci salah": `{"allow": true}`,
		"null":        `null`,
	} {
		if _, err := e.pool.Exec(ctx, `INSERT INTO _settings (key, value) VALUES ('schema', $1::jsonb) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, raw); err != nil {
			t.Fatal(err)
		}
		if code, body := e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"}); code != 403 || e.tableExists("posts") {
			t.Errorf("%s: %d %v", name, code, body)
		}
		if code, body := e.do("GET", "/api/admin/settings/schema", nil); code != 200 || body["allowSchemaChanges"] != false {
			t.Errorf("%s status: %d %v", name, code, body)
		}
	}

	// Dari dev: membuka ditolak dan tidak ada yang disimpan; mengunci kembali tetap boleh.
	if _, err := e.pool.Exec(ctx, `DELETE FROM _settings WHERE key = 'schema'`); err != nil {
		t.Fatal(err)
	}
	e.svc.Env = "dev"
	if code, body := e.do("PATCH", "/api/admin/settings/schema", map[string]any{"allowSchemaChangesInProduction": true}); code != 400 {
		t.Fatalf("open from dev: %d %v", code, body)
	}
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM _settings WHERE key = 'schema'`).Scan(&n)
	if n != 0 {
		t.Error("nothing may be stored when opening from dev")
	}
	e.svc.Env = "production"
	if code, body := e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"}); code != 403 {
		t.Errorf("still locked in production: %d %v", code, body)
	}
	if code, _ := e.do("PATCH", "/api/admin/settings/schema", map[string]any{"allowSchemaChangesInProduction": true, "confirm": true}); code != 200 {
		t.Fatal("open from production")
	}
	e.svc.Env = "dev"
	if code, body := e.do("PATCH", "/api/admin/settings/schema", map[string]any{"allowSchemaChangesInProduction": false}); code != 200 || body["allowSchemaChangesInProduction"] != false {
		t.Errorf("relock from dev: %d %v", code, body)
	}
}

// Pengaturan izin ubah skema di production bersifat eksplisit: membuka harus diakui (confirm) setelah
// server menyodorkan peringatannya, alasan opsional ikut tercatat, dan jejak audit memuat siapa,
// dari mana, dan kapan. Mengunci kembali tidak butuh pengakuan.
func TestProductionUnlockSettingIsExplicitAndAudited(t *testing.T) {
	e := newEnv(t)
	e.svc.Env = "production"
	ctx := context.Background()
	const path = "/api/admin/settings/schema"

	// Status memuat peringatan dari server, bahkan saat masih terkunci.
	code, body := e.do("GET", path, nil)
	warns, _ := body["unlockWarnings"].([]any)
	if code != 200 || len(warns) < 3 {
		t.Fatalf("status: %d %v", code, body)
	}

	// Tanpa pengakuan: 409 berisi peringatan, tidak ada yang berubah atau tercatat.
	for name, b := range map[string]map[string]any{
		"tanpa confirm": {"allowSchemaChangesInProduction": true},
		"confirm false": {"allowSchemaChangesInProduction": true, "confirm": false},
		"dengan alasan": {"allowSchemaChangesInProduction": true, "reason": "migrasi darurat"},
	} {
		code, body := e.do("PATCH", path, b)
		data, _ := body["data"].(map[string]any)
		if code != 409 || data["code"] != "confirmation_required" || len(data["warnings"].([]any)) != len(warns) {
			t.Errorf("%s: %d %v", name, code, body)
		}
	}
	if _, body := e.do("GET", path, nil); body["allowSchemaChanges"] != false || body["changedBy"] != nil {
		t.Fatalf("changed without confirmation: %v", body)
	}
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM _logs WHERE data->>'kind' = 'schema_lock_change'`).Scan(&n)
	if n != 0 {
		t.Fatalf("audit rows without confirmation: %d", n)
	}

	// Tipe yang salah ditolak.
	for name, b := range map[string]map[string]any{
		"confirm bukan bool": {"allowSchemaChangesInProduction": true, "confirm": "ya"},
		"reason bukan teks":  {"allowSchemaChangesInProduction": true, "confirm": true, "reason": 5},
		"kunci asing":        {"allowSchemaChangesInProduction": true, "confirm": true, "env": "dev"},
	} {
		if code, _ := e.do("PATCH", path, b); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}

	// Dibuka dengan pengakuan dan alasan (alasan terlalu panjang dipotong).
	long := make([]rune, 600)
	for i := range long {
		long[i] = 'a'
	}
	code, body = e.send("PATCH", path, map[string]any{"allowSchemaChangesInProduction": true, "confirm": true, "reason": "  " + string(long)},
		map[string]string{superuserHeader: "1", "User-Agent": "uji-admin/1.0"})
	if code != 200 || body["allowSchemaChanges"] != true || body["changedBy"] != "superuser" || len([]rune(body["reason"].(string))) != 500 {
		t.Fatalf("open: %d %v", code, body)
	}
	var level, method, p, ip, actor, reason, ua string
	err := e.pool.QueryRow(ctx, `SELECT level, method, path, coalesce(ip, ''), data->>'actor', data->>'reason', data->>'userAgent'
		FROM _logs WHERE data->>'kind' = 'schema_lock_change' AND (data->>'allow')::boolean`).Scan(&level, &method, &p, &ip, &actor, &reason, &ua)
	if err != nil || level != "warn" || method != "PATCH" || p != path || ip == "" || actor != "superuser" || len([]rune(reason)) != 500 || ua != "uji-admin/1.0" {
		t.Fatalf("audit: %v %s %s %s ip=%q %s %d %q", err, level, method, p, ip, actor, len(reason), ua)
	}

	// Membuka lagi yang sudah terbuka tidak menambah jejak; mengunci kembali tanpa confirm dan
	// membawa alasannya.
	if code, _ := e.do("PATCH", path, map[string]any{"allowSchemaChangesInProduction": true, "confirm": true}); code != 200 {
		t.Fatal("reopen")
	}
	code, body = e.do("PATCH", path, map[string]any{"allowSchemaChangesInProduction": false, "reason": "selesai"})
	if code != 200 || body["allowSchemaChanges"] != false || body["reason"] != "selesai" {
		t.Fatalf("relock: %d %v", code, body)
	}
	var levels string
	_ = e.pool.QueryRow(ctx, `SELECT string_agg(level, ',' ORDER BY id) FROM _logs WHERE data->>'kind' = 'schema_lock_change'`).Scan(&levels)
	if levels != "warn,info" {
		t.Errorf("audit levels: %q", levels)
	}
}
