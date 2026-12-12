package files

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/storage"
)

// ErrNotFound: tidak ada berkas dengan id itu.
var ErrNotFound = errors.New("files: berkas tidak ditemukan")

const (
	// DefaultSignedTTL umur token URL berkas bila Service.SignedTTL kosong.
	DefaultSignedTTL = 5 * time.Minute
	// MaxSignedTTL batas atas umur token, berapa pun pengaturannya.
	MaxSignedTTL = time.Hour
)

// SignedURLTTL umur token URL berkas yang dibuat sekarang.
func (s *Service) SignedURLTTL() time.Duration {
	switch {
	case s.SignedTTL <= 0:
		return DefaultSignedTTL
	case s.SignedTTL > MaxSignedTTL:
		return MaxSignedTTL
	}
	return s.SignedTTL
}

// Lookup membaca metadata satu berkas (status apa pun). ErrNotFound bila tidak ada.
func (s *Service) Lookup(ctx context.Context, id string) (*File, error) {
	id, ok := ParseID(id)
	if !ok {
		return nil, ErrNotFound
	}
	f := &File{}
	var tColl, tField, uColl, uID, sha, key *string
	err := s.Pool.QueryRow(ctx, `SELECT id::text, original_name, stored_name, mime_type, size_bytes, checksum_sha256, status,
			target_collection, target_field, is_public, created_at, attached_at, storage_driver, storage_key,
			uploaded_by_collection, uploaded_by_id::text
		FROM _files WHERE id = $1::uuid`, id).
		Scan(&f.ID, &f.Name, &f.StoredName, &f.MimeType, &f.Size, &sha, &f.Status, &tColl, &tField, &f.Public,
			&f.CreatedAt, &f.AttachedAt, &f.Driver, &key, &uColl, &uID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	f.SHA256, f.Collection, f.Field = deref(sha), deref(tColl), deref(tField)
	f.StorageKey, f.UploadedByCollection, f.UploadedByID = deref(key), deref(uColl), deref(uID)
	return f, nil
}

// Owner mencari record yang memasang berkas: dari daftar _record_files, atau dari kolom field
// tujuannya. ok=false bila tidak ada (berkas pending, atau collection/field sudah dihapus).
func (s *Service) Owner(ctx context.Context, f *File) (collection, recordID string, ok bool, err error) {
	err = s.Pool.QueryRow(ctx, `SELECT collection, record_id::text FROM _record_files WHERE file_id = $1::uuid LIMIT 1`, f.ID).
		Scan(&collection, &recordID)
	if err == nil {
		return collection, recordID, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, err
	}
	if f.Collection == "" || f.Field == "" {
		return "", "", false, nil
	}
	err = s.Pool.QueryRow(ctx, `SELECT id::text FROM `+schema.Ident(f.Collection)+` WHERE `+schema.Ident(f.Field)+`::text = $1 LIMIT 1`, f.ID).Scan(&recordID)
	var pgErr *pgconn.PgError
	switch {
	case err == nil:
		return f.Collection, recordID, true, nil
	case errors.Is(err, pgx.ErrNoRows):
		return "", "", false, nil
	case errors.As(err, &pgErr) && (pgErr.Code == "42P01" || pgErr.Code == "42703"): // tabel/kolom sudah tidak ada
		return "", "", false, nil
	}
	return "", "", false, err
}

func object(f *File) storage.Object {
	return storage.Object{ID: f.ID, Key: f.StorageKey, Size: f.Size}
}

// Driver driver tempat isi berkas tersimpan (yang tercatat di baris, bukan driver bawaan sekarang).
func (s *Service) Driver(ctx context.Context, f *File) (storage.Driver, error) {
	v, err := s.view(ctx)
	if err != nil {
		return nil, err
	}
	return v.Manager.For(f.Driver)
}

// Open membuka isi berkas untuk dibaca.
func (s *Service) Open(ctx context.Context, f *File) (storage.ReadSeekCloser, error) {
	d, err := s.Driver(ctx, f)
	if err != nil {
		return nil, err
	}
	return d.Open(ctx, object(f))
}

// Presign membuat URL langsung ke penyimpanan bila drivernya mendukung (S3). ok=false bila tidak
// ada Presigner. Pemanggil wajib sudah memeriksa akses.
func (s *Service) Presign(ctx context.Context, f *File, opts storage.PresignOptions) (url string, ok bool, err error) {
	d, err := s.Driver(ctx, f)
	if err != nil {
		return "", false, err
	}
	p, isPresigner := d.(storage.Presigner)
	if !isPresigner {
		return "", false, nil
	}
	url, err = p.PresignGet(ctx, object(f), opts)
	return url, err == nil, err
}
