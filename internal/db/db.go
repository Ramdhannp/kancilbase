// Package db membuka koneksi PostgreSQL (pgxpool) dan memastikan versinya didukung.
package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// MinServerVersion adalah versi PostgreSQL minimum (gen_random_uuid() bawaan).
const MinServerVersion = 140000

// Open membuat pool koneksi dan memeriksa versi server.
func Open(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	if databaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL belum diisi")
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("konfigurasi DATABASE_URL tidak valid: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("tidak bisa terhubung ke PostgreSQL: %w", err)
	}
	if err := CheckVersion(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// CheckVersion menolak PostgreSQL di bawah versi 14 dengan pesan yang jelas.
func CheckVersion(ctx context.Context, pool *pgxpool.Pool) error {
	var num int
	if err := pool.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&num); err != nil {
		return fmt.Errorf("gagal membaca versi PostgreSQL: %w", err)
	}
	if num < MinServerVersion {
		return fmt.Errorf("KancilBase butuh PostgreSQL 14 atau lebih baru (terdeteksi %d.%d)", num/10000, num%10000)
	}
	return nil
}
