package migrate_test

import (
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
)

// Skema tabel pengguna dan sesi mengikuti PRD 6.1: kolom, tipe, dan indeks yang dipakai query auth.
func TestAuthSchemaColumns(t *testing.T) {
	ctx, pool := filesDB(t)
	want := map[string][]string{
		"users":         {"id:uuid", "email:text", "password_hash:text", "verified:boolean", "name:text", "created_at:timestamp with time zone", "updated_at:timestamp with time zone"},
		"_superusers":   {"id:uuid", "email:text", "password_hash:text", "created_at:timestamp with time zone", "updated_at:timestamp with time zone"},
		"_sessions":     {"id:uuid", "collection:text", "record_id:uuid", "refresh_token_hash:text", "user_agent:text", "ip:text", "expires_at:timestamp with time zone", "revoked:boolean", "created_at:timestamp with time zone"},
		"_auth_tokens":  {"id:uuid", "collection:text", "record_id:uuid", "type:text", "token_hash:text", "expires_at:timestamp with time zone", "used_at:timestamp with time zone"},
		"_oauth_states": {"id:uuid", "provider:text", "state:text", "code_verifier:text", "redirect_to:text", "expires_at:timestamp with time zone"},
	}
	for table, cols := range want {
		for _, c := range cols {
			name, typ, _ := strings.Cut(c, ":")
			var got string
			err := pool.QueryRow(ctx, `SELECT data_type FROM information_schema.columns WHERE table_name = $1 AND column_name = $2`, table, name).Scan(&got)
			if err != nil {
				t.Errorf("%s.%s tidak ada: %v", table, name, err)
				continue
			}
			if got != typ {
				t.Errorf("%s.%s bertipe %s, seharusnya %s", table, name, got, typ)
			}
		}
	}
}

func TestAuthSchemaIndexes(t *testing.T) {
	ctx, pool := filesDB(t)
	want := map[string][]string{
		"users_email_lower_idx":       {"UNIQUE", "lower(email)"},
		"_superusers_email_lower_idx": {"UNIQUE", "lower(email)"},
		"_sessions_owner_idx":         {"collection", "record_id"},
		"_auth_tokens_owner_idx":      {"collection", "record_id"},
		"_sessions_expires_idx":       {"expires_at"},
		"_auth_tokens_expires_idx":    {"expires_at"},
	}
	for name, parts := range want {
		var def string
		if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE indexname = $1`, name).Scan(&def); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, p := range parts {
			if !strings.Contains(def, p) {
				t.Errorf("%s tidak memuat %s: %s", name, p, def)
			}
		}
	}
	// Sesi dan token tidak memakai FK (tabel tujuan dinamis); dibersihkan oleh logika aplikasi.
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_constraint WHERE contype = 'f' AND conrelid IN ('_sessions'::regclass, '_auth_tokens'::regclass)`).Scan(&n); err != nil || n != 0 {
		t.Errorf("FK pada _sessions/_auth_tokens: %d %v", n, err)
	}
}

func TestUsersEmailConstraints(t *testing.T) {
	ctx, pool := filesDB(t)
	ins := `INSERT INTO users (email, password_hash) VALUES ($1, 'x')`
	if _, err := pool.Exec(ctx, ins, "rani@contoh.id"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"RANI@contoh.id", "", " rani2@contoh.id", "rani3@contoh.id "} {
		if _, err := pool.Exec(ctx, ins, bad); err == nil {
			t.Errorf("email %q seharusnya ditolak", bad)
		}
	}
	// Email unik tanpa membedakan huruf besar-kecil, juga untuk sesi: token refresh unik.
	var uid string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM users LIMIT 1`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	ses := `INSERT INTO _sessions (collection, record_id, refresh_token_hash, expires_at) VALUES ('users', $1, $2, now() + interval '1 day')`
	if _, err := pool.Exec(ctx, ses, uid, "h1"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, ses, uid, "h1"); err == nil {
		t.Error("refresh_token_hash ganda seharusnya ditolak")
	}
	if res, err := migrate.Up(ctx, pool, migrate.System()); err != nil || len(res) != 0 {
		t.Fatalf("ulang: %v %+v", err, res)
	}
}
