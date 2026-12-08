package auth

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SuperuserMinPassword panjang minimum password superuser (lebih ketat dari pengguna biasa).
const SuperuserMinPassword = 10

// ErrSetupDone superuser pertama sudah ada: halaman setup mati.
var ErrSetupDone = errors.New("Setup sudah selesai: superuser pertama sudah ada. Silakan masuk.")

// ErrEmailTaken email superuser sudah dipakai.
var ErrEmailTaken = errors.New("Email sudah dipakai superuser lain.")

var emailRe = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

// ValidEmail format email sederhana (satu @, ada titik di domain, tanpa spasi).
func ValidEmail(email string) bool { return len(email) <= 254 && emailRe.MatchString(email) }

// PasswordIssues alasan password superuser ditolak (kosong = boleh). Sama dengan pemeriksaan di
// admin UI (lib/auth.ts checkPassword) supaya pesan di form dan server tidak berbeda.
func PasswordIssues(password, email string) []string {
	var issues []string
	if len([]rune(password)) < SuperuserMinPassword {
		issues = append(issues, "Minimal 10 karakter.")
	}
	if len(password) > MaxPasswordBytes {
		issues = append(issues, "Password terlalu panjang.")
	}
	local, _, _ := strings.Cut(email, "@")
	if local = strings.ToLower(local); len(local) >= 3 && strings.Contains(strings.ToLower(password), local) {
		issues = append(issues, "Jangan memakai bagian dari email.")
	}
	if r := []rune(password); len(r) > 1 && strings.Count(password, string(r[0])) == len(r) {
		issues = append(issues, "Jangan satu karakter berulang.")
	}
	return issues
}

// superuserLock kunci advisory bersama untuk semua pembuatan superuser (halaman setup dan CLI),
// supaya dua permintaan setup bersamaan tidak sama-sama lolos pemeriksaan "belum ada superuser".
const superuserLock = 0x6b6273 // "kbs"

// HasSuperuser true bila sudah ada minimal satu superuser.
func HasSuperuser(ctx context.Context, db DB) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM _superusers)`).Scan(&ok)
	return ok, err
}

// CreateSuperuser membuat superuser. onlyFirst = true (halaman setup): gagal ErrSetupDone bila
// sudah ada superuser. Email disimpan dalam huruf kecil. Pemanggil memvalidasi input lebih dulu.
func CreateSuperuser(ctx context.Context, pool *pgxpool.Pool, email, password string, onlyFirst bool) (string, error) {
	hash, err := HashPassword(password)
	if err != nil {
		return "", err
	}
	email = strings.ToLower(strings.TrimSpace(email))
	var id string
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, superuserLock); err != nil {
			return err
		}
		if onlyFirst {
			exists, err := HasSuperuser(ctx, tx)
			if err != nil {
				return err
			}
			if exists {
				return ErrSetupDone
			}
		}
		return tx.QueryRow(ctx, `INSERT INTO _superusers (email, password_hash) VALUES ($1, $2) RETURNING id::text`, email, hash).Scan(&id)
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return "", ErrEmailTaken
	}
	return id, err
}

// Galat pengelolaan superuser.
var (
	// ErrLastSuperuser menghapus superuser terakhir membuat instance tanpa admin.
	ErrLastSuperuser = errors.New("Ini superuser terakhir. Menghapusnya membuat instance tanpa admin; tambahkan superuser lain lebih dulu.")
	// ErrSuperuserNotFound superuser sudah tidak ada (mungkin dihapus dari tab atau CLI lain).
	ErrSuperuserNotFound = errors.New("Superuser tidak ditemukan.")
)

// SuperuserInfo satu baris _superusers tanpa hash.
type SuperuserInfo struct {
	ID        string
	Email     string
	CreatedAt time.Time
}

// ListSuperusers semua superuser, yang paling lama di atas.
func ListSuperusers(ctx context.Context, db interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}) ([]SuperuserInfo, error) {
	rows, err := db.Query(ctx, `SELECT id::text, email, created_at FROM _superusers ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SuperuserInfo
	for rows.Next() {
		var u SuperuserInfo
		if err := rows.Scan(&u.ID, &u.Email, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// DeleteSuperuser menghapus superuser beserta sesi dan tokennya di satu transaksi. Memakai kunci
// yang sama dengan pembuatan, jadi dua penghapusan bersamaan tidak bisa sama-sama lolos dan
// mengosongkan tabel. Mengembalikan email yang dihapus.
func DeleteSuperuser(ctx context.Context, pool *pgxpool.Pool, id string) (string, error) {
	var email string
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, superuserLock); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT email FROM _superusers WHERE id::text = $1`, id).Scan(&email)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSuperuserNotFound
		}
		if err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM _superusers`).Scan(&n); err != nil {
			return err
		}
		if n <= 1 {
			return ErrLastSuperuser
		}
		if _, err := tx.Exec(ctx, `DELETE FROM _superusers WHERE id::text = $1`, id); err != nil {
			return err
		}
		return DeleteRecordSessions(ctx, tx, SuperusersCollection, id)
	})
	return email, err
}
