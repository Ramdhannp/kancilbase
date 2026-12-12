package plugins

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/records"
)

// ErrNoSavepoint koneksi hook tidak bisa membuat savepoint (bukan transaksi atau pool pgx).
var ErrNoSavepoint = errors.New("plugins: koneksi hook tidak mendukung savepoint")

// Scope menjalankan fn sebagai satu kelompok kerja database yang bisa dibatalkan sendiri.
//
// Pada `before*`, ev.DB adalah transaksi request: satu perintah SQL yang gagal membuat seluruh
// transaksi abort (perintah berikutnya ditolak dan request berakhir ROLLBACK). Scope memakai
// SAVEPOINT, jadi bila fn mengembalikan error atau panik, hanya pekerjaan di dalam fn yang
// dibatalkan dan hook bisa melanjutkan (mis. mencoba jalur lain). Bila fn berhasil, hasilnya
// tetap bergantung pada transaksi request: ikut ROLLBACK bila operasi akhirnya ditolak.
//
// Pada `after*` (db = pool) Scope membuka transaksi baru yang di-COMMIT bila fn sukses, sehingga
// beberapa perintah menjadi atomik.
//
// Panic di fn dibatalkan lalu diteruskan lagi (registri mengubahnya menjadi error hook).
func Scope(ctx context.Context, db records.DB, fn func(records.DB) error) (err error) {
	b, ok := db.(interface {
		Begin(context.Context) (pgx.Tx, error)
	})
	if !ok {
		return ErrNoSavepoint
	}
	tx, err := b.Begin(ctx)
	if err != nil {
		return err
	}
	finished := false
	defer func() {
		if !finished {
			// panic: batalkan dulu; context bisa saja sudah selesai, jadi jangan ikut dibatalkan.
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()
	if err := fn(tx); err != nil {
		finished = true
		if rbErr := tx.Rollback(context.WithoutCancel(ctx)); rbErr != nil {
			return errors.Join(err, rbErr)
		}
		return err
	}
	finished = true
	return tx.Commit(ctx)
}
