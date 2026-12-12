// Package files mengelola siklus hidup berkas yang diunggah: validasi jenis dan ukuran, kuota
// berkas pending per pengguna, pencatatan metadata di _files, dan penulisan isi lewat driver
// penyimpanan (internal/storage).
//
// Alur upload: baca kepala berkas → deteksi MIME dari magic bytes → cek whitelist field → catat baris
// _files berstatus pending (kuota dicek atomik di transaksi yang sama) → alirkan isi ke driver dengan
// batas ukuran → perbarui ukuran dan checksum. Gagal di langkah mana pun menghapus baris dan isi
// yang sudah tertulis.
package files

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/gabriel-vasile/mimetype"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/storage"
)

// Status berkas (_files.status).
const (
	StatusPending       = "pending"
	StatusAttached      = "attached"
	StatusPendingDelete = "pending_delete"
	StatusDeleted       = "deleted"
)

const (
	// DefaultPendingQuota jumlah maksimum berkas pending (diunggah, belum dipasang) per pengguna.
	DefaultPendingQuota = 10
	// DefaultPendingTTL umur berkas pending sebelum dianggap yatim (files.orphan_ttl_hours = 24).
	DefaultPendingTTL = 24 * time.Hour
	// HeadSize jumlah byte awal yang dibaca untuk mendeteksi jenis berkas.
	HeadSize = 3072
	// MaxNameLen panjang maksimum nama asli (cocok dengan constraint _files).
	MaxNameLen = 255
)

var (
	// ErrEmpty: berkas tidak berisi apa pun.
	ErrEmpty = errors.New("files: berkas kosong")
	// ErrNotConfigured: Service tanpa penyimpanan.
	ErrNotConfigured = errors.New("files: penyimpanan berkas belum diatur")
)

// MimeError: jenis hasil deteksi tidak ada di daftar yang diizinkan field.
type MimeError struct {
	Detected string
	Allowed  []string
}

func (e *MimeError) Error() string {
	return fmt.Sprintf("Jenis berkas %s tidak diizinkan di field ini (boleh: %s).", e.Detected, strings.Join(e.Allowed, ", "))
}

// QuotaError: pengguna sudah punya terlalu banyak berkas pending.
type QuotaError struct{ Limit, Pending int }

func (e *QuotaError) Error() string {
	return fmt.Sprintf("Terlalu banyak berkas yang belum dipasang (%d dari maksimal %d). Pasang atau hapus sebagiannya dulu.", e.Pending, e.Limit)
}

// Uploader adalah identitas pengunggah.
type Uploader struct {
	// Collection dan ID mengidentifikasi record pengunggah; kosong bila tidak diketahui.
	Collection string
	ID         string
	// Superuser tidak terkena kuota pending.
	Superuser bool
}

// File adalah satu baris _files yang dikembalikan ke pemanggil.
type File struct {
	ID                   string     `json:"id"`
	Name                 string     `json:"name"`
	MimeType             string     `json:"mimeType"`
	Size                 int64      `json:"size"`
	SHA256               string     `json:"sha256,omitempty"`
	Status               string     `json:"status"`
	Collection           string     `json:"collection"`
	Field                string     `json:"field"`
	Public               bool       `json:"public"`
	CreatedAt            time.Time  `json:"createdAt"`
	Driver               string     `json:"-"`
	StorageKey           string     `json:"-"`
	AttachedAt           *time.Time `json:"-"`
	StoredName           string     `json:"-"`
	UploadedByCollection string     `json:"-"`
	UploadedByID         string     `json:"-"`
}

// Service menulis berkas ke driver dan mencatat metadatanya.
type Service struct {
	Pool    *pgxpool.Pool
	Storage *storage.Manager
	// Runtime bila diisi, menggantikan Storage: driver dibangun dari _settings dan berubah tanpa restart.
	Runtime *Runtime
	// PendingQuota 0 = DefaultPendingQuota; negatif = tanpa kuota.
	PendingQuota int
	// PendingTTL 0 = DefaultPendingTTL. Berkas pending yang lebih tua tidak dihitung ke kuota
	// (menunggu dibersihkan job), supaya keterlambatan job tidak mengunci pengguna.
	PendingTTL time.Duration
	// Signer membuat dan memeriksa token URL berkas (nil = diturunkan dari secret JWT oleh lapisan API).
	Signer *Signer
	// SignedTTL umur token URL berkas (0 = DefaultSignedTTL, maksimum MaxSignedTTL).
	SignedTTL time.Duration

	// ttlOverride TTL pending dari _settings (files.orphan_ttl_hours); 0 = pakai PendingTTL.
	ttlOverride atomic.Int64
}

