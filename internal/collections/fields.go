package collections

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

func saveFields(ctx context.Context, tx pgx.Tx, c *schema.Collection) error {
	fieldsJSON, err := json.Marshal(c.Fields)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE _collections SET fields = $1, updated_at = now() WHERE id = $2`, fieldsJSON, c.ID)
	return err
}

// scrubOutboxField membuang nilai satu field dari semua baris _realtime_outbox collection itu.
// Snapshot outbox ditulis sebelum perubahan skema; tanpa ini nilai field yang kemudian di-hidden
// atau dihapus tetap tersimpan dan ikut terkirim saat replay.
func scrubOutboxField(ctx context.Context, tx pgx.Tx, collection, field string) error {
	_, err := tx.Exec(ctx,
		`UPDATE _realtime_outbox SET data = data - $2::text WHERE collection = $1 AND data ? $2::text`,
		collection, field)
	return err
}

// renameOutboxField mengganti kunci field di snapshot outbox lama agar sama dengan nama barunya.
func renameOutboxField(ctx context.Context, tx pgx.Tx, collection, oldName, newName string) error {
	_, err := tx.Exec(ctx,
		`UPDATE _realtime_outbox SET data = (data - $2::text) || jsonb_build_object($3::text, data -> $2::text)
		 WHERE collection = $1 AND data ? $2::text`,
		collection, oldName, newName)
	return err
}

func editableCollection(ctx context.Context, tx pgx.Tx, idOrName string) (*schema.Collection, error) {
	c, err := get(ctx, tx, idOrName)
	if err != nil {
		return nil, err
	}
	if c.IsSystem {
		return nil, &ConflictError{Message: "Field collection sistem tidak bisa diubah."}
	}
	return c, nil
}

func fieldIndex(c *schema.Collection, name string) int {
	for i, f := range c.Fields {
		if f.Name == name {
			return i
		}
	}
	return -1
}

func countRows(ctx context.Context, tx pgx.Tx, table, where string) (int64, error) {
	var n int64
	q := `SELECT count(*) FROM ` + schema.Ident(table)
	if where != "" {
		q += ` WHERE ` + where
	}
	err := tx.QueryRow(ctx, q).Scan(&n)
	return n, err
}

// checkConvertible menolak ubah tipe bila ada nilai yang gagal dikonversi; tanpa cek ini
// ALTER COLUMN ... TYPE gagal di tengah transaksi dengan error Postgres yang tidak jelas.
func checkConvertible(ctx context.Context, tx pgx.Tx, table string, before, after schema.Field) error {
	q := schema.ConversionFailuresSQL(table, before.Name, before.Type, after.Type)
	if q == "" {
		return nil
	}
	var args []any
	if after.Type == schema.FieldSelect {
		args = append(args, after.Options)
	}
	var n int64
	var samples []string
	if err := tx.QueryRow(ctx, q, args...).Scan(&n, &samples); err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	if before.Type == schema.FieldSelect && after.Type == schema.FieldSelect {
		return &schema.ValidationError{Field: "options", Message: fmt.Sprintf(
			"%d record masih memakai pilihan yang dihapus, mis. %s. Ubah datanya dulu atau pertahankan pilihan itu.", n, quoteList(samples))}
	}
	reason := ""
	if after.Type == schema.FieldSelect {
		reason = " (tidak ada di daftar pilihan)"
	}
	return &schema.ValidationError{Field: "type", Message: fmt.Sprintf(
		"%d record punya nilai yang tidak bisa dikonversi ke %s%s, mis. %s. Perbaiki datanya dulu atau pilih tipe lain.",
		n, after.Type, reason, quoteList(samples))}
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func quoteList(vals []string) string {
	q := make([]string, len(vals))
	for i, v := range vals {
		q[i] = "“" + v + "”"
	}
	return strings.Join(q, ", ")
}

// AddField menambah field (kolom) baru. Field baru disisipkan sebelum created_at.
func (s *Service) AddField(ctx context.Context, idOrName string, f schema.Field, dryRun bool) (*Result, error) {
	f = schema.NormalizeField(f)
	res := &Result{DryRun: dryRun}
	err := s.schemaTx(ctx, dryRun, res, func(tx pgx.Tx) error {
		c, err := editableCollection(ctx, tx, idOrName)
		if err != nil {
			return err
		}
		if err := schema.ValidateField(f, c.Fields, ""); err != nil {
			return err
		}
		if f.Type == schema.FieldRelation {
			target, err := get(ctx, tx, f.RelationTo)
			if err != nil || target.IsSystem {
				return &schema.ValidationError{Field: "relationTo", Message: fmt.Sprintf("Collection tujuan “%s” tidak ditemukan.", f.RelationTo)}
			}
			f.RelationTo = target.Name
		}
		if f.Required && f.Type != schema.FieldBool {
			n, err := countRows(ctx, tx, c.Name, "")
			if err != nil {
				return err
			}
			if n > 0 {
				return &schema.ValidationError{Field: "required", Message: fmt.Sprintf(
					"Collection ini sudah punya %d record. Simpan field sebagai opsional dulu, isi datanya, lalu jadikan wajib.", n)}
			}
		}
		res.SQL = schema.AddColumnSQL(c.Name, f)
		if err := execAll(ctx, tx, res.SQL); err != nil {
			return err
		}
		pos := fieldIndex(c, "created_at")
		if pos < 0 {
			pos = len(c.Fields)
		}
		c.Fields = append(c.Fields[:pos], append([]schema.Field{f}, c.Fields[pos:]...)...)
		if err := saveFields(ctx, tx, c); err != nil {
			return err
		}
		res.Collection = c
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// UpdateField mengubah nama, tipe (hanya konversi aman, lihat schema.TypeConversions), wajib/tidak,
// hidden, dan opsi field. Tujuan relation tetap.
func (s *Service) UpdateField(ctx context.Context, idOrName, fieldName string, f schema.Field, dryRun bool) (*Result, error) {
	res := &Result{DryRun: dryRun}
	err := s.schemaTx(ctx, dryRun, res, func(tx pgx.Tx) error {
		c, err := editableCollection(ctx, tx, idOrName)
		if err != nil {
			return err
		}
		i := fieldIndex(c, fieldName)
		if i < 0 {
			return ErrFieldNotFound
		}
		before := c.Fields[i]
		if before.System {
			return &ConflictError{Message: "Field sistem tidak bisa diubah."}
		}
		if f.Type == "" {
			f.Type = before.Type
		}
		if err := schema.ValidateTypeChange(before, f); err != nil {
			return err
		}
		if f.Type == schema.FieldRelation {
			if f.RelationTo != "" && f.RelationTo != before.RelationTo {
				return &schema.ValidationError{Field: "relationTo", Message: "Collection tujuan relation tidak bisa diubah."}
			}
			f.RelationTo = before.RelationTo
		}
		after := schema.NormalizeField(f)
		if err := schema.ValidateField(after, c.Fields, before.Name); err != nil {
			return err
		}
		if after.Type != before.Type || (after.Type == schema.FieldSelect && !sameStrings(before.Options, after.Options)) {
			if err := checkConvertible(ctx, tx, c.Name, before, after); err != nil {
				return err
			}
		}
		if after.Required && !before.Required && after.Type != schema.FieldBool {
			n, err := countEmpty(ctx, tx, c.Name, before)
			if err != nil {
				return err
			}
			if n > 0 {
				return &schema.ValidationError{Field: "required", Message: fmt.Sprintf(
					"%d record masih kosong di field ini. Isi dulu sebelum menjadikannya wajib.", n)}
			}
		}
		if before.Type == schema.FieldFile && after.Type == schema.FieldFile && before.Multi() != after.Multi() {
			if err := checkFileModeChange(ctx, tx, c.Name, before); err != nil {
				return err
			}
		}
		res.SQL = schema.AlterColumnSQL(c.Name, before, after)
		if err := execAll(ctx, tx, res.SQL); err != nil {
			return err
		}
		c.Fields[i] = after
		if err := saveFields(ctx, tx, c); err != nil {
			return err
		}
		// Event realtime lama yang masih bisa di-replay mengikuti skema terkini: field yang baru
		// di-hidden tidak boleh tersisa nilainya, field yang di-rename ikut nama baru.
		switch {
		case after.Hidden && !before.Hidden:
			if err := scrubOutboxField(ctx, tx, c.Name, before.Name); err != nil {
				return err
			}
		case before.Name != after.Name:
			if err := renameOutboxField(ctx, tx, c.Name, before.Name, after.Name); err != nil {
				return err
			}
		}
		if before.Type == schema.FieldFile && before.Name != after.Name {
			if err := files.RenameField(ctx, tx, c.Name, before.Name, after.Name); err != nil {
				return err
			}
		}
		// Opsi public berlaku untuk berkas yang sudah ada juga, di transaksi yang sama dengan perubahan metadata.
		if after.Type == schema.FieldFile && (before.Type != schema.FieldFile || before.Public != after.Public) {
			if err := files.SetFieldPublic(ctx, tx, c.Name, after.Name, after.Public); err != nil {
				return err
			}
		}
		if before.Name != after.Name {
			if ops := schema.RulesUsingField(c.Rules, before.Name); len(ops) > 0 {
				res.Warnings = append(res.Warnings, fmt.Sprintf("Rule %s masih memakai nama lama “%s”.", strings.Join(ops, ", "), before.Name))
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

// DeleteField menghapus field beserta datanya (tidak bisa dipulihkan).
func (s *Service) DeleteField(ctx context.Context, idOrName, fieldName string, dryRun bool) (*Result, error) {
	res := &Result{DryRun: dryRun}
	err := s.schemaTx(ctx, dryRun, res, func(tx pgx.Tx) error {
		c, err := editableCollection(ctx, tx, idOrName)
		if err != nil {
			return err
		}
		i := fieldIndex(c, fieldName)
		if i < 0 {
			return ErrFieldNotFound
		}
		if c.Fields[i].System {
			return &ConflictError{Message: "Field sistem tidak bisa dihapus."}
		}
		filled, err := countFilled(ctx, tx, c.Name, c.Fields[i])
		if err != nil {
			return err
		}
		res.SQL = schema.DropFieldSQL(c.Name, c.Fields[i])
		if err := execAll(ctx, tx, res.SQL); err != nil {
			return err
		}
		// Berkas field ini ditandai pending_delete di transaksi yang sama dengan DROP COLUMN.
		if c.Fields[i].Type == schema.FieldFile {
			if err := files.ReleaseField(ctx, tx, c.Name, fieldName); err != nil {
				return err
			}
		}
		c.Fields = append(c.Fields[:i], c.Fields[i+1:]...)
		if err := saveFields(ctx, tx, c); err != nil {
			return err
		}
		if err := scrubOutboxField(ctx, tx, c.Name, fieldName); err != nil {
			return err
		}
		if filled > 0 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("Nilai field ini di %d record hilang dan tidak bisa dipulihkan.", filled))
		}
		if ops := schema.RulesUsingField(c.Rules, fieldName); len(ops) > 0 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("Rule %s masih memakai field ini dan perlu diperbarui.", strings.Join(ops, ", ")))
		}
		res.Collection = c
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// hasFileField melaporkan apakah collection punya field bertipe file.
func hasFileField(c *schema.Collection) bool {
	for _, f := range c.Fields {
		if f.Type == schema.FieldFile {
			return true
		}
	}
	return false
}

// countFilled menghitung record yang field-nya berisi nilai; field berkas banyak dihitung dari _record_files.
func countFilled(ctx context.Context, tx pgx.Tx, table string, f schema.Field) (int64, error) {
	if f.HasColumn() {
		return countRows(ctx, tx, table, schema.Ident(f.Name)+" IS NOT NULL")
	}
	var n int64
	err := tx.QueryRow(ctx, `SELECT count(DISTINCT record_id) FROM _record_files WHERE collection = $1 AND field = $2`, table, f.Name).Scan(&n)
	return n, err
}

// countEmpty menghitung record yang field-nya masih kosong.
func countEmpty(ctx context.Context, tx pgx.Tx, table string, f schema.Field) (int64, error) {
	if f.HasColumn() {
		return countRows(ctx, tx, table, schema.Ident(f.Name)+" IS NULL")
	}
	var n int64
	err := tx.QueryRow(ctx, `SELECT count(*) FROM `+schema.Ident(table)+` t WHERE NOT EXISTS (
		SELECT 1 FROM _record_files rf WHERE rf.collection = $1 AND rf.field = $2 AND rf.record_id = t.id)`, table, f.Name).Scan(&n)
	return n, err
}

// checkFileModeChange menolak perpindahan satu berkas ↔ banyak berkas (maxFiles 1 ↔ >1) bila sudah ada
// record yang berisi berkas di field itu: lokasi nilainya berbeda (kolom vs _record_files) dan konversi
// data di luar lingkup. Tanpa data, perpindahan hanya menambah atau membuang kolom kosong.
func checkFileModeChange(ctx context.Context, tx pgx.Tx, table string, before schema.Field) error {
	n, err := countFilled(ctx, tx, table, before)
	if err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	return &schema.ValidationError{Field: "maxFiles", Message: fmt.Sprintf(
		"%d record sudah punya berkas di field ini. Mengubah maxFiles antara 1 dan lebih dari 1 tidak mengonversi data; "+
			"kosongkan field itu dulu atau buat field baru.", n)}
}
