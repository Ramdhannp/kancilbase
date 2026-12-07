package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
)

// SecretSettingKey kunci _settings tempat secret JWT disimpan. Kunci berawalan "_" bersifat
// internal: endpoint setelan tidak boleh menampilkannya.
const SecretSettingKey = "_jwt_secret"

// LoadOrCreateSecret mengambil secret JWT bersama dari _settings, atau membuatnya sekali bila
// belum ada. Semua instance memakai secret yang sama, jadi token dari satu instance berlaku di
// instance lain tanpa konfigurasi tambahan.
func LoadOrCreateSecret(ctx context.Context, db DB) ([]byte, error) {
	var raw [48]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	fresh := base64.RawStdEncoding.EncodeToString(raw[:])
	if _, err := db.Exec(ctx, `INSERT INTO _settings (key, value) VALUES ($1, to_jsonb($2::text)) ON CONFLICT (key) DO NOTHING`,
		SecretSettingKey, fresh); err != nil {
		return nil, err
	}
	var stored string
	if err := db.QueryRow(ctx, `SELECT value #>> '{}' FROM _settings WHERE key = $1`, SecretSettingKey).Scan(&stored); err != nil {
		return nil, err
	}
	secret, err := base64.RawStdEncoding.DecodeString(stored)
	if err != nil || len(secret) < 32 {
		return nil, errors.New("auth: secret JWT di _settings rusak")
	}
	return secret, nil
}
