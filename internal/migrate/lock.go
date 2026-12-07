package migrate

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// DefaultLockTimeout: lama migrasi menunggu migrasi lain selesai sebelum menyerah.
const DefaultLockTimeout = 5 * time.Minute

// AppName dipasang sebagai application_name selama migrasi memegang lock, supaya
// instance lain bisa menampilkan siapa yang sedang menjalankan migrasi.
const AppName = "kancil migrate"

// ErrLocked: migrasi atau perubahan skema lain sedang memegang lock.
var ErrLocked = errors.New("migrasi lain sedang berjalan")

// LockHolder adalah sesi database yang sedang memegang lock migrasi.
type LockHolder struct {
	PID         int        `json:"pid"`
	Application string     `json:"application"`
	ClientAddr  string     `json:"clientAddr,omitempty"`
	Since       *time.Time `json:"since,omitempty"`
	State       string     `json:"state,omitempty"`
}

// LockedError: lock tidak didapat dalam batas waktu. Holder bisa nil bila pemegangnya
// sudah selesai saat diperiksa.
type LockedError struct {
	Holder *LockHolder
	Waited time.Duration
}

func (e *LockedError) Error() string {
	msg := fmt.Sprintf("%s (menunggu %s)", ErrLocked.Error(), e.Waited.Round(time.Millisecond))
	if h := e.Holder; h != nil {
		who := h.Application
		if who == "" {
			who = "sesi tanpa nama"
		}
		msg += fmt.Sprintf(": dipegang %s (pid %d", who, h.PID)
		if h.Since != nil {
			msg += ", sejak " + h.Since.UTC().Format(time.RFC3339)
		}
		msg += ")"
	}
	return msg + ". Coba lagi setelah migrasi itu selesai."
}

func (e *LockedError) Unwrap() error { return ErrLocked }

type queryRower interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// LockStatus mengembalikan pemegang lock migrasi saat ini, atau nil bila bebas.
// Lock advisory bigint tercatat di pg_locks sebagai classid (32 bit atas), objid (32 bit
// bawah), objsubid 1.
func LockStatus(ctx context.Context, q queryRower) (*LockHolder, error) {
	var h LockHolder
	err := q.QueryRow(ctx, `
		SELECT a.pid, coalesce(a.application_name, ''), coalesce(host(a.client_addr), ''),
		       coalesce(a.xact_start, a.query_start, a.backend_start), coalesce(a.state, '')
		FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
		WHERE l.locktype = 'advisory' AND l.granted AND l.objsubid = 1
		  AND l.database = (SELECT oid FROM pg_database WHERE datname = current_database())
		  AND l.classid::text::bigint = $1 AND l.objid::text::bigint = $2
		LIMIT 1`, LockKey>>32, LockKey&0xffffffff).Scan(&h.PID, &h.Application, &h.ClientAddr, &h.Since, &h.State)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &h, nil
}

type execer interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	queryRower
}

// IsLockTimeout: error PostgreSQL lock_not_available (lock_timeout habis).
func IsLockTimeout(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "55P03"
}

// AcquireXactLock mengambil lock migrasi untuk transaksi tx (dilepas saat COMMIT/ROLLBACK),
// menunggu paling lama timeout. Dipakai perubahan skema dari admin UI supaya tidak
// berjalan bersamaan dengan migrasi. status dipakai untuk membaca pemegang lock lewat
// koneksi lain (transaksi tx sudah batal bila waktu habis); boleh nil.
func AcquireXactLock(ctx context.Context, tx pgx.Tx, timeout time.Duration, status queryRower) error {
	start := time.Now()
	if timeout > 0 {
		if _, err := tx.Exec(ctx, fmt.Sprintf(`SET LOCAL lock_timeout = %d`, timeout.Milliseconds())); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, LockKey); err != nil {
		return lockError(ctx, err, start, status)
	}
	if timeout > 0 {
		// Batas waktu hanya untuk menunggu lock migrasi, bukan untuk DDL sesudahnya.
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = DEFAULT`); err != nil {
			return err
		}
	}
	return nil
}

// acquireSessionLock mengambil lock migrasi di level sesi; lepas dengan releaseSessionLock.
func acquireSessionLock(ctx context.Context, conn execer, timeout time.Duration, status queryRower) error {
	start := time.Now()
	if timeout > 0 {
		if _, err := conn.Exec(ctx, fmt.Sprintf(`SET lock_timeout = %d`, timeout.Milliseconds())); err != nil {
			return err
		}
		defer func() { _, _ = conn.Exec(context.Background(), `RESET lock_timeout`) }()
	}
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, LockKey); err != nil {
		return lockError(ctx, err, start, status)
	}
	_, _ = conn.Exec(ctx, `SELECT set_config('application_name', $1, false)`, AppName)
	return nil
}

func releaseSessionLock(conn execer) {
	// Context baru supaya lock tetap dilepas walau ctx pemanggil sudah dibatalkan.
	ctx := context.Background()
	_, _ = conn.Exec(ctx, `SELECT pg_advisory_unlock($1)`, LockKey)
	_, _ = conn.Exec(ctx, `RESET application_name`)
}

func lockError(ctx context.Context, err error, start time.Time, status queryRower) error {
	if !IsLockTimeout(err) {
		return fmt.Errorf("gagal mengambil advisory lock migrasi: %w", err)
	}
	le := &LockedError{Waited: time.Since(start)}
	if status != nil {
		le.Holder, _ = LockStatus(ctx, status)
	}
	return le
}
