package files

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/storage"
)

// Kunci _settings pengaturan penyimpanan (PRD 6.1). Kredensial S3 dan kunci HMAC URL tidak pernah di sini.
const (
	SettingStorageDriver     = "storage.driver"
	SettingStorageMaxSizeMB  = "storage.max_size_mb"
	SettingPostgresMaxSizeMB = "storage.postgres.max_size_mb"
	SettingS3Endpoint        = "storage.s3.endpoint"
	SettingS3Region          = "storage.s3.region"
	SettingS3Bucket          = "storage.s3.bucket"
	SettingS3Prefix          = "storage.s3.prefix"
	SettingS3PathStyle       = "storage.s3.path_style"
)

const (
	// DefaultStorageMaxSizeMB batas ukuran per berkas di seluruh instance bila belum diatur: batas atas field.
	DefaultStorageMaxSizeMB = schema.MaxFileSizeMB
	// DefaultPostgresMaxSizeMB batas driver Postgres (PRD 2.4: bawaan 5 MB).
	DefaultPostgresMaxSizeMB = storage.DefaultPostgresMaxSize >> 20
)

// S3Settings pengaturan S3 yang boleh disimpan di database (tanpa kredensial).
type S3Settings struct {
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	Prefix    string `json:"prefix"`
	PathStyle bool   `json:"pathStyle"`
}

// Complete: cukup untuk membuat driver (endpoint dan bucket terisi).
func (s S3Settings) Complete() bool { return s.Endpoint != "" && s.Bucket != "" }

// StorageSettings pengaturan penyimpanan berkas yang berlaku.
type StorageSettings struct {
	// Driver untuk upload baru. Berkas lama tetap dilayani driver yang tercatat di barisnya.
	Driver string `json:"driver"`
	// MaxSizeMB batas ukuran per berkas untuk semua field (field yang lebih besar dipotong ke sini).
	MaxSizeMB int `json:"maxSizeMB"`
	// PostgresMaxSizeMB batas ukuran per berkas untuk driver Postgres.
	PostgresMaxSizeMB int        `json:"postgresMaxSizeMB"`
	S3                S3Settings `json:"s3"`
}

// DefaultStorageSettings nilai bila `_settings` kosong.
func DefaultStorageSettings() StorageSettings {
	return StorageSettings{
		Driver: storage.DriverLocal, MaxSizeMB: DefaultStorageMaxSizeMB, PostgresMaxSizeMB: DefaultPostgresMaxSizeMB,
	}
}

// Querier dipenuhi pgx.Tx, *pgxpool.Pool, dan *pgx.Conn.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// LoadStorageSettings membaca setelan dari _settings. Nilai yang rusak atau di luar jangkauan diabaikan
// dan bawaan dipakai, supaya satu baris salah tidak mematikan penyimpanan; PATCH lewat API tidak
// pernah menulis nilai seperti itu.
func LoadStorageSettings(ctx context.Context, db Querier) (StorageSettings, error) {
	out := DefaultStorageSettings()
	rows, err := db.Query(ctx, `SELECT key, value FROM _settings WHERE key LIKE 'storage.%'`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var raw []byte
		if err := rows.Scan(&key, &raw); err != nil {
			return out, err
		}
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			continue
		}
		switch key {
		case SettingStorageDriver:
			if s, ok := v.(string); ok && knownDriver(s) {
				out.Driver = s
			}
		case SettingStorageMaxSizeMB:
			if n, ok := sizeMB(v); ok {
				out.MaxSizeMB = n
			}
		case SettingPostgresMaxSizeMB:
			if n, ok := sizeMB(v); ok {
				out.PostgresMaxSizeMB = n
			}
		case SettingS3Endpoint:
			out.S3.Endpoint = str(v)
		case SettingS3Region:
			out.S3.Region = str(v)
		case SettingS3Bucket:
			out.S3.Bucket = str(v)
		case SettingS3Prefix:
			out.S3.Prefix = str(v)
		case SettingS3PathStyle:
			if b, ok := v.(bool); ok {
				out.S3.PathStyle = b
			}
		}
	}
	return out, rows.Err()
}

