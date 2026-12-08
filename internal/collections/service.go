// Package collections mengelola metadata _collections beserta tabel Postgres-nya.
// Setiap perubahan skema berjalan dalam satu transaksi: DDL + metadata, atau tidak sama sekali.
package collections

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

var (
	// ErrNotFound: collection tidak ada.
	ErrNotFound = errors.New("Collection tidak ditemukan.")
	// ErrFieldNotFound: field tidak ada di collection.
	ErrFieldNotFound = errors.New("Field tidak ditemukan.")
	// ErrSchemaLocked: perubahan skema dimatikan (mode production).
	ErrSchemaLocked = errors.New("Perubahan skema dimatikan di mode production. Jalankan migrasi lewat `kancil migrate up`, atau aktifkan sementara di Migrasi → Pengaturan mode.")
)

// ConflictError: permintaan valid tapi bertentangan dengan keadaan data (HTTP 409).
type ConflictError struct{ Message string }

func (e *ConflictError) Error() string { return e.Message }

// Service adalah akses ke collection.
type Service struct {
	Pool *pgxpool.Pool
	// Env: "dev" (skema bebas diubah) atau "production" (dikunci kecuali diizinkan eksplisit
	// lewat SetAllowInProduction). Kosong = pakai AllowSchemaChanges.
	Env string
	// AllowSchemaChanges false = create/rename/delete ditolak. Hanya dipakai bila Env kosong.
	AllowSchemaChanges bool
	// CacheTTL umur maksimum cache collection untuk jalur REST (0 = DefaultCacheTTL).
	CacheTTL time.Duration
	// Migrations (mode dev) menulis file migrasi otomatis setiap kali skema atau rule berubah.
	// nil = tidak menulis file (production: skema dikunci, rule dicatat di _logs).
	Migrations *migrate.Generator
	Logger     *slog.Logger
	// LockTimeout: batas menunggu migrasi yang sedang berjalan sebelum perubahan skema
	// ditolak dengan migrate.LockedError (0 = DefaultSchemaLockTimeout, <0 = tanpa batas).
	LockTimeout time.Duration

	cache cache
}

func (s *Service) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

// DefaultSchemaLockTimeout: batas menunggu migrasi lain untuk perubahan skema dari admin UI.
const DefaultSchemaLockTimeout = 10 * time.Second

func (s *Service) lockTimeout() time.Duration {
	if s.LockTimeout != 0 {
		return s.LockTimeout
	}
	return DefaultSchemaLockTimeout
}

// Result adalah hasil perubahan skema: collection terbaru dan SQL yang (akan) dijalankan.
type Result struct {
	Collection *schema.Collection `json:"collection,omitempty"`
	SQL        []string           `json:"sql"`
	DryRun     bool               `json:"dryRun"`
	// Warnings berisi hal yang perlu diperhatikan, mis. rule yang masih memakai field terhapus.
	Warnings []string `json:"warnings,omitempty"`
	// Migration adalah path file migrasi yang dibuat otomatis (mode dev), bila ada.
	Migration string `json:"migration,omitempty"`
	// Impacts: dampak statement destruktif terhadap data saat ini (dihitung sebelum dijalankan).
	Impacts []migrate.Impact `json:"impacts,omitempty"`
	// Destructive: perubahan menghapus atau mengubah data; tanpa dryRun butuh konfirmasi.
	Destructive bool `json:"destructive"`
	// ConfirmWord: kata yang harus dikirim sebagai konfirmasi (nama collection).
	ConfirmWord string `json:"confirmWord,omitempty"`
}

// ConfirmationRequiredError: perubahan destruktif ditolak karena konfirmasi tidak ada atau
// salah. Transaksi di-rollback; Result berisi SQL dan dampaknya.
type ConfirmationRequiredError struct {
	Result *Result
}

func (e *ConfirmationRequiredError) Error() string {
	what := "mengubah data yang sudah ada (mis. konversi tipe kolom)"
	for _, im := range e.Result.Impacts {
		if strings.HasPrefix(im.Kind, "drop_") {
			what = "menghapus data secara permanen"
			break
		}
	}
	return fmt.Sprintf("Perubahan ini %s. Konfirmasi dengan mengetik nama collection %q.", what, e.Result.ConfirmWord)
}

type confirmKey struct{}

// WithConfirmation menandai ctx dengan kata konfirmasi dari pengguna untuk perubahan destruktif.
func WithConfirmation(ctx context.Context, word string) context.Context {
	return context.WithValue(ctx, confirmKey{}, word)
}

func confirmation(ctx context.Context) string {
	w, _ := ctx.Value(confirmKey{}).(string)
	return strings.TrimSpace(w)
}

type queryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

const selectCols = `id::text, name, type, fields, rules, indexes, is_system, created_at, updated_at`

func scan(row pgx.Row) (*schema.Collection, error) {
	var c schema.Collection
	var fields, rules, indexes []byte
	if err := row.Scan(&c.ID, &c.Name, &c.Type, &fields, &rules, &indexes, &c.IsSystem, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(fields, &c.Fields); err != nil {
		return nil, fmt.Errorf("fields collection %s rusak: %w", c.Name, err)
	}
	if err := json.Unmarshal(rules, &c.Rules); err != nil {
		return nil, fmt.Errorf("rules collection %s rusak: %w", c.Name, err)
	}
	if err := json.Unmarshal(indexes, &c.Indexes); err != nil {
		return nil, fmt.Errorf("indexes collection %s rusak: %w", c.Name, err)
	}
	if c.Indexes == nil {
		c.Indexes = []string{}
	}
	return &c, nil
}

func list(ctx context.Context, q queryer) ([]*schema.Collection, error) {
	rows, err := q.Query(ctx, `SELECT `+selectCols+` FROM _collections ORDER BY is_system, created_at, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*schema.Collection
	for rows.Next() {
		c, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func get(ctx context.Context, q queryer, idOrName string) (*schema.Collection, error) {
	c, err := scan(q.QueryRow(ctx, `SELECT `+selectCols+` FROM _collections WHERE id::text = $1 OR name = $1`, idOrName))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

// List mengembalikan semua collection.
func (s *Service) List(ctx context.Context) ([]*schema.Collection, error) { return list(ctx, s.Pool) }

// Get mencari collection berdasarkan id atau nama.
func (s *Service) Get(ctx context.Context, idOrName string) (*schema.Collection, error) {
	return get(ctx, s.Pool, idOrName)
}

// Count menghitung jumlah record di tabel collection.
func (s *Service) Count(ctx context.Context, name string) (int64, error) {
	var n int64
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM `+schema.Ident(name)).Scan(&n)
	return n, err
}

// recordingTx mencatat DDL yang dijalankan lewat execAll, untuk ditulis ke file migrasi.
type recordingTx struct {
	pgx.Tx
	ddl     []string
	impacts []migrate.Impact
}

// schemaTx menjalankan fn dalam transaksi yang memegang advisory lock skema.
// Saat dryRun, transaksi selalu di-rollback sehingga SQL tervalidasi tanpa mengubah apa pun.
// Bila Migrations diisi (mode dev), DDL yang dijalankan beserta diff metadata _collections
// ditulis menjadi file migrasi setelah COMMIT; path-nya dikembalikan di res.Migration.
func (s *Service) schemaTx(ctx context.Context, dryRun bool, res *Result, fn func(tx pgx.Tx) error) error {
	// Cek cepat sebelum menunggu lock; dicek ulang di dalam transaksi.
	if !dryRun {
		if ok, err := s.schemaChangesAllowed(ctx, s.Pool); err != nil {
			return err
		} else if !ok {
			return ErrSchemaLocked
		}
	}
	raw, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = raw.Rollback(ctx) }()
	tx := &recordingTx{Tx: raw}
	// Menunggu migrasi yang sedang berjalan, tapi tidak tanpa batas: request admin UI
	// dibalas "sedang dikunci" daripada menggantung.
	if err := migrate.AcquireXactLock(ctx, raw, s.lockTimeout(), s.Pool); err != nil {
		return err
	}
	if !dryRun {
		if ok, err := s.schemaChangesAllowed(ctx, tx); err != nil {
			return err
		} else if !ok {
			return ErrSchemaLocked
		}
	}
	record := s.Migrations != nil && !dryRun
	var before []*schema.Collection
	if record {
		if before, err = list(ctx, tx); err != nil {
			return err
		}
	}
	if err := fn(tx); err != nil {
		return err
	}
	for _, im := range tx.impacts {
		res.Impacts = append(res.Impacts, im)
		if im.Severity == migrate.SeverityDanger {
			res.Destructive = true
			if res.ConfirmWord == "" {
				res.ConfirmWord = im.Table
			}
		}
	}
	if dryRun {
		return nil
	}
	if res.Destructive && !strings.EqualFold(confirmation(ctx), res.ConfirmWord) {
		return &ConfirmationRequiredError{Result: res}
	}
	var pending migrate.Pending
	var hasFile bool
	if record {
		after, err := list(ctx, tx)
		if err != nil {
			return err
		}
		pending, hasFile = s.Migrations.Prepare(migrate.NewFile(tx.ddl, migrate.DiffCollections(before, after)))
		if hasFile {
			// Nama file dilepas bila transaksi batal sebelum file ditulis.
			defer func() {
				if hasFile {
					s.Migrations.Release(pending)
				}
			}()
			// Database ini sudah berisi perubahannya: catat file sebagai sudah dijalankan.
			if err := migrate.RecordApplied(ctx, tx, pending.Migration()); err != nil {
				return err
			}
		}
	}
	// NOTIFY di dalam transaksi: hanya terkirim bila COMMIT berhasil.
	if _, err := tx.Exec(ctx, `SELECT pg_notify($1, '')`, SchemaChannel); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Invalidate()
	if hasFile {
		s.commitMigration(pending, res)
		hasFile = false
	}
	return nil
}

