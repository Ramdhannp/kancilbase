package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// SuperusersCollection nama "collection" untuk sesi & token superuser.
const SuperusersCollection = "_superusers"

// Masa berlaku default.
const (
	// RefreshTTL masa berlaku sesi (refresh token); tidak bergeser saat refresh.
	RefreshTTL = 7 * 24 * time.Hour
	// AccessTTL masa berlaku access token (JWT).
	AccessTTL = 15 * time.Minute
	// ReuseGrace jeda di mana refresh token yang baru saja dirotasi boleh muncul lagi tanpa
	// dianggap dicuri (dua tab/permintaan refresh bersamaan).
	ReuseGrace = 30 * time.Second
)

// Alasan pencabutan sesi (kolom revoked_reason).
const (
	RevokeLogout          = "logout"
	RevokeRevoked         = "revoked"
	RevokePasswordChanged = "password_changed"
	RevokeTokenReused     = "token_reused"
)

// Error sesi. Semuanya berarti 401 bagi klien; dibedakan untuk pesan dan log.
var (
	ErrSessionNotFound = errors.New("auth: sesi tidak ditemukan")
	ErrSessionExpired  = errors.New("auth: sesi kedaluwarsa")
	ErrSessionRevoked  = errors.New("auth: sesi dicabut")
	// ErrTokenReused refresh token yang sudah dirotasi dipakai lagi. Di luar ReuseGrace sesinya
	// sekaligus dicabut.
	ErrTokenReused = errors.New("auth: refresh token sudah dipakai")
)

// DB cukup untuk *pgxpool.Pool, *pgx.Conn, maupun pgx.Tx: pemanggil memilih transaksinya.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Queryer pelengkap DB untuk query banyak baris.
type Queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Session satu login (baris _sessions). Refresh token mentah tidak pernah disimpan.
type Session struct {
	ID              string
	Collection      string
	RecordID        string
	UserAgent       string
	IP              string
	ExpiresAt       time.Time
	CreatedAt       time.Time
	LastRefreshedAt *time.Time
	RevokedAt       *time.Time
	RevokedReason   string
}

// NewRefreshToken token acak 256-bit (prefiks "rt_") beserta hash yang disimpan.
func NewRefreshToken() (token, hash string) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err) // crypto/rand tidak gagal di platform yang didukung
	}
	token = "rt_" + base64.RawURLEncoding.EncodeToString(raw[:])
	return token, HashToken(token)
}

// RandomToken string acak 256-bit (base64url), mis. untuk password akun hasil OAuth2.
func RandomToken() string { return randomString(32) }

// HashToken SHA-256 heksadesimal. Token berentropi tinggi, jadi tidak perlu hash lambat.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

const sessionCols = `id::text, collection, record_id::text, user_agent, ip, expires_at, created_at,
	last_refreshed_at, revoked_at, coalesce(revoked_reason, '')`

func scanSession(row pgx.Row) (*Session, error) {
	s := &Session{}
	err := row.Scan(&s.ID, &s.Collection, &s.RecordID, &s.UserAgent, &s.IP, &s.ExpiresAt, &s.CreatedAt,
		&s.LastRefreshedAt, &s.RevokedAt, &s.RevokedReason)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrSessionNotFound
	}
	return s, err
}

// CreateSession membuat sesi baru (login) dan mengembalikan refresh token mentahnya.
func CreateSession(ctx context.Context, db DB, collection, recordID, userAgent, ip string, now time.Time) (*Session, string, error) {
	token, hash := NewRefreshToken()
	s, err := scanSession(db.QueryRow(ctx, `INSERT INTO _sessions
		(collection, record_id, refresh_token_hash, user_agent, ip, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING `+sessionCols,
		collection, recordID, hash, truncate(userAgent, 512), truncate(ip, 64), now.Add(RefreshTTL), now))
	if err != nil {
		return nil, "", err
	}
	return s, token, nil
}

// RefreshSession memeriksa refresh token lalu merotasinya: token lama tidak berlaku lagi dan
// token baru dikembalikan. Sesi yang sama (id tetap) dan expires_at tidak berubah.
func RefreshSession(ctx context.Context, db DB, token string, now time.Time) (*Session, string, error) {
	hash := HashToken(token)
	s, err := scanSession(db.QueryRow(ctx, `SELECT `+sessionCols+` FROM _sessions WHERE refresh_token_hash = $1 FOR UPDATE`, hash))
	if errors.Is(err, ErrSessionNotFound) {
		return nil, "", reused(ctx, db, hash, now)
	}
	if err != nil {
		return nil, "", err
	}
	if err := s.check(now); err != nil {
		return s, "", err
	}
	next, nextHash := NewRefreshToken()
	// Syarat refresh_token_hash = lama: tanpa transaksi pun, dari dua refresh bersamaan dengan
	// token yang sama hanya satu yang menang; yang kalah mendapat ErrTokenReused (dalam jeda).
	err = db.QueryRow(ctx, `UPDATE _sessions SET refresh_token_hash = $2, previous_token_hash = $3, last_refreshed_at = $4
		WHERE id = $1 AND refresh_token_hash = $3 RETURNING last_refreshed_at`, s.ID, nextHash, hash, now).Scan(&s.LastRefreshedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", ErrTokenReused
	}
	if err != nil {
		return nil, "", err
	}
	return s, next, nil
}

