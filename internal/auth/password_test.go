package auth

import (
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	h, err := HashPassword("rahasia123")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$") {
		t.Fatalf("unexpected format %q", h)
	}
	if ok, err := VerifyPassword("rahasia123", h); !ok || err != nil {
		t.Fatalf("verify correct: %v %v", ok, err)
	}
	if ok, _ := VerifyPassword("salah", h); ok {
		t.Fatal("wrong password accepted")
	}
	h2, _ := HashPassword("rahasia123")
	if h == h2 {
		t.Fatal("salt must differ per hash")
	}
	if _, err := VerifyPassword("x", "plaintext"); err == nil {
		t.Fatal("expected error for bad hash")
	}
}

func TestNeedsRehash(t *testing.T) {
	h, _ := HashPassword("abc")
	if NeedsRehash(h) {
		t.Fatal("hash baru tidak perlu rehash")
	}
	if !NeedsRehash(strings.Replace(h, "t=2", "t=1", 1)) || !NeedsRehash("bcrypt$xx") {
		t.Fatal("parameter lama harus rehash")
	}
}

