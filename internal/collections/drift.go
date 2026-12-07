package collections

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/jackc/pgx/v5"
)

// RuleDriftItem adalah drift rule beserta perubahan terakhir yang tercatat di _logs.
type RuleDriftItem struct {
	migrate.RuleDrift
	ChangedBy string     `json:"changedBy,omitempty"`
	ChangedAt *time.Time `json:"changedAt,omitempty"`
	Env       string     `json:"env,omitempty"`
	Reason    string     `json:"reason,omitempty"`
}

// RuleDrift membandingkan rule di database dengan hasil file migrasi migs. Drift wajar
// terjadi bila rule diubah langsung di production; menjalankan migrasi berikutnya yang
// menyentuh collection itu akan memunculkan konflik rule (butuh Force).
func (s *Service) RuleDrift(ctx context.Context, migs []migrate.Migration) ([]RuleDriftItem, error) {
	base, err := migrate.Baseline(migs)
	if err != nil {
		return nil, err
	}
	current, err := list(ctx, s.Pool)
	if err != nil {
		return nil, err
	}
	out := []RuleDriftItem{}
	for _, d := range migrate.RuleDrifts(base, current) {
		item := RuleDriftItem{RuleDrift: d}
		var raw []byte
		var at time.Time
		err := s.Pool.QueryRow(ctx, `
			SELECT data, created_at FROM _logs
			WHERE data ->> 'kind' = $1 AND data ->> 'collection' = $2 AND data ->> 'op' = $3
			ORDER BY created_at DESC, id DESC LIMIT 1`, RuleChangeKind, d.Collection, d.Op).Scan(&raw, &at)
		switch {
		case err == nil:
			var last struct {
				Actor  string `json:"actor"`
				Env    string `json:"env"`
				Reason string `json:"reason"`
			}
			_ = json.Unmarshal(raw, &last)
			item.ChangedBy, item.Env, item.Reason, item.ChangedAt = last.Actor, last.Env, last.Reason, &at
		case !errors.Is(err, pgx.ErrNoRows):
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}

// WarnRuleDrift dipanggil saat startup (setting warnRuleDrift): setiap drift dicatat
// sebagai peringatan, bukan error, supaya server tetap berjalan.
func (s *Service) WarnRuleDrift(ctx context.Context, migs []migrate.Migration) ([]RuleDriftItem, error) {
	items, err := s.RuleDrift(ctx, migs)
	if err != nil {
		return nil, err
	}
	for _, d := range items {
		attrs := []any{"collection", d.Collection, "op", d.Op, "file", d.InFiles, "database", d.InDatabase}
		if d.ChangedBy != "" {
			attrs = append(attrs, "changedBy", d.ChangedBy)
		}
		s.logger().Log(ctx, slog.LevelWarn, "rule di database berbeda dari file migrasi; buat snapshot agar tercatat", attrs...)
	}
	return items, nil
}
