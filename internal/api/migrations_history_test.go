package api_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Migrasi yang dijalankan lewat admin tercatat sebagai ui, lengkap dengan pelaku dan durasi.
func TestRunMigrationsRecordsHistory(t *testing.T) {
	e := newJWTEnv(t)
	dir := t.TempDir()
	e.api.MigrationsDir = dir
	adminID := seedSuperuser(e, "admin@contoh.id", "kancil12345")
	su := login(e, "admin@contoh.id", "kancil12345")
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `CREATE TABLE notes (id int)`); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "0001_tag.sql"), []byte("-- kancil:migration v1\n-- destructive: false\nALTER TABLE notes ADD COLUMN tag text;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := e.send("POST", "/api/admin/migrations/run", nil, bearer(su["token"].(string))); code != 200 || len(out["ran"].([]any)) != 1 {
		t.Fatalf("run: %d %v", code, out)
	}
	var via, col, id string
	var dur *int
	if err := e.pool.QueryRow(ctx, `SELECT applied_via, applied_by_collection, applied_by_id::text, duration_ms FROM _migrations WHERE file = '0001_tag.sql'`).Scan(&via, &col, &id, &dur); err != nil {
		t.Fatal(err)
	}
	if via != "ui" || col != "_superusers" || id != adminID || dur == nil || *dur < 0 {
		t.Fatalf("riwayat: via=%s pelaku=%s/%s durasi=%v", via, col, id, dur)
	}
	// File sistem tidak tercampur.
	var systemUI int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM _migrations WHERE file LIKE 'system/%' AND applied_via <> 'system'`).Scan(&systemUI)
	if systemUI != 0 {
		t.Fatalf("file sistem salah tercatat: %d", systemUI)
	}
}
