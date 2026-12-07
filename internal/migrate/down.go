package migrate

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DownMarker membuka bagian "mundur" di file migrasi: baris komentar berisi SQL yang
// membatalkan DDL file itu. Karena berupa komentar, "up" tidak pernah menjalankannya.
const DownMarker = "-- kancil:down"

var (
	// ErrNothingToRollback: belum ada migrasi proyek yang tercatat.
	ErrNothingToRollback = errors.New("belum ada migrasi proyek yang dijalankan")
	// ErrNotReversible: file berisi DDL tapi tidak punya bagian -- kancil:down.
	ErrNotReversible = errors.New("migrasi tidak bisa dimundurkan otomatis")
	// ErrMissingFile: migrasi terakhir yang tercatat tidak ada di folder migrasi.
	ErrMissingFile = errors.New("file migrasi terakhir tidak ditemukan di folder migrasi")
)

// ReverseDDL membuat SQL pembatal untuk DDL buatan generator. ok=false bila ada statement
// yang tidak bisa dibalik tanpa kehilangan data (DROP, ubah tipe, dsb.) atau tidak dikenal.
func ReverseDDL(ddl []string) (down []string, ok bool) {
	for i := len(ddl) - 1; i >= 0; i-- {
		st := strings.TrimRight(strings.TrimSpace(ddl[i]), ";")
		var rev string
		switch {
		case reCreateTable.MatchString(st):
			rev = "DROP TABLE " + reCreateTable.FindStringSubmatch(st)[1]
		case reIndex.MatchString(st):
			rev = "DROP INDEX " + reIndex.FindStringSubmatch(st)[2]
		case reAddColumn.MatchString(st):
			m := reAddColumn.FindStringSubmatch(st)
			rev = "ALTER TABLE " + m[1] + " DROP COLUMN " + m[2]
		case reRenameCol.MatchString(st):
			m := reRenameCol.FindStringSubmatch(st)
			rev = "ALTER TABLE " + m[1] + " RENAME COLUMN " + m[3] + " TO " + m[2]
		case reRenameTable.MatchString(st):
			m := reRenameTable.FindStringSubmatch(st)
			rev = "ALTER TABLE " + m[2] + " RENAME TO " + m[1]
		default:
			return nil, false
		}
		down = append(down, rev)
	}
	return down, true
}

