package auth

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Jenis token email di _auth_tokens.
const (
	TokenVerification  = "verification"
	TokenPasswordReset = "password_reset"
)

// Masa berlaku token email.
const (
	VerificationTTL  = 24 * time.Hour
	PasswordResetTTL = time.Hour
)

// ErrMailTokenInvalid token tidak ditemukan, sudah dipakai, atau kedaluwarsa. Klien tidak
// dibedakan karena alasannya tidak perlu diketahui penyerang; lihat InspectToken untuk UI.
var ErrMailTokenInvalid = errors.New("auth: token tidak berlaku")

// Keadaan token untuk InspectToken.
const (
	TokenValid   = "valid"
	TokenExpired = "expired"
	TokenUsed    = "used"
	TokenUnknown = "invalid"
)

// MailToken satu baris _auth_tokens (tanpa hash).
type MailToken struct {
	ID         string
	Collection string
	RecordID   string
	Type       string
	ExpiresAt  time.Time
	UsedAt     *time.Time
}

// IssueToken membuat token baru (nilai mentah dikembalikan, hanya hash yang disimpan). Token lain
// dengan jenis yang sama milik record itu yang belum terpakai ditandai terpakai: hanya tautan
// terbaru yang berlaku.
func IssueToken(ctx context.Context, db DB, collection, recordID, typ string, ttl time.Duration, now time.Time) (string, error) {
	if _, err := db.Exec(ctx, `UPDATE _auth_tokens SET used_at = $4
		WHERE collection = $1 AND record_id::text = $2 AND type = $3 AND used_at IS NULL`, collection, recordID, typ, now); err != nil {
		return "", err
	}
	token := "tk_" + randomString(32)
	_, err := db.Exec(ctx, `INSERT INTO _auth_tokens (collection, record_id, type, token_hash, expires_at)
		VALUES ($1, $2, $3, $4, $5)`, collection, recordID, typ, HashToken(token), now.Add(ttl))
	return token, err
}

// LookupToken membaca token tanpa memakainya. ErrMailTokenInvalid bila tidak ada (atau salah jenis
// atau collection).
func LookupToken(ctx context.Context, db DB, collection, typ, token string) (*MailToken, error) {
	t := &MailToken{}
	err := db.QueryRow(ctx, `SELECT id::text, collection, record_id::text, type, expires_at, used_at FROM _auth_tokens
		WHERE token_hash = $1 AND type = $2 AND collection = $3`, HashToken(token), typ, collection).
		Scan(&t.ID, &t.Collection, &t.RecordID, &t.Type, &t.ExpiresAt, &t.UsedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrMailTokenInvalid
	}
	return t, err
}

// State keadaan token pada waktu now.
func (t *MailToken) State(now time.Time) string {
	switch {
	case t.UsedAt != nil:
		return TokenUsed
	case !t.ExpiresAt.After(now):
		return TokenExpired
	}
	return TokenValid
}

// ConsumeToken memakai token secara atomik: hanya satu pemanggil yang berhasil, dan token lain
// dengan jenis yang sama milik record itu ikut tidak berlaku. Panggil di transaksi yang sama
// dengan perubahan yang dikuncinya (verified / password).
func ConsumeToken(ctx context.Context, db DB, collection, typ, token string, now time.Time) (*MailToken, error) {
	t := &MailToken{}
	err := db.QueryRow(ctx, `UPDATE _auth_tokens SET used_at = $4
		WHERE token_hash = $1 AND type = $2 AND collection = $3 AND used_at IS NULL AND expires_at > $4
		RETURNING id::text, collection, record_id::text, type, expires_at, used_at`, HashToken(token), typ, collection, now).
		Scan(&t.ID, &t.Collection, &t.RecordID, &t.Type, &t.ExpiresAt, &t.UsedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrMailTokenInvalid
	}
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(ctx, `UPDATE _auth_tokens SET used_at = $4
		WHERE collection = $1 AND record_id::text = $2 AND type = $3 AND used_at IS NULL`, collection, t.RecordID, typ, now)
	return t, err
}