// commitMigration menulis file migrasi. Perubahan di database sudah COMMIT, jadi kegagalan
// menulis file tidak membatalkan operasi; pengguna diberi peringatan agar bisa membuat
// snapshot ulang.
func (s *Service) commitMigration(p migrate.Pending, res *Result) {
	path, err := s.Migrations.Commit(p)
	if err != nil {
		msg := "Gagal menulis file migrasi: " + err.Error() + ". Jalankan `kancil migrate snapshot` untuk menyusulkannya."
		if res != nil {
			res.Warnings = append(res.Warnings, msg)
		}
		s.logger().Error("gagal menulis file migrasi", "err", err)
		return
	}
	if res != nil {
		res.Migration = path
	}
}

func execAll(ctx context.Context, tx pgx.Tx, stmts []string) error {
	rec, recording := tx.(*recordingTx)
	for _, stmt := range stmts {
		// Dampak dihitung sebelum statement berjalan, selagi datanya masih ada.
		if recording && migrate.IsDestructive(stmt) {
			rec.impacts = append(rec.impacts, migrate.AnalyzeDDL(ctx, rec, stmt)...)
		}
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return translatePgError(err)
		}
	}
	if recording {
		rec.ddl = append(rec.ddl, stmts...)
	}
	return nil
}

func translatePgError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "42P07": // duplicate_table
			return &ConflictError{Message: "Tabel dengan nama itu sudah ada di database."}
		case "23503": // foreign_key_violation
			return &ConflictError{Message: "Masih ada data yang merujuk ke collection ini."}
		}
	}
	return err
}