// UploadParams adalah tujuan dan batas satu upload.
type UploadParams struct {
	Collection string
	Field      string
	Uploader   Uploader
	// OriginalName nama dari klien (disanitasi; tidak pernah menjadi path).
	OriginalName string
	// AllowedMime whitelist field (kosong = semua jenis). Mendukung "image/*" dan "*/*".
	AllowedMime []string
	// MaxBytes batas ukuran field (> 0).
	MaxBytes int64
	Public   bool
}

func (s *Service) quota() int {
	if s.PendingQuota == 0 {
		return DefaultPendingQuota
	}
	return s.PendingQuota
}

func (s *Service) ttl() time.Duration {
	if n := s.ttlOverride.Load(); n > 0 {
		return time.Duration(n) // files.orphan_ttl_hours dari _settings
	}
	if s.PendingTTL <= 0 {
		return DefaultPendingTTL
	}
	return s.PendingTTL
}

// DetectMime mendeteksi jenis dari isi (magic bytes), tanpa parameter seperti charset.
// Header Content-Type dari klien tidak dipakai.
func DetectMime(head []byte) string {
	m := mimetype.Detect(head).String()
	if mt, _, err := mime.ParseMediaType(m); err == nil {
		m = mt
	}
	return strings.ToLower(m)
}

// extensionFor memberi ekstensi dari jenis hasil deteksi (bukan dari nama kiriman klien).
func extensionFor(head []byte) string {
	ext := mimetype.Detect(head).Extension()
	if len(ext) < 2 || len(ext) > 12 {
		return ""
	}
	for _, r := range ext[1:] {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return ""
		}
	}
	return ext
}

// MimeAllowed memeriksa jenis terhadap whitelist: sama persis, "tipe/*", atau "*/*" (tanpa
// membedakan huruf besar/kecil). Whitelist kosong mengizinkan semuanya. Kecocokan sengaja
// tidak mengikuti hierarki (mis. text/html bukan bagian dari text/plain).
func MimeAllowed(allowed []string, detected string) bool {
	if len(allowed) == 0 {
		return true
	}
	detected = strings.ToLower(detected)
	typ, _, _ := strings.Cut(detected, "/")
	for _, a := range allowed {
		a = strings.ToLower(strings.TrimSpace(a))
		switch {
		case a == detected, a == "*/*":
			return true
		case strings.HasSuffix(a, "/*") && strings.TrimSuffix(a, "/*") == typ:
			return true
		}
	}
	return false
}

// SanitizeName merapikan nama berkas dari klien: hanya nama dasar (tanpa folder), tanpa karakter
// kontrol, maksimal MaxNameLen byte (ekstensi dipertahankan). Kosong menjadi "berkas".
func SanitizeName(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return -1
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	if name == "" {
		return "berkas"
	}
	if len(name) <= MaxNameLen {
		return name
	}
	ext := ""
	if i := strings.LastIndex(name, "."); i > 0 && len(name)-i <= 16 {
		ext = name[i:]
		name = name[:i]
	}
	cut := MaxNameLen - len(ext)
	for cut > 0 && !utf8.RuneStart(name[cut]) {
		cut--
	}
	return name[:cut] + ext
}

// newStoredName membuat nama acak 32 heks + ekstensi dari jenis hasil deteksi.
func newStoredName(ext string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]) + ext, nil
}

// keyFor menyebar berkas ke subfolder dua karakter agar folder tidak membesar tanpa batas.
func keyFor(stored string) string { return stored[:2] + "/" + stored }

