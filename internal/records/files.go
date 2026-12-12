package records

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// fileFields adalah field bertipe file pada collection.
func fileFields(c *schema.Collection) []schema.Field {
	var out []schema.Field
	for _, f := range c.Fields {
		if f.Type == schema.FieldFile {
			out = append(out, f)
		}
	}
	return out
}

// fileLink menyusun Link satu field file untuk record id oleh pelaku di ctx.
func fileLink(ctx context.Context, c *schema.Collection, f schema.Field, id string) files.Link {
	return files.Link{Collection: c.Name, Field: f.Name, RecordID: id, Max: f.FileLimit(), Actor: files.ActorFrom(ctx)}
}

// checkFilesEnabled menolak nilai field file bila layanan berkas tidak aktif: tanpa layanan itu
// berkas tidak bisa diperiksa kepemilikannya, jadi id yang diisi klien tidak boleh diterima begitu saja.
func (s *Service) checkFilesEnabled(c *schema.Collection, values map[string]any) FieldErrors {
	if s.Files != nil {
		return nil
	}
	var errs FieldErrors
	for _, f := range fileFields(c) {
		if v, ok := values[f.Name]; ok && v != nil && !emptyList(v) {
			if errs == nil {
				errs = FieldErrors{}
			}
			errs[f.Name] = "Penyimpanan berkas belum diaktifkan."
		}
	}
	return errs
}

// linkError mengubah kegagalan pemasangan berkas menjadi kesalahan validasi field (HTTP 400).
func linkError(field string, err error) error {
	var le *files.LinkError
	if errors.As(err, &le) {
		return FieldErrors{field: le.Message}
	}
	return err
}

// emptyList: nilai field berkas banyak yang kosong ([]) tidak butuh layanan berkas.
func emptyList(v any) bool {
	list, ok := v.([]string)
	return ok && len(list) == 0
}

func asID(v any) string {
	s, _ := v.(string)
	return s
}

func ids(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

// attachNew memasang berkas pada record yang baru di-INSERT (id record = id).
func (s *Service) attachNew(ctx context.Context, tx pgx.Tx, c *schema.Collection, id string, values map[string]any) error {
	if s.Files == nil {
		if errs := s.checkFilesEnabled(c, values); errs != nil {
			return errs
		}
		return nil
	}
	for _, f := range fileFields(c) {
		if f.Multi() {
			list, _ := values[f.Name].([]string)
			if len(list) == 0 {
				continue
			}
			if err := s.Files.Sync(ctx, tx, fileLink(ctx, c, f, id), nil, list); err != nil {
				return linkError(f.Name, err)
			}
			continue
		}
		next := asID(values[f.Name])
		if next == "" {
			continue
		}
		if err := s.Files.Sync(ctx, tx, fileLink(ctx, c, f, id), nil, ids(next)); err != nil {
			return linkError(f.Name, err)
		}
	}
	return nil
}

// fileColumns membaca nilai kolom file sebuah record (mengunci barisnya sampai COMMIT supaya
// dua update serentak tidak sama-sama menganggap berkas lama masih terpasang).
func fileColumns(ctx context.Context, tx pgx.Tx, c *schema.Collection, id string, only map[string]any) (map[string]string, error) {
	var cols []schema.Field
	for _, f := range fileFields(c) {
		if f.Multi() {
			continue // daftarnya dibaca files.Sync dari _record_files
		}
		if only != nil {
			if _, ok := only[f.Name]; !ok {
				continue
			}
		}
		cols = append(cols, f)
	}
	if len(cols) == 0 {
		return nil, nil
	}
	sel := ""
	for i, f := range cols {
		if i > 0 {
			sel += ", "
		}
		sel += `COALESCE(` + schema.Ident(f.Name) + `::text, '')`
	}
	vals := make([]string, len(cols))
	dest := make([]any, len(cols))
	for i := range vals {
		dest[i] = &vals[i]
	}
	err := tx.QueryRow(ctx, `SELECT `+sel+` FROM `+schema.Ident(c.Name)+` WHERE id = $1 FOR UPDATE`, id).Scan(dest...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil // UPDATE/DELETE sesudahnya menjawab ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(cols))
	for i, f := range cols {
		out[f.Name] = vals[i]
	}
	return out, nil
}

// syncUpdated menyelaraskan berkas setelah UPDATE: old = nilai kolom sebelum update.
func (s *Service) syncUpdated(ctx context.Context, tx pgx.Tx, c *schema.Collection, id string, values map[string]any, old map[string]string) error {
	if s.Files == nil {
		if errs := s.checkFilesEnabled(c, values); errs != nil {
			return errs
		}
		return nil
	}
	for _, f := range fileFields(c) {
		v, ok := values[f.Name]
		if !ok {
			continue
		}
		if f.Multi() {
			// Daftar lama dibaca Sync dari _record_files; baris record sudah dikunci oleh UPDATE.
			list, _ := v.([]string)
			if err := s.Files.Sync(ctx, tx, fileLink(ctx, c, f, id), nil, list); err != nil {
				return linkError(f.Name, err)
			}
			continue
		}
		if err := s.Files.Sync(ctx, tx, fileLink(ctx, c, f, id), ids(old[f.Name]), ids(asID(v))); err != nil {
			return linkError(f.Name, err)
		}
	}
	return nil
}

// releaseDeleted menandai berkas record yang dihapus sebagai pending_delete.
func (s *Service) releaseDeleted(ctx context.Context, tx pgx.Tx, c *schema.Collection, id string, old map[string]string) error {
	if s.Files == nil {
		return nil
	}
	var col []string
	for _, v := range old {
		if v != "" {
			col = append(col, v)
		}
	}
	return s.Files.ReleaseRecord(ctx, tx, c.Name, id, col)
}