// ParseDown membaca SQL di bagian -- kancil:down (sampai penanda kancil berikutnya).
// "" bila file tidak punya bagian itu.
func ParseDown(sql string) string {
	idx := strings.Index(sql, DownMarker)
	if idx < 0 {
		return ""
	}
	var out []string
	for _, line := range strings.Split(sql[idx+len(DownMarker):], "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "--") {
			break
		}
		body := strings.TrimSpace(strings.TrimPrefix(line, "--"))
		if strings.HasPrefix(body, "kancil:") {
			break
		}
		out = append(out, body)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// ReverseMetadata membalik perubahan metadata: urutan dibalik, before/after ditukar, create
// menjadi delete dan sebaliknya.
func ReverseMetadata(meta []MetaChange) []MetaChange {
	out := make([]MetaChange, 0, len(meta))
	for i := len(meta) - 1; i >= 0; i-- {
		m := meta[i]
		r := MetaChange{Collection: m.Collection, ID: m.ID, Op: m.Op, Before: m.After, After: m.Before}
		switch m.Op {
		case OpCreate:
			r.Op = OpDelete
		case OpDelete:
			r.Op = OpCreate
		}
		// Nama collection yang diganti: baris dicari dengan nama sesudah perubahan.
		if r.Before != nil && r.Before.Name != "" {
			r.Collection = r.Before.Name
		}
		out = append(out, r)
	}
	return out
}

// DownOptions mengatur Down.
type DownOptions struct {
	// Apply menjalankan dan meng-commit; tanpa Apply hanya dry-run (di-ROLLBACK).
	Apply bool
	// ConfirmDestructive wajib bila SQL mundur menghapus data (mis. DROP TABLE berisi baris).
	ConfirmDestructive bool
	// Force: jalankan walau metadata database sudah berbeda dari hasil file.
	Force bool
}

// DownPlan hasil Down: file yang dimundurkan dan dampaknya.
type DownPlan struct {
	File        string
	SQL         string
	Impacts     []Impact
	Conflicts   []Conflict
	Destructive bool
	Applied     bool
}

// Down memundurkan migrasi proyek terakhir (urutan applied_at) di bawah advisory lock:
// SQL bagian -- kancil:down dijalankan, metadata _collections dibalik, dan barisnya dihapus
// dari _migrations, semuanya dalam satu transaksi. Tanpa opts.Apply, atau bila butuh
// konfirmasi, transaksi di-ROLLBACK dan rencananya dikembalikan.
func Down(ctx context.Context, pool *pgxpool.Pool, migs []Migration, opts DownOptions) (*DownPlan, error) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Release()
	if err := acquireSessionLock(ctx, conn, DefaultLockTimeout, pool); err != nil {
		return nil, err
	}
	defer releaseSessionLock(conn)
	if _, err := conn.Exec(ctx, createMigrationsTable); err != nil {
		return nil, err
	}

	var file, sum string
	err = conn.QueryRow(ctx, `SELECT file, checksum FROM _migrations WHERE file NOT LIKE 'system/%'
		ORDER BY applied_at DESC, file DESC LIMIT 1`).Scan(&file, &sum)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNothingToRollback
	}
	if err != nil {
		return nil, err
	}
	var m *Migration
	for i := range migs {
		if migs[i].Name == file {
			m = &migs[i]
		}
	}
	if m == nil {
		return nil, fmt.Errorf("%w: %s", ErrMissingFile, file)
	}
	if m.Checksum() != sum {
		return nil, fmt.Errorf("%w: %s", ErrChecksumMismatch, file)
	}
	meta, err := ParseMetadata(m.SQL)
	if err != nil {
		return nil, fmt.Errorf("migrasi %s: %w", file, err)
	}
	plan := &DownPlan{File: file, SQL: ParseDown(m.SQL)}
	if plan.SQL == "" && len(Statements(m.SQL)) > 0 {
		return plan, fmt.Errorf("%w: %s berisi DDL tanpa bagian %q; tulis SQL pembatalnya di sana (sebagai komentar)", ErrNotReversible, file, DownMarker)
	}
	reverse := ReverseMetadata(meta)

	tx, err := conn.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op setelah commit
	if plan.SQL != "" {
		plan.Impacts = analyzeDDL(ctx, tx, plan.SQL)
		plan.Destructive = HasDanger(plan.Impacts)
	}
	plan.Conflicts, _ = compareMetadata(ctx, tx, reverse)
	if plan.SQL != "" {
		if _, err := tx.Exec(ctx, plan.SQL); err != nil {
			return plan, fmt.Errorf("mundur %s gagal (di-rollback): %w", file, err)
		}
	}
	if err := ApplyMetadata(ctx, tx, reverse); err != nil {
		return plan, fmt.Errorf("mundur %s gagal (di-rollback): %w", file, err)
	}
	if len(reverse) > 0 {
		if _, err := tx.Exec(ctx, `SELECT pg_notify($1, '')`, schemaChannel); err != nil {
			return plan, err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM _migrations WHERE file = $1`, file); err != nil {
		return plan, err
	}
	switch {
	case !opts.Apply:
		return plan, nil
	case plan.Destructive && !opts.ConfirmDestructive, len(plan.Conflicts) > 0 && !opts.Force:
		return plan, &ConfirmationRequired{Files: []FilePreview{{File: file, Destructive: plan.Destructive, Impacts: plan.Impacts, Conflicts: plan.Conflicts}}}
	}
	if err := tx.Commit(ctx); err != nil {
		return plan, err
	}
	plan.Applied = true
	return plan, nil
}
