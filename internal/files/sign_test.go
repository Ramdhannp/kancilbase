package files_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/files"
)

func TestSignerRoundTripAndBinding(t *testing.T) {
	key := bytes.Repeat([]byte("k"), 32)
	s, err := files.NewSigner(key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	tok := s.Sign(uid1, now.Add(time.Minute))
	if err := s.Verify(uid1, tok, now); err != nil {
		t.Fatalf("token valid: %v", err)
	}
	// Huruf besar/kecil id tidak membedakan berkas yang sama.
	if err := s.Verify(strings.ToUpper(uid1), tok, now); err != nil {
		t.Fatalf("id huruf besar: %v", err)
	}
	// Terikat ke satu berkas.
	if err := s.Verify(uid2, tok, now); !errors.Is(err, files.ErrTokenInvalid) {
		t.Fatalf("berkas lain: %v", err)
	}
	// Kedaluwarsa tepat pada detik exp, bukan setelahnya.
	if err := s.Verify(uid1, tok, now.Add(time.Minute-time.Second)); err != nil {
		t.Fatalf("sebelum exp: %v", err)
	}
	if err := s.Verify(uid1, tok, now.Add(time.Minute)); !errors.Is(err, files.ErrTokenExpired) {
		t.Fatalf("pada exp: %v", err)
	}
	// Memperpanjang exp tanpa kunci gagal sebagai tanda tangan salah, bukan kedaluwarsa.
	exp, sig, _ := strings.Cut(tok, ".")
	forged := strings.Replace(exp, exp, "1900000000", 1) + "." + sig
	if err := s.Verify(uid1, forged, now); !errors.Is(err, files.ErrTokenInvalid) {
		t.Fatalf("exp dipalsukan: %v", err)
	}
	// Kunci lain tidak bisa memverifikasi.
	other, _ := files.NewSigner(bytes.Repeat([]byte("x"), 32))
	if err := other.Verify(uid1, tok, now); !errors.Is(err, files.ErrTokenInvalid) {
		t.Fatalf("kunci lain: %v", err)
	}
	for _, bad := range []string{"", ".", "abc", exp + ".", "." + sig, "x." + sig, "-5." + sig, exp + ".!!!", strings.Repeat("9", 200) + "." + sig} {
		if err := s.Verify(uid1, bad, now); !errors.Is(err, files.ErrTokenInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestSignerKeys(t *testing.T) {
	if _, err := files.NewSigner([]byte("pendek")); err == nil {
		t.Fatal("kunci pendek harus ditolak")
	}
	secret := bytes.Repeat([]byte("s"), 32)
	a, b := files.DeriveSigner(secret), files.DeriveSigner(secret)
	exp := time.Unix(1_800_000_060, 0)
	if a.Sign(uid1, exp) != b.Sign(uid1, exp) {
		t.Fatal("kunci turunan harus deterministik (semua instance sama)")
	}
	direct, _ := files.NewSigner(secret)
	if direct.Sign(uid1, exp) == a.Sign(uid1, exp) {
		t.Fatal("kunci turunan tidak boleh sama dengan secret asalnya")
	}
}
