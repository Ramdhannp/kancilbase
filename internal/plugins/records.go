package plugins

import (
	"context"
	"errors"
)

// Galat baku RecordAccess. Plugin menerjemahkannya ke jawaban yang sesuai; pesan tidak untuk klien.
var (
	// ErrRecordNotFound record tidak ada atau tidak boleh dilihat pemanggil (sengaja tidak dibedakan).
	ErrRecordNotFound = errors.New("record tidak ditemukan")
	// ErrBadCollection collection atau field yang diminta tidak ada (salah konfigurasi plugin).
	ErrBadCollection = errors.New("collection atau field tidak ada")
	// ErrInvalidValue nilai yang diminta ditolak validasi field (mis. pilihan yang tidak ada di select).
	ErrInvalidValue = errors.New("nilai ditolak validasi field")
)

// RecordAccess akses plugin ke record aplikasi lewat jalur yang sama dengan REST, bukan SQL langsung,
// supaya rule view dihormati dan hook/realtime berjalan. Disediakan server di Request.Records
// (nil di luar server, mis. tes yang tidak memasangnya).
type RecordAccess interface {
	// View membaca field record sebagai PEMANGGIL request: rule view collection dinilai terhadap
	// auth-nya. Tidak boleh dilihat atau tidak ada → ErrRecordNotFound; collection/field tidak ada
	// → ErrBadCollection.
	View(ctx context.Context, collection, id string, fields []string) (map[string]any, error)
	// SetFields mengubah field record dalam konteks sistem (rule update tidak dinilai; hook before/after
	// dan event realtime berjalan; hook menerima e.system = true). Untuk perubahan yang sahnya sudah
	// dibuktikan plugin, mis. status pesanan setelah callback pembayaran terverifikasi.
	SetFields(ctx context.Context, collection, id string, values map[string]any) error
}
