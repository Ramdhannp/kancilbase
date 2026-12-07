package auth

import (
	"context"
	"errors"
	"regexp"
	"strings"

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
