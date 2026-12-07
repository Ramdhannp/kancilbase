package collections

import (
	"context"
	"errors"
	"io/fs"
	"os"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
)

// ErrMigrationFilesDisabled: penulisan file migrasi tidak aktif (production atau
// writeMigrationFiles=false), jadi snapshot tidak bisa dibuat dari server ini.
var ErrMigrationFilesDisabled = errors.New("penulisan file migrasi tidak aktif: snapshot hanya tersedia di mode dev")

// SnapshotResult adalah file migrasi susulan.
type SnapshotResult struct {
	// Empty: database sudah sama dengan hasil file-file migrasi; tidak ada yang ditulis.
	Empty       bool                 `json:"empty"`
	File        string               `json:"file,omitempty"`
	Summary     string               `json:"summary,omitempty"`
	Destructive bool                 `json:"destructive"`
	SQL         []string             `json:"sql"`
	Changes     []migrate.MetaChange `json:"changes"`
	Content     string               `json:"content,omitempty"`
	DryRun      bool                 `json:"dryRun"`
	// Migration: path file yang ditulis (bukan dry run).
	Migration string   `json:"migration,omitempty"`
	Warnings  []string `json:"warnings,omitempty"`
}

// Snapshot membandingkan isi _collections dengan kondisi yang dijelaskan file-file di folder
// migrasi, lalu menulis satu file susulan berisi selisihnya (DDL + metadata). Database ini
// sudah berisi perubahannya, jadi file dicatat sebagai sudah dijalankan di sini dan hanya
// dijalankan di database lain. dryRun = hanya pratinjau isi file.
func (s *Service) Snapshot(ctx context.Context, dryRun bool) (*SnapshotResult, error) {
	if s.Migrations == nil {
		return nil, ErrMigrationFilesDisabled
	}
	res := &SnapshotResult{DryRun: dryRun, SQL: []string{}, Changes: []migrate.MetaChange{}}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Lock migrasi: tidak ada perubahan skema yang menyelip di antara baca dan catat.
	if err := migrate.AcquireXactLock(ctx, tx, s.lockTimeout(), s.Pool); err != nil {
		return nil, err
	}
	migs, err := migrate.FromFS(os.DirFS(s.Migrations.Directory()), ".", "")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	base, err := migrate.Baseline(migs)
	if err != nil {
		return nil, err
	}
	current, err := list(ctx, tx)
	if err != nil {
		return nil, err
	}
	f := migrate.SnapshotFile(base, current)
	pending, ok := s.Migrations.Prepare(f)
	if !ok {
		res.Empty = true
		return res, nil
	}
	written := false
	defer func() {
		if !written {
			s.Migrations.Release(pending)
		}
	}()
	res.File, res.Summary, res.Destructive, res.Content = pending.Name, f.Summary, f.Destructive, pending.Content
	if f.DDL != nil {
		res.SQL = f.DDL
	}
	if f.Meta != nil {
		res.Changes = f.Meta
	}
	if dryRun {
		return res, nil
	}
	if err := migrate.RecordApplied(ctx, tx, pending.Migration()); err != nil {
		return nil, err
	}
	// Perubahan rule yang sebelumnya belum ada di file (mis. diubah di production) kini
	// termuat di snapshot ini.
	if _, err := tx.Exec(ctx, `
		UPDATE _logs SET data = jsonb_set(data, '{recordedIn}', to_jsonb($2::text))
		WHERE data ->> 'kind' = $1 AND coalesce(data ->> 'recordedIn', '') = ''`, RuleChangeKind, pending.Name); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	path, err := s.Migrations.Commit(pending)
	written = true
	if err != nil {
		// Catatan _migrations sudah COMMIT; hapus lagi supaya snapshot bisa diulang.
		_, _ = s.Pool.Exec(context.WithoutCancel(ctx), `DELETE FROM _migrations WHERE file = $1`, pending.Name)
		return nil, err
	}
	res.Migration = path
	return res, nil
}
