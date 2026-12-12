package files

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Fungsi di file ini dipanggil layanan collection di transaksi yang sama dengan perubahan skema, sehingga
// penandaan berkas tidak pernah tertinggal dari perubahan yang menyebabkannya (PRD 2.4).

// ReleaseField menandai semua berkas sebuah field file sebagai pending_delete dan membuang daftar
// _record_files-nya. Dipakai saat field dihapus: nilai di kolomnya hilang bersama kolom.
func ReleaseField(ctx context.Context, tx pgx.Tx, collection, field string) error {
	if _, err := tx.Exec(ctx, `UPDATE _files SET status = 'pending_delete', delete_requested_at = now()
		WHERE target_collection = $1 AND target_field = $2 AND status IN ('pending', 'attached')`, collection, field); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM _record_files WHERE collection = $1 AND field = $2`, collection, field)
	return err
}

// ReleaseCollection seperti ReleaseField untuk semua field sebuah collection yang dihapus.
func ReleaseCollection(ctx context.Context, tx pgx.Tx, collection string) error {
	if _, err := tx.Exec(ctx, `UPDATE _files SET status = 'pending_delete', delete_requested_at = now()
		WHERE target_collection = $1 AND status IN ('pending', 'attached')`, collection); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM _record_files WHERE collection = $1`, collection)
	return err
}

// RenameCollection memindahkan tujuan semua berkas ke nama collection baru. Tanpa ini berkas yang
// sudah terpasang tidak lagi ketemu record pemiliknya dan berkas pending tidak bisa dipasang.
func RenameCollection(ctx context.Context, tx pgx.Tx, oldName, newName string) error {
	if _, err := tx.Exec(ctx, `UPDATE _files SET target_collection = $2 WHERE target_collection = $1`, oldName, newName); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE _record_files SET collection = $2 WHERE collection = $1`, oldName, newName)
	return err
}

// RenameField memindahkan tujuan berkas sebuah field ke nama field baru.
func RenameField(ctx context.Context, tx pgx.Tx, collection, oldName, newName string) error {
	if _, err := tx.Exec(ctx, `UPDATE _files SET target_field = $3 WHERE target_collection = $1 AND target_field = $2`, collection, oldName, newName); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE _record_files SET field = $3 WHERE collection = $1 AND field = $2`, collection, oldName, newName)
	return err
}

// Discard menandai satu berkas sebagai pending_delete bila statusnya masih salah satu dari from
// (mis. pending untuk berkas yang belum dipasang, atau attached untuk berkas yang kehilangan record
// pemiliknya). Isinya dihapus pembersih setelah COMMIT. ok=false bila statusnya sudah berubah.
func (s *Service) Discard(ctx context.Context, id string, from ...string) (ok bool, err error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE _files SET status = 'pending_delete', delete_requested_at = now()
		WHERE id = $1::uuid AND status = ANY($2)`, id, from)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// SetFieldPublic menyamakan bendera is_public semua berkas sebuah field dengan opsi public field itu
// (berkas pending ikut, supaya berkas yang baru dipasang langsung benar). Berkas yang sudah dihapus
// dibiarkan. Idempoten; dipanggil di transaksi yang sama dengan perubahan metadata field.
func SetFieldPublic(ctx context.Context, tx pgx.Tx, collection, field string, public bool) error {
	_, err := tx.Exec(ctx, `UPDATE _files SET is_public = $3
		WHERE target_collection = $1 AND target_field = $2 AND status IN ('pending', 'attached') AND is_public <> $3`,
		collection, field, public)
	return err
}