func nameTaken(ctx context.Context, tx pgx.Tx, name, exceptID string) (bool, error) {
	var taken bool
	err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM _collections WHERE lower(name) = lower($1) AND id::text <> $2)`,
		name, exceptID).Scan(&taken)
	return taken, err
}

// Create membuat collection baru beserta tabelnya. Collection baru selalu terkunci (semua rule kosong).
func (s *Service) Create(ctx context.Context, name, collectionType string, dryRun bool) (*Result, error) {
	name = strings.TrimSpace(name)
	if err := schema.ValidateCollectionName(name); err != nil {
		return nil, err
	}
	if err := schema.ValidateType(collectionType); err != nil {
		return nil, err
	}
	fields := schema.DefaultFields(collectionType)
	res := &Result{SQL: schema.CreateTableSQL(name, fields), DryRun: dryRun}

	err := s.schemaTx(ctx, dryRun, res, func(tx pgx.Tx) error {
		taken, err := nameTaken(ctx, tx, name, "")
		if err != nil {
			return err
		}
		if taken {
			return &schema.ValidationError{Field: "name", Message: fmt.Sprintf("Collection “%s” sudah ada.", name)}
		}
		if err := execAll(ctx, tx, res.SQL); err != nil {
			return err
		}
		fieldsJSON, _ := json.Marshal(fields)
		// Rule ditulis eksplisit (bukan mengandalkan default kolom): collection baru terkunci.
		rulesJSON, _ := json.Marshal(LockedRules())
		c, err := scan(tx.QueryRow(ctx,
			`INSERT INTO _collections (name, type, fields, rules) VALUES ($1, $2, $3, $4) RETURNING `+selectCols,
			name, collectionType, fieldsJSON, rulesJSON))
		res.Collection = c
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// Rename mengganti nama collection, tabelnya, dan relasi yang merujuknya di collection lain.
func (s *Service) Rename(ctx context.Context, idOrName, newName string, dryRun bool) (*Result, error) {
	newName = strings.TrimSpace(newName)
	if err := schema.ValidateCollectionName(newName); err != nil {
		return nil, err
	}
	res := &Result{DryRun: dryRun}
	err := s.schemaTx(ctx, dryRun, res, func(tx pgx.Tx) error {
		c, err := get(ctx, tx, idOrName)
		if err != nil {
			return err
		}
		if c.IsSystem {
			return &ConflictError{Message: "Collection sistem tidak bisa diganti namanya."}
		}
		if c.Name == newName {
			return &schema.ValidationError{Field: "name", Message: "Nama baru sama dengan nama sekarang."}
		}
		taken, err := nameTaken(ctx, tx, newName, c.ID)
		if err != nil {
			return err
		}
		if taken {
			return &schema.ValidationError{Field: "name", Message: fmt.Sprintf("Collection “%s” sudah ada.", newName)}
		}
		oldName := c.Name
		res.SQL = schema.RenameTableSQL(oldName, newName)
		if err := execAll(ctx, tx, res.SQL); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE _collections SET name = $1, updated_at = now() WHERE id = $2`, newName, c.ID); err != nil {
			return err
		}
		// Event realtime yang masih bisa di-replay ikut nama baru.
		if _, err := tx.Exec(ctx, `UPDATE _realtime_outbox SET collection = $1 WHERE collection = $2`, newName, oldName); err != nil {
			return err
		}
		// Sesi/token collection auth menyimpan nama collection.
		if c.Type == schema.TypeAuth {
			for _, table := range []string{"_sessions", "_auth_tokens"} {
				if _, err := tx.Exec(ctx, `UPDATE `+table+` SET collection = $1 WHERE collection = $2`, newName, oldName); err != nil {
					return err
				}
			}
		}
		if err := renameRelations(ctx, tx, oldName, newName); err != nil {
			return err
		}
		// Berkas menyimpan collection tujuannya; ikut nama baru agar tetap ketemu record pemiliknya.
		if hasFileField(c) {
			if err := files.RenameCollection(ctx, tx, oldName, newName); err != nil {
				return err
			}
		}
		res.Collection, err = get(ctx, tx, c.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// renameRelations memperbarui relationTo di metadata collection lain (FK Postgres ikut otomatis).
func renameRelations(ctx context.Context, tx pgx.Tx, oldName, newName string) error {
	all, err := list(ctx, tx)
	if err != nil {
		return err
	}
	for _, other := range all {
		changed := false
		for i := range other.Fields {
			if other.Fields[i].Type == schema.FieldRelation && other.Fields[i].RelationTo == oldName {
				other.Fields[i].RelationTo = newName
				changed = true
			}
		}
		if !changed {
			continue
		}
		fieldsJSON, _ := json.Marshal(other.Fields)
		if _, err := tx.Exec(ctx, `UPDATE _collections SET fields = $1, updated_at = now() WHERE id = $2`, fieldsJSON, other.ID); err != nil {
			return err
		}
	}
	return nil
}

// Delete menghapus collection dan tabelnya. Ditolak bila collection lain masih punya relation ke sini.
func (s *Service) Delete(ctx context.Context, idOrName string, dryRun bool) (*Result, error) {
	res := &Result{DryRun: dryRun}
	err := s.schemaTx(ctx, dryRun, res, func(tx pgx.Tx) error {
		c, err := get(ctx, tx, idOrName)
		if err != nil {
			return err
		}
		if c.IsSystem {
			return &ConflictError{Message: "Collection sistem tidak bisa dihapus."}
		}
		all, err := list(ctx, tx)
		if err != nil {
			return err
		}
		var refs []string
		for _, other := range all {
			if other.ID == c.ID {
				continue
			}
			for _, f := range other.Fields {
				if f.Type == schema.FieldRelation && f.RelationTo == c.Name {
					refs = append(refs, other.Name+"."+f.Name)
				}
			}
		}
		if len(refs) > 0 {
			return &ConflictError{Message: fmt.Sprintf("Masih dirujuk oleh relation %s. Hapus relation itu dulu.", strings.Join(refs, ", "))}
		}
		res.SQL = schema.DropTableSQL(c.Name)
		if err := execAll(ctx, tx, res.SQL); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM _collections WHERE id = $1`, c.ID); err != nil {
			return err
		}
		// Berkas collection ini ditandai pending_delete di transaksi yang sama; isinya dibersihkan job.
		if hasFileField(c) {
			if err := files.ReleaseCollection(ctx, tx, c.Name); err != nil {
				return err
			}
		}
		// Snapshot record dari collection yang dihapus tidak boleh lagi bisa di-replay.
		if _, err := tx.Exec(ctx, `DELETE FROM _realtime_outbox WHERE collection = $1`, c.Name); err != nil {
			return err
		}
		// Sesi & token milik collection auth ini ikut dibersihkan di transaksi yang sama.
		if c.Type == schema.TypeAuth {
			for _, table := range []string{"_sessions", "_auth_tokens"} {
				if _, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE collection = $1`, c.Name); err != nil {
					return err
				}
			}
		}
		res.Collection = c
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}
