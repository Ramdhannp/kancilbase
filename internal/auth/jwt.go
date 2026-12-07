package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Error access token. Keduanya berarti 401.
var (
	ErrTokenInvalid = errors.New("auth: token tidak valid")
	ErrTokenExpired = errors.New("auth: token kedaluwarsa")
)

// Claims isi access token. Token selalu terikat ke satu sesi (sid) sehingga ikut mati bila
// sesinya dicabut.
type Claims struct {
	Subject    string `json:"sub"`
	Collection string `json:"col"`
	SessionID  string `json:"sid"`
	Type       string `json:"typ"`
	IssuedAt   int64  `json:"iat"`
	ExpiresAt  int64  `json:"exp"`
	// ID acak per token (jti), supaya dua token yang terbit di detik yang sama tetap berbeda.
	ID string `json:"jti,omitempty"`
}

// TokenAccess nilai klaim typ untuk access token.
const TokenAccess = "access"

var jwtHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))

// NewAccessClaims klaim access token untuk sesi s, berlaku AccessTTL sejak now.
func NewAccessClaims(s *Session, now time.Time) Claims {
	var jti [9]byte
	_, _ = rand.Read(jti[:])
	return Claims{Subject: s.RecordID, Collection: s.Collection, SessionID: s.ID, Type: TokenAccess,
		IssuedAt: now.Unix(), ExpiresAt: now.Add(AccessTTL).Unix(), ID: base64.RawURLEncoding.EncodeToString(jti[:])}
}

// SignToken membuat JWT HS256.
func SignToken(secret []byte, c Claims) (string, error) {
	if len(secret) < 32 {
		return "", errors.New("auth: secret JWT minimal 32 byte")
	}
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	unsigned := jwtHeader + "." + base64.RawURLEncoding.EncodeToString(payload)
	return unsigned + "." + sign(secret, unsigned), nil
}

// ParseToken memverifikasi tanda tangan, algoritma (hanya HS256), tipe, dan masa berlaku.
func ParseToken(secret []byte, token string, now time.Time) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || len(secret) == 0 {
		return nil, ErrTokenInvalid
	}
	head, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, ErrTokenInvalid
	}
	var h struct {
		Alg string `json:"alg"`
	}
	if json.Unmarshal(head, &h) != nil || h.Alg != "HS256" {
		return nil, ErrTokenInvalid
	}
	if !hmac.Equal([]byte(sign(secret, parts[0]+"."+parts[1])), []byte(parts[2])) {
		return nil, ErrTokenInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, ErrTokenInvalid
	}
	var c Claims
	if json.Unmarshal(raw, &c) != nil || c.Type != TokenAccess || c.Subject == "" || c.Collection == "" || c.SessionID == "" {
		return nil, ErrTokenInvalid
	}
	if now.Unix() >= c.ExpiresAt {
		return &c, ErrTokenExpired
	}
	return &c, nil
}

func sign(secret []byte, data string) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(data))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
