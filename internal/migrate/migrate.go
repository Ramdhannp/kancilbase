// Package migrate menjalankan migrasi SQL secara berurutan dengan advisory lock
// dan mencatat nama file + checksum di tabel _migrations.
package migrate

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// LockKey adalah kunci advisory lock untuk semua migrasi ("kancil" dalam heksadesimal),
// supaya dua instance tidak menjalankan migrasi bersamaan.
const LockKey int64 = 0x6b616e63696c

//go:embed system/*.sql
var systemFS embed.FS

// Migration adalah satu file migrasi.
type Migration struct {
	// Name unik dan menentukan urutan, mis. "system/0001_init.sql".
	Name string
	SQL  string
}

// Checksum mendeteksi file migrasi yang berubah setelah dijalankan.
func (m Migration) Checksum() string {
	sum := sha256.Sum256([]byte(m.SQL))
	return hex.EncodeToString(sum[:])
}

// System mengembalikan migrasi tabel sistem bawaan, terurut.
func System() []Migration {
	migs, err := FromFS(systemFS, "system", "system/")
	if err != nil {
		panic(err) // embed dicek saat build; error di sini adalah bug.
	}
	return migs
}

// FromFS membaca semua file .sql di dir (terurut nama) dengan prefix pada Name.
func FromFS(fsys fs.FS, dir, prefix string) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	var migs []Migration
	for _, e := range entries {
		if e.IsDir() || path.Ext(e.Name()) != ".sql" {
			continue
		}
		b, err := fs.ReadFile(fsys, path.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		migs = append(migs, Migration{Name: prefix + e.Name(), SQL: string(b)})
	}
	sort.Slice(migs, func(i, j int) bool { return migs[i].Name < migs[j].Name })
	return migs, nil
}

// ErrChecksumMismatch: file migrasi yang sudah dijalankan isinya berubah.
var ErrChecksumMismatch = errors.New("checksum migrasi berbeda dengan yang tercatat di _migrations")

// Via mencatat dari mana migrasi dijalankan (kolom applied_via).
const (
	ViaCLI    = "cli"    // kancil migrate up, atau kancil serve saat startup
	ViaUI     = "ui"     // admin UI / API admin
	ViaSystem = "system" // migrasi tabel sistem bawaan
)

// Actor siapa yang menjalankan migrasi lewat admin; kosong untuk CLI dan startup.
type Actor struct {
	Collection string
	ID         string
}

// createMigrationsTable membuat tabel riwayat dan menambah kolom riwayat bila instalasi lama belum
// punya: applied_via (cli/ui/system), duration_ms, pelaku (collection + id, tanpa FK karena tabel
// tujuan dinamis), serta batas isian (checksum = SHA-256 hex, durasi tidak negatif). Constraint
// checksum NOT VALID agar baris lama tidak dipindai. Urutan cek → kunci → cek ulang membuat
// beberapa instance yang naik versi bersamaan tidak saling menabrak.
const createMigrationsTable = `
CREATE TABLE IF NOT EXISTS _migrations (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  file        text NOT NULL UNIQUE,
  checksum    text NOT NULL,
  applied_at  timestamptz NOT NULL DEFAULT now()
);
DO $kb$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM information_schema.columns
                 WHERE table_schema = current_schema() AND table_name = '_migrations' AND column_name = 'applied_via') THEN
    PERFORM pg_advisory_xact_lock(hashtext('kancil_migrations_history_schema'));
    IF NOT EXISTS (SELECT 1 FROM information_schema.columns
                   WHERE table_schema = current_schema() AND table_name = '_migrations' AND column_name = 'applied_via') THEN
      ALTER TABLE _migrations
        ADD COLUMN applied_via text NOT NULL DEFAULT 'cli',
        ADD COLUMN duration_ms integer,
        ADD COLUMN applied_by_collection text,
        ADD COLUMN applied_by_id uuid,
        ADD CONSTRAINT _migrations_applied_via_check CHECK (applied_via IN ('cli', 'ui', 'system')),
        ADD CONSTRAINT _migrations_duration_check CHECK (duration_ms IS NULL OR duration_ms >= 0),
        ADD CONSTRAINT _migrations_actor_check CHECK ((applied_by_collection IS NULL) = (applied_by_id IS NULL)),
        ADD CONSTRAINT _migrations_checksum_check CHECK (checksum ~ '^[0-9a-f]{64}$') NOT VALID;
      UPDATE _migrations SET applied_via = 'system' WHERE file LIKE 'system/%';
      CREATE INDEX IF NOT EXISTS _migrations_applied_at_idx ON _migrations (applied_at DESC, file);
    END IF;
  END IF;
END
$kb$`

// recordSQL mencatat satu migrasi yang dijalankan.
const recordSQL = `INSERT INTO _migrations (file, checksum, applied_via, duration_ms, applied_by_collection, applied_by_id)
	VALUES ($1, $2, $3, $4, NULLIF($5, ''), NULLIF($6, '')::uuid)`

// via menentukan nilai applied_via: file sistem selalu "system".
func viaFor(name, via string) string {
	if strings.HasPrefix(name, "system/") {
		return ViaSystem
	}
	if via == "" {
		return ViaCLI
	}
	return via
}