// reused menangani token yang tidak cocok dengan token aktif mana pun.
func reused(ctx context.Context, db DB, hash string, now time.Time) error {
	s, err := scanSession(db.QueryRow(ctx, `SELECT `+sessionCols+` FROM _sessions WHERE previous_token_hash = $1 FOR UPDATE`, hash))
	if err != nil {
		return err // ErrSessionNotFound: token tidak dikenal sama sekali
	}
	if err := s.check(now); err != nil {
		return err
	}
	if s.LastRefreshedAt != nil && now.Sub(*s.LastRefreshedAt) <= ReuseGrace {
		return ErrTokenReused
	}
	if _, err := revoke(ctx, db, `id = $1`, []any{s.ID}, RevokeTokenReused, now); err != nil {
		return err
	}
	return ErrTokenReused
}

func (s *Session) check(now time.Time) error {
	if s.RevokedAt != nil {
		return ErrSessionRevoked
	}
	if !now.Before(s.ExpiresAt) {
		return ErrSessionExpired
	}
	return nil
}

// GetSession sesi berdasarkan id (klaim "sid" access token), sekaligus memeriksa masih berlaku.
// Sesi yang dicabut/kedaluwarsa tetap dikembalikan bersama error-nya.
func GetSession(ctx context.Context, db DB, id string, now time.Time) (*Session, error) {
	s, err := scanSession(db.QueryRow(ctx, `SELECT `+sessionCols+` FROM _sessions WHERE id::text = $1`, id))
	if err != nil {
		return nil, err
	}
	return s, s.check(now)
}

// FindSessionByToken sesi pemilik refresh token aktif (tanpa memeriksa masa berlaku).
func FindSessionByToken(ctx context.Context, db DB, token string) (*Session, error) {
	return scanSession(db.QueryRow(ctx, `SELECT `+sessionCols+` FROM _sessions WHERE refresh_token_hash = $1`, HashToken(token)))
}

// RevokeByToken mencabut sesi milik refresh token (logout). Token tak dikenal bukan error.
func RevokeByToken(ctx context.Context, db DB, token, reason string, now time.Time) error {
	_, err := revoke(ctx, db, `refresh_token_hash = $1`, []any{HashToken(token)}, reason, now)
	return err
}

// RevokeSession mencabut satu sesi berdasarkan id.
func RevokeSession(ctx context.Context, db DB, id, reason string, now time.Time) error {
	_, err := revoke(ctx, db, `id::text = $1`, []any{id}, reason, now)
	return err
}

// ListActive sesi yang masih berlaku (belum dicabut, belum kedaluwarsa) milik satu record,
// yang terakhir dipakai di urutan pertama.
func ListActive(ctx context.Context, db Queryer, collection, recordID string, now time.Time) ([]*Session, error) {
	rows, err := db.Query(ctx, `SELECT `+sessionCols+` FROM _sessions
		WHERE collection = $1 AND record_id::text = $2 AND revoked_at IS NULL AND expires_at > $3
		ORDER BY coalesce(last_refreshed_at, created_at) DESC, id`, collection, recordID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Session
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

// RevokeOwned mencabut satu sesi aktif hanya bila milik record itu; false = tidak ada sesi aktif
// dengan id tersebut milik record itu (sudah dicabut, kedaluwarsa, atau milik orang lain).
func RevokeOwned(ctx context.Context, db DB, collection, recordID, id, reason string, now time.Time) (bool, error) {
	n, err := revoke(ctx, db, `collection = $1 AND record_id::text = $2 AND id::text = $3 AND expires_at > $4`,
		[]any{collection, recordID, id, now}, reason, now)
	return n > 0, err
}

// RevokeByID mencabut sesi aktif (belum dicabut, belum kedaluwarsa) berdasarkan id, milik siapa
// pun; untuk pemanggil yang sudah terotorisasi sebagai admin. Mengembalikan jumlah baris.
func RevokeByID(ctx context.Context, db DB, id, reason string, now time.Time) (int64, error) {
	return revoke(ctx, db, `id::text = $1 AND expires_at > $2`, []any{id, now}, reason, now)
}

// RevokeAll mencabut semua sesi aktif milik satu record (mis. "keluarkan semua perangkat" atau
// ganti password); exceptID (boleh kosong) dipertahankan, biasanya sesi yang sedang dipakai.
func RevokeAll(ctx context.Context, db DB, collection, recordID, exceptID, reason string, now time.Time) (int64, error) {
	return revoke(ctx, db, `collection = $1 AND record_id::text = $2 AND id::text <> $3`,
		[]any{collection, recordID, exceptID}, reason, now)
}

func revoke(ctx context.Context, db DB, where string, args []any, reason string, now time.Time) (int64, error) {
	args = append(args, reason, now)
	n := len(args)
	tag, err := db.Exec(ctx, `UPDATE _sessions SET revoked = true, revoked_reason = $`+itoa(n-1)+`, revoked_at = $`+itoa(n)+`
		WHERE revoked_at IS NULL AND `+where, args...)
	return tag.RowsAffected(), err
}

// DeleteRecordSessions menghapus sesi & token milik record auth yang dihapus. Panggil di
// transaksi yang sama dengan penghapusan record (tabel ini tidak memakai FK).
func DeleteRecordSessions(ctx context.Context, db DB, collection, recordID string) error {
	for _, table := range []string{"_sessions", "_auth_tokens"} {
		if _, err := db.Exec(ctx, `DELETE FROM `+table+` WHERE collection = $1 AND record_id::text = $2`, collection, recordID); err != nil {
			return err
		}
	}
	return nil
}

func itoa(n int) string { return strconv.Itoa(n) }

// truncate memotong ke maksimal n byte tanpa memecah karakter UTF-8.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}
