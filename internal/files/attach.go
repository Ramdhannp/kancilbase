package files

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Kode LinkError.
const (
	LinkInvalidID       = "invalid_id"
	LinkDuplicate       = "duplicate"
	LinkTooMany         = "too_many"
	LinkNotFound        = "not_found"
	LinkAlreadyAttached = "already_attached"
	LinkTargetMismatch  = "target_mismatch"
	LinkExpired         = "expired"
)

// LinkError: berkas tidak boleh dipasang ke record. Message aman ditampilkan ke klien dan sengaja
// tidak membedakan "berkas milik orang lain" dari "tidak ada", supaya id tidak bisa ditebak.
type LinkError struct {
	Code    string
	Message string
	FileID  string
}

func (e *LinkError) Error() string { return e.Message }

func linkErr(code, id, format string, a ...any) *LinkError {
	return &LinkError{Code: code, FileID: id, Message: fmt.Sprintf(format, a...)}
}

// Link menjelaskan satu field berkas pada satu record.
type Link struct {
	Collection string
	Field      string
	RecordID   string
	// Max jumlah berkas maksimum field ini (maxFiles). 1 (atau kurang) = id berkas disimpan di
	// kolom record dan _record_files tidak dipakai; lebih dari 1 = daftar di _record_files.
	Max int
	// Actor pemilik request; hanya pengunggah yang boleh memasang berkasnya, kecuali superuser.
	Actor Uploader
}

func (l Link) multi() bool { return l.Max > 1 }

type actorKey struct{}

// WithActor menyimpan pelaku request di context agar layanan record bisa memeriksa kepemilikan
// berkas tanpa bergantung pada lapisan HTTP.
func WithActor(ctx context.Context, a Uploader) context.Context {
	return context.WithValue(ctx, actorKey{}, a)
}

// ActorFrom membaca pelaku dari context (kosong = tidak dikenal: tak ada berkas yang boleh dipasang).
func ActorFrom(ctx context.Context) Uploader {
	a, _ := ctx.Value(actorKey{}).(Uploader)
	return a
}

// ParseID merapikan id berkas dari klien (huruf kecil) dan menolak yang bukan UUID.
func ParseID(s string) (string, bool) {
	if len(s) != 36 {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return "", false
			}
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return "", false
		}
	}
	return strings.ToLower(s), true
}

