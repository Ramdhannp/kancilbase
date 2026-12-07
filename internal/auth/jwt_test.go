package auth

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTokenRoundTripAndTamper(t *testing.T) {
	secret := []byte(strings.Repeat("k", 32))
	now := time.Now()
	s := &Session{ID: "sid-1", Collection: "users", RecordID: "u1"}
	tok, err := SignToken(secret, NewAccessClaims(s, now))
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseToken(secret, tok, now)
	if err != nil || c.Subject != "u1" || c.SessionID != "sid-1" || c.Collection != "users" {
		t.Fatalf("parse: %+v %v", c, err)
	}
	if _, err := ParseToken(secret, tok, now.Add(AccessTTL)); !errors.Is(err, ErrTokenExpired) {
		t.Fatalf("kedaluwarsa: %v", err)
	}
	if _, err := ParseToken([]byte(strings.Repeat("x", 32)), tok, now); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("secret lain: %v", err)
	}
	parts := strings.Split(tok, ".")
	forged := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"admin","col":"_superusers","sid":"x","typ":"access","exp":9999999999}`))
	for name, bad := range map[string]string{
		"payload diubah": parts[0] + "." + forged + "." + parts[2],
		"alg none":       base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`)) + "." + forged + ".",
		"bukan jwt":      "abc",
	} {
		if _, err := ParseToken(secret, bad, now); !errors.Is(err, ErrTokenInvalid) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := SignToken([]byte("pendek"), Claims{}); err == nil {
		t.Fatal("secret pendek harus ditolak")
	}
}

func TestLoginLimiter(t *testing.T) {
	l := &LoginLimiter{Max: 2, Window: time.Minute}
	now := time.Unix(1000, 0)
	if ok, _ := l.Allow("k", now); !ok {
		t.Fatal("awal")
	}
	if left := l.Fail("k", now); left != 1 {
		t.Fatalf("sisa: %d", left)
	}
	l.Fail("k", now.Add(10*time.Second))
	ok, retry := l.Allow("k", now.Add(20*time.Second))
	if ok || retry != 40 {
		t.Fatalf("dibatasi: %v %d", ok, retry)
	}
	if ok, _ := l.Allow("lain", now); !ok {
		t.Fatal("kunci lain")
	}
	if ok, _ := l.Allow("k", now.Add(61*time.Second)); !ok {
		t.Fatal("jendela geser: percobaan pertama sudah lewat")
	}
	l.Reset("k")
	if ok, _ := l.Allow("k", now.Add(20*time.Second)); !ok {
		t.Fatal("reset")
	}
}
