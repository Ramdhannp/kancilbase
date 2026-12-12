package collections

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/jackc/pgx/v5"
)

// Mode lingkungan (sama dengan config.EnvDev / config.EnvProduction).
const (
	EnvDev        = "dev"
	EnvProduction = "production"
)

// SchemaSettingsKey adalah kunci di _settings untuk izin perubahan skema di production.
const SchemaSettingsKey = "schema"

// SchemaLockChangeKind menandai entri _logs saat izin perubahan skema di production diubah.
const SchemaLockChangeKind = "schema_lock_change"

// SchemaUnlockWarnings adalah peringatan yang harus diakui sebelum perubahan skema dari admin UI
// dibuka di production (PRD: "setting eksplisit dengan peringatan bahwa skema bisa berbeda
// antar-instance"). Server yang menyodorkannya, supaya klien mana pun menampilkan yang sama.
var SchemaUnlockWarnings = []string{
	"Perubahan langsung mengubah tabel produksi, tanpa file migrasi yang di-review.",
	"Skema bisa berbeda antar-instance dan dari folder migrasi di repositori; jalankan `kancil migrate snapshot` sesudahnya.",
	"Menghapus field atau collection menghapus data secara permanen.",
}

// UnlockConfirmationError: membuka perubahan skema di production ditolak karena peringatannya
// belum diakui. Tidak ada yang diubah.
type UnlockConfirmationError struct{ Warnings []string }

func (e *UnlockConfirmationError) Error() string {
	return "Membuka perubahan skema di production harus diakui secara eksplisit (confirm: true) setelah membaca peringatannya."
}

// SchemaLockState adalah status kunci perubahan skema saat ini.
type SchemaLockState struct {
	Env string `json:"env"`
	// Allowed: perubahan collection/field dari admin UI diizinkan sekarang.
	Allowed bool `json:"allowed"`
	// AllowInProduction: setting eksplisit di _settings (hanya berlaku di production).
	AllowInProduction bool       `json:"allowInProduction"`
	ChangedAt         *time.Time `json:"changedAt,omitempty"`
	ChangedBy         string     `json:"changedBy,omitempty"`
	// Reason: alasan yang diberikan pada perubahan izin terakhir (boleh kosong).
	Reason string `json:"reason,omitempty"`
	// UnlockWarnings: peringatan yang harus diakui untuk membuka kunci di production.
	UnlockWarnings []string `json:"unlockWarnings"`
}

type schemaSetting struct {
	AllowChangesInProduction bool       `json:"allowChangesInProduction"`
	ChangedAt                *time.Time `json:"changedAt,omitempty"`
	ChangedBy                string     `json:"changedBy,omitempty"`
	Reason                   string     `json:"reason,omitempty"`
}

