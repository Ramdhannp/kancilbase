package files

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
)

// MinSignerKey panjang minimum kunci HMAC URL bertanda tangan.
const MinSignerKey = 32

var (
	// ErrTokenInvalid: token rusak, bukan untuk berkas ini, atau tanda tangannya salah.
	ErrTokenInvalid = errors.New("files: token berkas tidak valid")
	// ErrTokenExpired: tanda tangan benar tetapi masa berlakunya sudah lewat.
	ErrTokenExpired = errors.New("files: token berkas kedaluwarsa")
)

// Signer membuat dan memeriksa token URL berkas (HMAC-SHA256). Token terikat pada satu id berkas
// dan satu waktu kedaluwarsa; tidak membawa identitas, jadi rule view diperiksa saat token dibuat.
// Kunci sama di semua instance, supaya URL yang dibuat satu instance bisa dilayani instance lain.
type Signer struct{ key []byte }

// NewSigner memakai kunci apa adanya (≥ 32 byte; dari environment, tidak pernah dari _settings).
func NewSigner(key []byte) (*Signer, error) {
	if len(key) < MinSignerKey {
		return nil, errors.New("files: kunci URL bertanda tangan minimal 32 byte")
	}
	return &Signer{key: append([]byte(nil), key...)}, nil
}

// DeriveSigner membentuk kunci khusus URL berkas dari secret lain (mis. secret JWT bersama), dengan
// label tetap supaya kunci ini tidak pernah sama dengan kunci asalnya.
func DeriveSigner(secret []byte) *Signer {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("kancilbase/files/signed-url/v1"))
	return &Signer{key: m.Sum(nil)}
}

func (s *Signer) mac(fileID string, exp int64) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte("v1|" + strings.ToLower(fileID) + "|" + strconv.FormatInt(exp, 10)))
	return m.Sum(nil)
}

// Sign membuat token untuk berkas fileID yang berlaku sampai exp (dibulatkan ke detik).
func (s *Signer) Sign(fileID string, exp time.Time) string {
	unix := exp.Unix()
	return strconv.FormatInt(unix, 10) + "." + base64.RawURLEncoding.EncodeToString(s.mac(fileID, unix))
}

// Verify memeriksa token untuk fileID pada waktu now. Tanda tangan diperiksa lebih dulu, sehingga
// token palsu dan token kedaluwarsa tidak bisa dibedakan oleh orang yang tidak punya kuncinya.
func (s *Signer) Verify(fileID, token string, now time.Time) error {
	expStr, sigStr, ok := strings.Cut(token, ".")
	if !ok || expStr == "" || sigStr == "" || len(token) > 128 {
		return ErrTokenInvalid
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || exp <= 0 {
		return ErrTokenInvalid
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigStr)
	if err != nil || subtle.ConstantTimeCompare(sig, s.mac(fileID, exp)) != 1 {
		return ErrTokenInvalid
	}
	if !now.Before(time.Unix(exp, 0)) {
		return ErrTokenExpired
	}
	return nil
}