func str(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func sizeMB(v any) (int, bool) {
	f, ok := v.(float64)
	if !ok || f != float64(int(f)) || int(f) < 1 || int(f) > schema.MaxFileSizeMB {
		return 0, false
	}
	return int(f), true
}

func knownDriver(s string) bool {
	return s == storage.DriverLocal || s == storage.DriverS3 || s == storage.DriverPostgres
}

// SettingsError kesalahan validasi setelan per bidang (HTTP 400).
type SettingsError struct {
	Field   string
	Message string
}

func (e *SettingsError) Error() string { return e.Message }

// Validate memeriksa bentuk setelan (bukan ketersediaan driver; itu tugas pemanggil yang menjalankan Check).
func (s StorageSettings) Validate() error {
	bad := func(field, format string, a ...any) error {
		return &SettingsError{Field: field, Message: fmt.Sprintf(format, a...)}
	}
	if !knownDriver(s.Driver) {
		return bad("driver", "Driver harus %s, %s, atau %s.", storage.DriverLocal, storage.DriverS3, storage.DriverPostgres)
	}
	if s.MaxSizeMB < 1 || s.MaxSizeMB > schema.MaxFileSizeMB {
		return bad("maxSizeMB", "Isi angka 1–%d MB.", schema.MaxFileSizeMB)
	}
	if s.PostgresMaxSizeMB < 1 || s.PostgresMaxSizeMB > schema.MaxFileSizeMB {
		return bad("postgresMaxSizeMB", "Isi angka 1–%d MB.", schema.MaxFileSizeMB)
	}
	if s.S3.Endpoint != "" {
		if _, err := storage.NewS3(storage.S3Config{Endpoint: s.S3.Endpoint, Bucket: "valid-bucket", AccessKey: "x", SecretKey: "x"}); err != nil {
			return bad("s3.endpoint", "Endpoint tidak valid: gunakan URL seperti https://s3.ap-southeast-1.amazonaws.com atau http://minio:9000 tanpa path.")
		}
	}
	if s.S3.Bucket != "" && !validBucket(s.S3.Bucket) {
		return bad("s3.bucket", "Nama bucket 3–63 karakter: huruf kecil, angka, titik, atau tanda hubung.")
	}
	if len(s.S3.Region) > 64 || strings.ContainsAny(s.S3.Region, " /\\") {
		return bad("s3.region", "Region tidak valid.")
	}
	if s.S3.Prefix != "" {
		p := strings.TrimSuffix(s.S3.Prefix, "/")
		if len(s.S3.Prefix) > 200 || storage.ValidKey(p) != nil {
			return bad("s3.prefix", "Prefix tidak valid: tanpa “..”, diawali “/”, atau karakter kontrol; maksimal 200 karakter.")
		}
	}
	if s.Driver == storage.DriverS3 && !s.S3.Complete() {
		return bad("s3", "Endpoint dan bucket S3 wajib diisi sebelum memilih driver s3.")
	}
	return nil
}

func validBucket(b string) bool {
	if len(b) < 3 || len(b) > 63 {
		return false
	}
	for i := 0; i < len(b); i++ {
		c := b[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '-') {
			return false
		}
	}
	return b[0] != '.' && b[0] != '-' && b[len(b)-1] != '.' && b[len(b)-1] != '-'
}

// SaveStorageSettings menulis semua kunci setelan dalam transaksi pemanggil.
func SaveStorageSettings(ctx context.Context, tx pgx.Tx, s StorageSettings) error {
	for k, v := range map[string]any{
		SettingStorageDriver: s.Driver, SettingStorageMaxSizeMB: s.MaxSizeMB, SettingPostgresMaxSizeMB: s.PostgresMaxSizeMB,
		SettingS3Endpoint: s.S3.Endpoint, SettingS3Region: s.S3.Region, SettingS3Bucket: s.S3.Bucket,
		SettingS3Prefix: s.S3.Prefix, SettingS3PathStyle: s.S3.PathStyle,
	} {
		raw, _ := json.Marshal(v)
		if _, err := tx.Exec(ctx, `INSERT INTO _settings (key, value, updated_at) VALUES ($1, $2, now())
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, k, raw); err != nil {
			return err
		}
	}
	return nil
}

// CapMB batas ukuran per berkas (MB) yang berlaku untuk upload baru di driver itu: yang terkecil dari
// batas global dan, bila driver Postgres, batas Postgres. Batas field bisa lebih kecil lagi.
func (s StorageSettings) CapMB(driver string) int {
	c := s.MaxSizeMB
	if driver == storage.DriverPostgres && s.PostgresMaxSizeMB < c {
		c = s.PostgresMaxSizeMB
	}
	return c
}
