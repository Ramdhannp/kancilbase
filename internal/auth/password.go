// Package auth berisi utilitas autentikasi: hash password argon2id.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
)

// Parameter argon2id (rekomendasi OWASP: m=19 MiB, t=2, p=1).
const (
	argonTime    = 2
	argonMemory  = 19 * 1024
	argonThreads = 1
	argonKeyLen  = 32
	saltLen      = 16
)

// MinPasswordLen adalah panjang password minimum (karakter) untuk pengguna dan superuser.
const MinPasswordLen = 10

var b64 = base64.RawStdEncoding

// HashPassword menghasilkan hash format PHC: $argon2id$v=19$m=...,t=...,p=...$salt$hash
func HashPassword(password string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

var errBadHash = errors.New("format hash password tidak dikenal")

// VerifyPassword membandingkan password dengan hash secara constant-time.
func VerifyPassword(password, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errBadHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errBadHash
	}
	var memory uint32
	var time uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &threads); err != nil {
		return false, errBadHash
	}
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return false, errBadHash
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil {
		return false, errBadHash
	}
	got := argon2.IDKey([]byte(password), salt, time, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// MaxPasswordBytes batas panjang password yang diproses (mencegah input raksasa ke argon2).
const MaxPasswordBytes = 1024

// NeedsRehash true bila hash dibuat dengan parameter selain yang sekarang dipakai: setelah
// login berhasil hash sebaiknya diperbarui.
func NeedsRehash(encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return true
	}
	return parts[2] != fmt.Sprintf("v=%d", argon2.Version) ||
		parts[3] != fmt.Sprintf("m=%d,t=%d,p=%d", argonMemory, argonTime, argonThreads)
}

var (
	dummyOnce sync.Once
	dummyHash string
)

// VerifyDummy menghabiskan waktu yang sama dengan VerifyPassword untuk akun yang tidak ada,
// supaya keberadaan email tidak bisa ditebak dari lama respons.
func VerifyDummy(password string) {
	dummyOnce.Do(func() { dummyHash, _ = HashPassword("kancilbase-dummy-password") })
	_, _ = VerifyPassword(password, dummyHash)
}