func readSchemaSetting(ctx context.Context, q queryer) (schemaSetting, error) {
	var raw []byte
	var st schemaSetting
	err := q.QueryRow(ctx, `SELECT value FROM _settings WHERE key = $1`, SchemaSettingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	// Nilai rusak dibaca sebagai "tidak diizinkan": kunci production gagal tertutup.
	_ = json.Unmarshal(raw, &st)
	return st, nil
}

// env: mode lingkungan efektif. Env kosong = perilaku lama berdasarkan AllowSchemaChanges.
func (s *Service) env() string {
	switch s.Env {
	case EnvDev, EnvProduction:
		return s.Env
	}
	if s.AllowSchemaChanges {
		return EnvDev
	}
	return EnvProduction
}

// Mode mengembalikan mode lingkungan efektif: EnvDev atau EnvProduction.
func (s *Service) Mode() string { return s.env() }

// schemaChangesAllowed dibaca di transaksi perubahan (setelah lock migrasi), jadi izin yang
// dicabut saat request sedang menunggu tetap dihormati.
func (s *Service) schemaChangesAllowed(ctx context.Context, q queryer) (bool, error) {
	if s.Env == "" {
		return s.AllowSchemaChanges, nil
	}
	if s.Env == EnvDev {
		return true, nil
	}
	st, err := readSchemaSetting(ctx, q)
	return st.AllowChangesInProduction, err
}

// SchemaLock mengembalikan status kunci perubahan skema.
func (s *Service) SchemaLock(ctx context.Context) (SchemaLockState, error) {
	out := SchemaLockState{Env: s.env(), UnlockWarnings: SchemaUnlockWarnings}
	st, err := readSchemaSetting(ctx, s.Pool)
	if err != nil {
		return out, err
	}
	out.AllowInProduction, out.ChangedAt, out.ChangedBy, out.Reason = st.AllowChangesInProduction, st.ChangedAt, st.ChangedBy, st.Reason
	out.Allowed, err = s.schemaChangesAllowed(ctx, s.Pool)
	return out, err
}

// SetAllowInProduction menyimpan izin perubahan skema dari admin UI di production dan
// mencatatnya di _logs (level warn saat dibuka). Membuka izin hanya bisa dari server yang
// berjalan sebagai production: izin yang disimpan dari dev akan ikut terbawa ketika database
// itu dipulihkan atau disalin ke production dan diam-diam membuka kuncinya. Membuka juga harus
// diakui (confirmed) setelah membaca SchemaUnlockWarnings. Mengunci kembali selalu boleh dan
// tidak butuh pengakuan. actor.Reason (opsional) dan konteks request ikut tercatat di audit.
func (s *Service) SetAllowInProduction(ctx context.Context, allow, confirmed bool, actor Actor) (SchemaLockState, error) {
	if allow && s.env() != EnvProduction {
		return SchemaLockState{}, &schema.ValidationError{Field: "allowSchemaChangesInProduction",
			Message: "Izin ini hanya bisa dibuka dari server yang berjalan sebagai production (KANCIL_ENV=production). Di dev, skema selalu boleh diubah."}
	}
	if allow && !confirmed {
		return SchemaLockState{}, &UnlockConfirmationError{Warnings: SchemaUnlockWarnings}
	}
	reason := strings.TrimSpace(actor.Reason)
	if r := []rune(reason); len(r) > MaxReasonLength {
		reason = string(r[:MaxReasonLength])
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return SchemaLockState{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Lock migrasi: perubahan skema yang sedang berjalan selesai dulu dengan izin lama.
	if err := migrate.AcquireXactLock(ctx, tx, s.lockTimeout(), s.Pool); err != nil {
		return SchemaLockState{}, err
	}
	prev, err := readSchemaSetting(ctx, tx)
	if err != nil {
		return SchemaLockState{}, err
	}
	if prev.AllowChangesInProduction != allow {
		now := time.Now().UTC()
		st := schemaSetting{AllowChangesInProduction: allow, ChangedAt: &now, ChangedBy: actor.Display, Reason: reason}
		raw, _ := json.Marshal(st)
		if _, err := tx.Exec(ctx, `
			INSERT INTO _settings (key, value, updated_at) VALUES ($1, $2, now())
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, SchemaSettingsKey, raw); err != nil {
			return SchemaLockState{}, err
		}
		level, msg := "info", "Perubahan skema dari admin UI di production dikunci kembali"
		if allow {
			level, msg = "warn", "Perubahan skema dari admin UI di production diizinkan"
		}
		data, _ := json.Marshal(map[string]any{"kind": SchemaLockChangeKind, "action": "schema.lock.change", "allow": allow, "env": s.env(), "actor": actor.Display,
			"reason": reason, "userAgent": actor.UserAgent})
		var actorID any
		if actor.ID != "" {
			actorID = actor.ID
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO _logs (level, message, actor_collection, actor_id, method, path, ip, data)
			 VALUES ($1, $2, NULLIF($3, ''), $4::uuid, NULLIF($5, ''), NULLIF($6, ''), NULLIF($7, ''), $8)`,
			level, msg, actor.Collection, actorID, actor.Method, actor.Path, actor.IP, data); err != nil {
			return SchemaLockState{}, err
		}
		if _, err := tx.Exec(ctx, `SELECT pg_notify($1, '')`, SchemaChannel); err != nil {
			return SchemaLockState{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return SchemaLockState{}, err
	}
	return s.SchemaLock(ctx)
}
