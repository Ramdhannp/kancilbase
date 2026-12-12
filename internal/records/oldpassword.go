package records

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// RateLimitedError: percobaan oldPassword dibatasi laju (HTTP 429). RetryAfter dalam detik.
type RateLimitedError struct{ RetryAfter int }

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("Terlalu banyak percobaan password lama. Coba lagi dalam %d detik.", e.RetryAfter)
}

// errOldPasswordRequired galat per field `oldPassword` saat password lama tidak dikirim.
func errOldPasswordRequired() error {
	return FieldErrors{"oldPassword": "Password saat ini wajib diisi untuk mengubah password atau email."}
}

// OldPasswordWrong galat per field `oldPassword` saat password lama tidak cocok.
func OldPasswordWrong() error { return FieldErrors{"oldPassword": "Password saat ini salah."} }

// PasswordGate membawa `oldPassword` dari request ke transaksi update. Given kosong = tidak dikirim.
// Verify (opsional) memeriksa Given terhadap hash saat ini sekaligus menerapkan batas laju dan
// mengembalikan nil, OldPasswordWrong(), atau *RateLimitedError; tanpa Verify dipakai pemeriksaan
// hash biasa tanpa batas laju.
type PasswordGate struct {
	Given  string
	Verify func(ctx context.Context, given, hash string) error
}

type ctxGateKey struct{}

// WithPasswordGate menyimpan `oldPassword` request di context. Nilainya tidak pernah disimpan,
// dikembalikan, atau dicatat; hanya dibaca satu kali di transaksi update.
func WithPasswordGate(ctx context.Context, g PasswordGate) context.Context {
	return context.WithValue(ctx, ctxGateKey{}, g)
}

func gateFrom(ctx context.Context) (PasswordGate, bool) {
	g, ok := ctx.Value(ctxGateKey{}).(PasswordGate)
	return g, ok
}

// sameEmail: alamat sama bila hanya beda huruf besar-kecil/spasi tepi (selaras F-02).
func sameEmail(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// requireOldPassword menegakkan F-04 di dalam transaksi update: pemanggil non-superuser yang mengubah
// `password` atau mengganti `email` record auth wajib mengirim `oldPassword` yang cocok dengan
// password record TARGET saat ini. Berlaku sama untuk pemilik dan non-pemilik yang lolos rule update
// (non-pemilik praktis hanya lolos bila tahu password akun itu). Tidak berlaku untuk superuser dan
// perubahan sistem. Dipanggil sesudah baris dikunci dengan rule update, jadi pemanggil yang ditolak
// rule tidak bisa dipakai sebagai oracle password; gagal tertutup bila gate tidak dipasang.
func requireOldPassword(ctx context.Context, tx pgx.Tx, c *schema.Collection, id string, body map[string]any, superuser bool, check Cond) error {
	if c.Type != schema.TypeAuth || superuser || systemFrom(ctx) || body == nil {
		return nil
	}
	_, pwChange := body["password"]
	nextEmail, hasEmail := body["email"]
	if !pwChange && !hasEmail {
		return nil
	}
	if _, err := lockRow(ctx, tx, c, id, check); err != nil {
		return err
	}
	var curEmail, hash string
	if err := tx.QueryRow(ctx, `SELECT email, password_hash FROM `+schema.Ident(c.Name)+` WHERE id = $1`, id).Scan(&curEmail, &hash); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if !pwChange {
		if s, ok := nextEmail.(string); ok && sameEmail(curEmail, s) {
			return nil // email tidak berubah (mis. beda huruf saja)
		}
	}
	gate, ok := gateFrom(ctx)
	if !ok || gate.Given == "" {
		return errOldPasswordRequired()
	}
	if gate.Verify != nil {
		return gate.Verify(ctx, gate.Given, hash)
	}
	if len(gate.Given) <= auth.MaxPasswordBytes {
		if valid, _ := auth.VerifyPassword(gate.Given, hash); valid {
			return nil
		}
	}
	return OldPasswordWrong()
}
