package plugins

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/records"
)

// lockClass kunci advisory kelas "kp" (kancil plugin); kunci kedua = hashtext(nama kunci). Bentuk
// dua-int ini tidak bisa bertabrakan dengan kunci job cron (kelas "kc"), migrasi, atau superuser.
const lockClass = 0x6b70

// ErrLockNeedsTransaction kunci advisory hanya berarti di dalam transaksi.
var ErrLockNeedsTransaction = errors.New("plugins: kunci hanya bisa diambil di dalam transaksi (ev.DB pada before*, JobContext.DB), bukan di pool")

func lockable(db records.DB) error {
	if _, isPool := db.(*pgxpool.Pool); isPool || db == nil {
		// Di luar transaksi kunci "xact" langsung lepas di akhir perintah: terlihat berhasil padahal
		// tidak melindungi apa pun.
		return ErrLockNeedsTransaction
	}
	return nil
}

// TryLock mencoba mengambil kunci bernama lintas semua instance tanpa menunggu. Kunci dipegang
// sampai transaksi (COMMIT atau ROLLBACK), tidak ada Unlock. false = sedang dipegang transaksi lain.
// Dipakai plugin supaya satu pekerjaan tidak diproses dobel, mis. rekonsiliasi pembayaran yang
// berjalan bersamaan dengan callback untuk pesanan yang sama:
//
//	ok, err := plugins.TryLock(ctx, j.DB, "midtrans:order:"+orderID)
//
// Nama kunci bebas; awali dengan nama plugin supaya tidak bertabrakan dengan plugin lain. Dua nama
// berbeda yang kebetulan sama hash 32-bit-nya saling menunggu (aman, hanya lebih konservatif).
func TryLock(ctx context.Context, db records.DB, name string) (bool, error) {
	if err := lockable(db); err != nil {
		return false, err
	}
	rows, err := db.Query(ctx, `SELECT pg_try_advisory_xact_lock($1, hashtext($2))`, lockClass, name)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	var ok bool
	if rows.Next() {
		if err := rows.Scan(&ok); err != nil {
			return false, err
		}
	}
	return ok, rows.Err()
}

// Lock seperti TryLock tetapi menunggu sampai kunci lepas atau ctx selesai (error = ctx.Err()).
// Pada hook before* sebaiknya pakai TryLock: menunggu menahan transaksi request.
func Lock(ctx context.Context, db records.DB, name string) error {
	if err := lockable(db); err != nil {
		return err
	}
	rows, err := db.Query(ctx, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, lockClass, name)
	if err != nil {
		return err
	}
	rows.Close()
	return rows.Err()
}