// Applied mengembalikan peta nama file → checksum yang sudah dijalankan.
func Applied(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}) (map[string]string, error) {
	rows, err := q.Query(ctx, `SELECT file, checksum FROM _migrations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var file, sum string
		if err := rows.Scan(&file, &sum); err != nil {
			return nil, err
		}
		out[file] = sum
	}
	return out, rows.Err()
}

// Up menjalankan migrasi yang belum tercatat, masing-masing dalam transaksi sendiri,
// di bawah advisory lock. Aman dijalankan berulang (idempotent) dan dari beberapa instance:
// file yang sudah tercatat dilewati (checksum harus sama), instance lain menunggu lock lalu
// melihat file itu sudah tercatat. File buatan generator ikut menerapkan metadata
// _collections-nya.
// Up tidak meminta konfirmasi: dipakai untuk migrasi sistem dan file yang sudah diperiksa.
// Migrasi pengguna dijalankan lewat UpChecked.
// Mengembalikan nama migrasi yang baru dijalankan.
func Up(ctx context.Context, pool *pgxpool.Pool, migs []Migration) ([]string, error) {
	return up(ctx, pool, migs, runOptions{})
}

// check dijalankan di transaksi tiap file sebelum DDL-nya; error membatalkan file itu.
type checkFunc func(ctx context.Context, tx pgx.Tx, m Migration, meta []MetaChange) error

type runOptions struct {
	// lockTimeout: batas menunggu migrasi lain; 0 = DefaultLockTimeout, <0 = tanpa batas.
	lockTimeout time.Duration
	// locked dijalankan sekali setelah lock didapat, sebelum file apa pun.
	locked func(ctx context.Context, conn *pgxpool.Conn) error
	check  checkFunc
	// via dan actor dicatat di riwayat (via kosong = cli).
	via   string
	actor Actor
}

// ErrInvalidMigrationSet: daftar migrasi tidak valid (nama kosong atau ganda).
var ErrInvalidMigrationSet = errors.New("daftar migrasi tidak valid")

// validateSet menolak nama kosong dan nama ganda sebelum lock diambil: nama ganda baru
// ketahuan lewat unique violation di tengah jalan dan membuat file kedua gagal setelah
// file pertama sudah dicatat.
func validateSet(migs []Migration) error {
	seen := make(map[string]bool, len(migs))
	for _, m := range migs {
		if strings.TrimSpace(m.Name) == "" {
			return fmt.Errorf("%w: ada migrasi tanpa nama", ErrInvalidMigrationSet)
		}
		if seen[m.Name] {
			return fmt.Errorf("%w: nama ganda %s", ErrInvalidMigrationSet, m.Name)
		}
		seen[m.Name] = true
	}
	return nil
}

func up(ctx context.Context, pool *pgxpool.Pool, migs []Migration, opts runOptions) ([]string, error) {
	if err := validateSet(migs); err != nil {
		return nil, err
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Release()

	timeout := opts.lockTimeout
	if timeout == 0 {
		timeout = DefaultLockTimeout
	}
	// Pemegang lock dibaca lewat pool (koneksi lain) bila waktu tunggu habis.
	if err := acquireSessionLock(ctx, conn, timeout, pool); err != nil {
		return nil, err
	}
	defer releaseSessionLock(conn)

	if _, err := conn.Exec(ctx, createMigrationsTable); err != nil {
		return nil, fmt.Errorf("gagal membuat tabel _migrations: %w", err)
	}
	applied, err := Applied(ctx, conn)
	if err != nil {
		return nil, err
	}
	if opts.locked != nil {
		if err := opts.locked(ctx, conn); err != nil {
			return nil, err
		}
	}

	var ran []string
	for _, m := range migs {
		sum := m.Checksum()
		if prev, ok := applied[m.Name]; ok {
			if prev != sum {
				return ran, fmt.Errorf("%w: %s", ErrChecksumMismatch, m.Name)
			}
			continue
		}
		meta, err := ParseMetadata(m.SQL)
		if err != nil {
			return ran, fmt.Errorf("migrasi %s: %w", m.Name, err)
		}
		// Satu file = satu transaksi: DDL, metadata _collections, dan catatan _migrations
		// berhasil bersama atau batal bersama, jadi file tidak pernah setengah jalan.
		started := time.Now()
		if err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if opts.check != nil {
				if err := opts.check(ctx, tx, m, meta); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, m.SQL); err != nil {
				return err
			}
			if err := ApplyMetadata(ctx, tx, meta); err != nil {
				return err
			}
			if len(meta) > 0 {
				if _, err := tx.Exec(ctx, `SELECT pg_notify($1, '')`, schemaChannel); err != nil {
					return err
				}
			}
			_, err := tx.Exec(ctx, recordSQL, m.Name, sum, viaFor(m.Name, opts.via),
				int(time.Since(started).Milliseconds()), opts.actor.Collection, opts.actor.ID)
			return err
		}); err != nil {
			return ran, fmt.Errorf("migrasi %s gagal (di-rollback): %w", m.Name, err)
		}
		ran = append(ran, m.Name)
	}
	return ran, nil
}