// Upload memvalidasi dan menyimpan satu berkas. body adalah isi berkas (bukan seluruh request).
// Hasil sukses berstatus pending; penautan ke record dilakukan saat record dibuat/diubah.
func (s *Service) Upload(ctx context.Context, p UploadParams, body io.Reader) (*File, error) {
	if s.Pool == nil {
		return nil, ErrNotConfigured
	}
	v, err := s.view(ctx)
	if err != nil {
		return nil, err
	}
	if v.Default == nil {
		return nil, v.DefaultErr
	}
	head := make([]byte, HeadSize)
	n, err := io.ReadFull(body, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, err
	}
	head = head[:n]
	if n == 0 {
		return nil, ErrEmpty
	}
	detected := DetectMime(head)
	if !MimeAllowed(p.AllowedMime, detected) {
		return nil, &MimeError{Detected: detected, Allowed: p.AllowedMime}
	}
	stored, err := newStoredName(extensionFor(head))
	if err != nil {
		return nil, err
	}
	driver := v.Default
	var key any
	if driver.Name() != storage.DriverPostgres {
		key = keyFor(stored)
	}
	f := &File{
		Name: SanitizeName(p.OriginalName), MimeType: detected, Status: StatusPending,
		Collection: p.Collection, Field: p.Field, Public: p.Public, Driver: driver.Name(), StoredName: stored,
		UploadedByCollection: p.Uploader.Collection, UploadedByID: p.Uploader.ID,
	}
	if err := s.reserve(ctx, f, key, p.Uploader); err != nil {
		return nil, err
	}

	obj := storage.Object{ID: f.ID}
	if k, ok := key.(string); ok {
		obj.Key = k
	}
	res, err := driver.Put(ctx, obj, io.MultiReader(bytes.NewReader(head), body), storage.PutOptions{MaxBytes: p.MaxBytes, ContentType: detected})
	if err == nil {
		_, err = s.Pool.Exec(ctx, `UPDATE _files SET size_bytes = $2, checksum_sha256 = $3 WHERE id = $1`, f.ID, res.Size, res.SHA256)
	}
	if err != nil {
		s.abort(f, driver, obj)
		return nil, err
	}
	f.Size, f.SHA256 = res.Size, res.SHA256
	return f, nil
}

// reserve mencatat baris pending setelah memeriksa kuota. Kunci advisory per pengunggah membuat
// "hitung lalu sisipkan" atomik, sehingga upload serentak tidak bisa melewati kuota. Baris sudah
// ada (committed) sebelum isi ditulis: driver Postgres butuh baris _files untuk foreign key-nya.
func (s *Service) reserve(ctx context.Context, f *File, key any, up Uploader) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var uColl, uID any
	if up.ID != "" {
		uColl, uID = up.Collection, up.ID
		limit := s.quota()
		if limit > 0 && !up.Superuser {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "kancil_files_quota:"+up.Collection+":"+up.ID); err != nil {
				return err
			}
			var pending int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM _files
				WHERE status = 'pending' AND uploaded_by_collection = $1 AND uploaded_by_id = $2 AND created_at > now() - $3::interval`,
				up.Collection, up.ID, fmt.Sprintf("%d seconds", int64(s.ttl().Seconds()))).Scan(&pending); err != nil {
				return err
			}
			if pending >= limit {
				return &QuotaError{Limit: limit, Pending: pending}
			}
		}
	}
	err = tx.QueryRow(ctx, `INSERT INTO _files (storage_driver, storage_key, original_name, stored_name, mime_type, size_bytes,
		target_collection, target_field, uploaded_by_collection, uploaded_by_id, is_public)
		VALUES ($1, $2, $3, $4, $5, 0, $6, $7, $8, $9::uuid, $10) RETURNING id::text, created_at`,
		f.Driver, key, f.Name, f.StoredName, f.MimeType, f.Collection, f.Field, uColl, uID, f.Public).Scan(&f.ID, &f.CreatedAt)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// abort membatalkan upload yang gagal: isi (bila sempat tertulis) dan baris dihapus. Memakai context
// baru karena context request bisa sudah dibatalkan (klien memutus koneksi).
func (s *Service) abort(f *File, d storage.Driver, obj storage.Object) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = d.Delete(ctx, obj)
	_, _ = s.Pool.Exec(ctx, `DELETE FROM _files WHERE id = $1`, f.ID)
}

// PendingCount jumlah berkas pending yang masih dihitung ke kuota pengunggah (untuk pemeriksaan
// awal sebelum body dibaca). Superuser dan pengunggah tak dikenal selalu 0.
func (s *Service) PendingCount(ctx context.Context, up Uploader) (int, error) {
	if up.ID == "" || up.Superuser || s.Pool == nil {
		return 0, nil
	}
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM _files
		WHERE status = 'pending' AND uploaded_by_collection = $1 AND uploaded_by_id = $2 AND created_at > now() - $3::interval`,
		up.Collection, up.ID, fmt.Sprintf("%d seconds", int64(s.ttl().Seconds()))).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// EffectiveQuota kuota yang berlaku (0 = tanpa kuota).
func (s *Service) EffectiveQuota() int {
	if q := s.quota(); q > 0 {
		return q
	}
	return 0
}
