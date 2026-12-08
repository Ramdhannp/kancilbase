// Package storage adalah lapisan penyimpanan isi berkas dengan tiga driver: lokal (disk), S3-compatible,
// dan Postgres (tabel _file_chunks).
//
// Package ini hanya memindahkan byte. Metadata (_files), validasi MIME/ukuran per field, penautan ke
// record, rule akses, dan pembersihan ada di lapisan di atasnya. Setiap berkas mencatat driver-nya sendiri
// di _files.storage_driver, jadi mengganti driver bawaan hanya memengaruhi upload baru: Manager menyimpan
// semua driver yang terkonfigurasi dan memilih berdasarkan nama yang tercatat.
//
// Semua jalur streaming: Put membaca io.Reader per potongan dan Open mengembalikan io.ReadSeekCloser,
// sehingga memori tidak bergantung pada ukuran berkas.
package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"strings"
	"time"
)

// Nama driver, sama dengan nilai _files.storage_driver.
const (
	DriverLocal    = "local"
	DriverS3       = "s3"
	DriverPostgres = "postgres"
)

var (
	// ErrNotFound: isi berkas tidak ada di driver (belum pernah ditulis, atau sudah dihapus).
	ErrNotFound = errors.New("storage: berkas tidak ditemukan")
	// ErrTooLarge: isi melebihi batas. Bungkus *TooLargeError; ambil batasnya dengan errors.As.
	ErrTooLarge = errors.New("storage: berkas melebihi batas ukuran")
	// ErrExists: objek dengan key itu sudah ada; key acak seharusnya tidak pernah bertabrakan.
	ErrExists = errors.New("storage: objek sudah ada")
	// ErrBadKey: key kosong, absolut, memuat "..", atau karakter terlarang.
	ErrBadKey = errors.New("storage: key tidak valid")
	// ErrUnavailable: driver tidak terkonfigurasi di instance ini (mis. berkas ber-driver s3, S3 belum diatur).
	ErrUnavailable = errors.New("storage: driver tidak tersedia")
	// ErrCorrupt: isi di penyimpanan tidak cocok dengan metadata (potongan hilang atau ukuran berbeda).
	ErrCorrupt = errors.New("storage: isi berkas rusak")
)

// TooLargeError memberi tahu batas yang terlampaui supaya pemanggil bisa membedakan batas field,
// batas global, dan batas driver Postgres di pesan error.
type TooLargeError struct{ Limit int64 }

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("storage: berkas melebihi batas %d byte", e.Limit)
}
func (e *TooLargeError) Is(target error) bool { return target == ErrTooLarge }

// Object menunjuk satu berkas di driver.
type Object struct {
	// ID adalah _files.id. Dipakai driver postgres (baris _files harus sudah ada).
	ID string
	// Key adalah _files.storage_key untuk driver local dan s3; diabaikan driver postgres.
	Key string
	// Size adalah _files.size_bytes. Dipakai driver postgres saat Open (ukuran pasti, posisi potongan).
	Size int64
}

// PutOptions mengatur satu penulisan.
type PutOptions struct {
	// MaxBytes membatasi isi; 0 = tanpa batas dari pemanggil (driver boleh punya batas sendiri).
	// Batas ditegakkan selagi membaca, jadi body yang lebih besar tidak pernah tertulis utuh.
	MaxBytes int64
	// ContentType dikirim ke S3 agar presigned URL dan konsol bucket benar.
	ContentType string
}

// PutResult adalah hasil penulisan yang berhasil.
type PutResult struct {
	// Size adalah jumlah byte yang tertulis.
	Size int64
	// SHA256 heksadesimal huruf kecil (cocok untuk _files.checksum_sha256).
	SHA256 string
}

// ReadSeekCloser dipakai http.ServeContent (Range, ETag).
type ReadSeekCloser interface {
	io.Reader
	io.Seeker
	io.Closer
}

// Driver adalah satu backend penyimpanan.
type Driver interface {
	// Name adalah salah satu DriverLocal, DriverS3, DriverPostgres.
	Name() string
	// Put menulis isi r. Bila gagal (termasuk melebihi batas), tidak ada isi parsial yang tersisa.
	// Untuk driver postgres, baris _files (status pending) harus sudah ada.
	Put(ctx context.Context, obj Object, r io.Reader, opts PutOptions) (PutResult, error)
	// Open membuka isi untuk dibaca. ErrNotFound bila tidak ada.
	Open(ctx context.Context, obj Object) (ReadSeekCloser, error)
	// Delete menghapus isi. Idempoten: objek yang sudah tidak ada bukan error.
	Delete(ctx context.Context, obj Object) error
	// Check memastikan driver bisa dipakai (folder bisa ditulis, bucket ada dan bisa ditulis, tabel ada).
	Check(ctx context.Context) error
}

// PresignOptions mengatur satu URL bertanda tangan langsung ke penyimpanan.
type PresignOptions struct {
	// TTL umur URL; wajib positif.
	TTL time.Duration
	// Filename nama unduhan yang dilihat pengguna (bukan nama acak di bucket).
	Filename string
	// Attachment memaksa unduhan (Content-Disposition: attachment), wajib untuk SVG/HTML.
	Attachment bool
	// ContentType menimpa Content-Type respons.
	ContentType string
}

// Presigner dimiliki driver yang bisa menyerahkan klien langsung ke penyimpanan (S3), supaya server
// tidak menjadi perantara byte. Pemanggil tetap harus mengecek rule view sebelum membuat URL.
type Presigner interface {
	PresignGet(ctx context.Context, obj Object, opts PresignOptions) (string, error)
}

// ValidKey memeriksa key untuk driver berbasis path/objek. Key dibuat server (acak), bukan dari
// nama berkas pengguna; pemeriksaan ini pertahanan berlapis terhadap path traversal.
func ValidKey(key string) error {
	if key == "" || len(key) > 512 {
		return fmt.Errorf("%w: panjang harus 1-512 byte", ErrBadKey)
	}
	if strings.HasPrefix(key, "/") || strings.HasSuffix(key, "/") {
		return fmt.Errorf("%w: tidak boleh diawali atau diakhiri \"/\"", ErrBadKey)
	}
	for _, r := range key {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return fmt.Errorf("%w: karakter terlarang", ErrBadKey)
		}
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%w: segmen \"%s\" tidak diizinkan", ErrBadKey, seg)
		}
	}
	return nil
}

// meter membungkus sumber: menghitung byte, menghitung SHA-256, dan menolak bila melebihi batas.
type meter struct {
	r   io.Reader
	max int64 // <= 0: tanpa batas
	n   int64
	sum hash.Hash
}

func newMeter(r io.Reader, max int64) *meter {
	return &meter{r: r, max: max, sum: sha256.New()}
}

func (m *meter) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	m.n += int64(n)
	if m.max > 0 && m.n > m.max {
		return 0, &TooLargeError{Limit: m.max}
	}
	m.sum.Write(p[:n])
	return n, err
}

func (m *meter) result() PutResult {
	return PutResult{Size: m.n, SHA256: hex.EncodeToString(m.sum.Sum(nil))}
}

// minPositive memilih batas terkecil yang aktif (> 0); 0 bila keduanya tidak aktif.
func minPositive(a, b int64) int64 {
	switch {
	case a <= 0:
		return max64(b, 0)
	case b <= 0:
		return a
	case a < b:
		return a
	}
	return b
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
