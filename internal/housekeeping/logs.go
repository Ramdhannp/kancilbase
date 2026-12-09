package housekeeping

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Setelan retensi _logs (PRD FR-19, V04-01).
const (
	// SettingLogRetentionDays kunci _settings: umur maksimum baris _logs dalam hari.
	SettingLogRetentionDays = "logs.retention_days"
	// DefaultLogRetentionDays masa simpan bawaan bila setelan belum ada atau rusak.
	DefaultLogRetentionDays = 30
	// MinLogRetentionDays batas bawah setelan; 0 berarti simpan selamanya.
	MinLogRetentionDays = 1
	// MaxLogRetentionDays batas atas: sepuluh tahun sudah berarti "praktis selamanya".
	MaxLogRetentionDays = 3650
)

// LogRetentionDays masa simpan _logs yang berlaku. Nilai yang tidak ada, bukan bilangan bulat, atau di
// luar rentang dianggap rusak dan diganti bawaan, supaya setelan salah tidak menghapus semua log.
func LogRetentionDays(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}) (int, error) {
	var raw *string
	err := q.QueryRow(ctx, `SELECT value #>> '{}' FROM _settings WHERE key = $1`, SettingLogRetentionDays).Scan(&raw)
	if err == pgx.ErrNoRows || (err == nil && raw == nil) {
		return DefaultLogRetentionDays, nil
	}
	if err != nil {
		return 0, err
	}
	n, perr := strconv.Atoi(strings.TrimSpace(*raw))
	if perr != nil || n < 0 || n > MaxLogRetentionDays {
		return DefaultLogRetentionDays, nil
	}
	return n, nil
}

// ValidateLogRetentionDays: 0 (selamanya) atau MinLogRetentionDays..MaxLogRetentionDays.
func ValidateLogRetentionDays(days int) error {
	if days == 0 || (days >= MinLogRetentionDays && days <= MaxLogRetentionDays) {
		return nil
	}
	return fmt.Errorf("retentionDays harus 0 (simpan selamanya) atau %d–%d hari", MinLogRetentionDays, MaxLogRetentionDays)
}

// SaveLogRetentionDays menyimpan setelan (sudah divalidasi pemanggil).
func SaveLogRetentionDays(ctx context.Context, tx pgx.Tx, days int) error {
	val, _ := json.Marshal(days)
	_, err := tx.Exec(ctx, `INSERT INTO _settings (key, value) VALUES ($1, $2::jsonb)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, SettingLogRetentionDays, string(val))
	return err
}

// expiredLogs menghapus baris _logs yang lebih tua dari setelan retensi, per batch. 0 hari = simpan
// selamanya (langkah tidak melakukan apa pun). _rule_changes (riwayat rule permanen) tidak tersentuh:
// kolom log_id-nya hanya menjadi NULL.
func (h *Housekeeper) expiredLogs(ctx context.Context, r *Report) (int, error) {
	days, err := LogRetentionDays(ctx, h.Pool)
	if err != nil {
		return 0, err
	}
	if days == 0 {
		return 0, nil
	}
	return h.deleteBatches(ctx, r, `DELETE FROM _logs WHERE id IN (
			SELECT id FROM _logs WHERE created_at < now() - make_interval(days => $1) LIMIT $2)`, days)
}