// Current membaca daftar berkas sebuah record untuk field dengan maxFiles > 1, berurutan.
func Current(ctx context.Context, tx pgx.Tx, l Link) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT file_id::text FROM _record_files
		WHERE collection = $1 AND record_id = $2::uuid AND field = $3 ORDER BY position`,
		l.Collection, l.RecordID, l.Field)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Sync menyelaraskan berkas sebuah field dari daftar lama ke daftar baru, di transaksi tx milik
// pemanggil (sama dengan transaksi INSERT/UPDATE record, jadi gagal di sini membatalkan record):
//   - berkas baru harus pending, milik pelaku (superuser dikecualikan, tercatat di _logs), memang
//     diunggah untuk collection/field ini, dan belum kedaluwarsa → menjadi attached;
//   - berkas yang hilang dari daftar → pending_delete (isinya dibersihkan job setelah COMMIT);
//   - berkas yang tetap ada tidak disentuh.
//
// old hanya dipakai untuk maxFiles = 1 (nilai kolom lama); untuk daftar, old dibaca dari _record_files.
func (s *Service) Sync(ctx context.Context, tx pgx.Tx, l Link, old, next []string) error {
	max := l.Max
	if max < 1 {
		max = 1
	}
	seen := map[string]bool{}
	norm := make([]string, 0, len(next))
	for _, raw := range next {
		id, ok := ParseID(raw)
		if !ok {
			return linkErr(LinkInvalidID, raw, "Id berkas tidak valid.")
		}
		if seen[id] {
			return linkErr(LinkDuplicate, id, "Berkas yang sama diisi lebih dari sekali.")
		}
		seen[id] = true
		norm = append(norm, id)
	}
	if len(norm) > max {
		return linkErr(LinkTooMany, "", "Maksimal %d berkas.", max)
	}

	if l.multi() {
		cur, err := Current(ctx, tx, l)
		if err != nil {
			return err
		}
		old = cur
	}
	had := map[string]bool{}
	for _, raw := range old {
		if id, ok := ParseID(raw); ok {
			had[id] = true
		}
	}
	var added, removed []string
	for _, id := range norm {
		if !had[id] {
			added = append(added, id)
		}
	}
	for id := range had {
		if !seen[id] {
			removed = append(removed, id)
		}
	}

	if len(added) > 0 {
		if err := s.claim(ctx, tx, l, added); err != nil {
			return err
		}
	}
	if len(removed) > 0 {
		if err := release(ctx, tx, removed); err != nil {
			return err
		}
	}
	if l.multi() {
		if _, err := tx.Exec(ctx, `DELETE FROM _record_files WHERE collection = $1 AND record_id = $2::uuid AND field = $3`,
			l.Collection, l.RecordID, l.Field); err != nil {
			return err
		}
		if len(norm) > 0 {
			if _, err := tx.Exec(ctx, `INSERT INTO _record_files (collection, record_id, field, file_id, position)
				SELECT $1, $2::uuid, $3, f.id, f.ord - 1 FROM unnest($4::uuid[]) WITH ORDINALITY AS f(id, ord)`,
				l.Collection, l.RecordID, l.Field, norm); err != nil {
				return err
			}
		}
	}
	return nil
}

// claim mengunci dan memeriksa berkas baru, lalu menandainya attached. Id diurutkan sebelum
// dikunci supaya dua transaksi yang berebut berkas yang sama tidak saling menunggu (deadlock).
func (s *Service) claim(ctx context.Context, tx pgx.Tx, l Link, ids []string) error {
	rows, err := tx.Query(ctx, `SELECT id::text, status, target_collection, target_field,
			uploaded_by_collection, uploaded_by_id::text,
			created_at < now() - make_interval(secs => $2) AS expired
		FROM _files WHERE id = ANY($1::uuid[]) ORDER BY id FOR UPDATE`, ids, s.ttl().Seconds())
	if err != nil {
		return err
	}
	type row struct {
		status                    string
		tColl, tField, uColl, uID *string
		expired                   bool
	}
	found := map[string]row{}
	for rows.Next() {
		var id string
		var r row
		if err := rows.Scan(&id, &r.status, &r.tColl, &r.tField, &r.uColl, &r.uID, &r.expired); err != nil {
			rows.Close()
			return err
		}
		found[id] = r
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	var overridden []string
	for _, id := range ids {
		r, ok := found[id]
		if !ok {
			return linkErr(LinkNotFound, id, "Berkas tidak ditemukan.")
		}
		if !l.Actor.Superuser {
			if l.Actor.ID == "" || r.uID == nil || *r.uID != strings.ToLower(l.Actor.ID) || deref(r.uColl) != l.Actor.Collection {
				return linkErr(LinkNotFound, id, "Berkas tidak ditemukan.")
			}
		} else if r.uID != nil && *r.uID != strings.ToLower(l.Actor.ID) {
			// Hanya berkas yang punya pemilik lain yang dicatat; berkas tanpa pemilik bukan milik siapa-siapa.
			overridden = append(overridden, id)
		}
		switch r.status {
		case StatusPending:
		case StatusAttached:
			return linkErr(LinkAlreadyAttached, id, "Berkas ini sudah dipasang di tempat lain. Unggah berkas baru.")
		default:
			return linkErr(LinkNotFound, id, "Berkas tidak ditemukan.")
		}
		if deref(r.tColl) != l.Collection || deref(r.tField) != l.Field {
			return linkErr(LinkTargetMismatch, id, "Berkas ini diunggah untuk field lain.")
		}
		if r.expired {
			return linkErr(LinkExpired, id, "Berkas sudah kedaluwarsa. Unggah ulang.")
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE _files SET status = 'attached', attached_at = now() WHERE id = ANY($1::uuid[])`, ids); err != nil {
		return err
	}
	for _, id := range overridden {
		if err := logOverride(ctx, tx, l, id); err != nil {
			return err
		}
	}
	return nil
}

// logOverride mencatat superuser yang memasang berkas milik orang lain (PRD 2.4: dikecualikan, tapi tercatat).
func logOverride(ctx context.Context, tx pgx.Tx, l Link, fileID string) error {
	data, _ := json.Marshal(map[string]any{"kind": "file", "action": "file.attach_override", "fileId": fileID, "field": l.Field})
	var actorID any
	if l.Actor.ID != "" {
		actorID = l.Actor.ID
	}
	_, err := tx.Exec(ctx, `INSERT INTO _logs (level, message, collection, record_id, actor_collection, actor_id, data)
		VALUES ('info', 'file.attach_override', $1, $2::uuid, NULLIF($3, ''), $4::uuid, $5)`,
		l.Collection, l.RecordID, l.Actor.Collection, actorID, data)
	return err
}

// release menandai berkas attached menjadi pending_delete; isinya dibersihkan job setelah COMMIT
// (PRD 2.4: penandaan di transaksi yang sama dengan perubahan record).
func release(ctx context.Context, tx pgx.Tx, ids []string) error {
	_, err := tx.Exec(ctx, `UPDATE _files SET status = 'pending_delete', delete_requested_at = now()
		WHERE id = ANY($1::uuid[]) AND status = 'attached'`, ids)
	return err
}

// ReleaseRecord melepas semua berkas sebuah record yang akan dihapus: baris _record_files
// dihapus, lalu berkasnya (ditambah nilai kolom tunggal columnIDs) ditandai pending_delete.
// Dipanggil di transaksi yang sama dengan DELETE record.
func (s *Service) ReleaseRecord(ctx context.Context, tx pgx.Tx, collection, recordID string, columnIDs []string) error {
	rows, err := tx.Query(ctx, `DELETE FROM _record_files WHERE collection = $1 AND record_id = $2::uuid RETURNING file_id::text`,
		collection, recordID)
	if err != nil {
		return err
	}
	ids := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, raw := range columnIDs {
		if id, ok := ParseID(raw); ok {
			ids[id] = true
		}
	}
	if len(ids) == 0 {
		return nil
	}
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	return release(ctx, tx, list)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
