package collections

import (
	"context"
	"fmt"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
)

// StartupOptions mengatur pemeriksaan saat server dijalankan.
type StartupOptions struct {
	// WarnRuleDrift: bandingkan rule di database dengan file migrasi (setting warnRuleDrift).
	WarnRuleDrift bool
}

// StartupReport adalah hasil pemeriksaan startup. Semua temuan berupa peringatan: server
// tetap berjalan, dan laporan ini ditampilkan di admin UI.
type StartupReport struct {
	At  time.Time `json:"at"`
	Env string    `json:"env"`
	// RuleDriftChecked false bila pemeriksaan drift dimatikan atau gagal.
	RuleDriftChecked bool            `json:"ruleDriftChecked"`
	RuleDrift        []RuleDriftItem `json:"ruleDrift"`
	// Pending: file migrasi di folder yang belum dijalankan di database ini.
	Pending  []string `json:"pending"`
	Drifted  []string `json:"drifted"` // file yang sudah dijalankan tetapi isinya berubah
	Warnings []string `json:"warnings"`
}

// StartupCheck memeriksa folder migrasi terhadap database: file yang belum dijalankan,
// file yang berubah setelah dijalankan, dan (bila diaktifkan) rule yang berbeda dari file
// migrasi. Setiap temuan ditulis ke log sebagai warn. Error membaca folder atau database
// tidak menghentikan startup; ditulis sebagai peringatan di laporan.
func (s *Service) StartupCheck(ctx context.Context, migs []migrate.Migration, opts StartupOptions) *StartupReport {
	rep := &StartupReport{At: time.Now().UTC(), Env: s.env(), RuleDrift: []RuleDriftItem{}, Pending: []string{}, Drifted: []string{}, Warnings: []string{}}
	warn := func(msg string, attrs ...any) {
		rep.Warnings = append(rep.Warnings, msg)
		s.logger().Warn(msg, attrs...)
	}

	applied, err := appliedMigrations(ctx, s)
	if err != nil {
		warn("Gagal membaca _migrations: "+err.Error(), "err", err)
	} else {
		for _, m := range migs {
			sum, ok := applied[m.Name]
			switch {
			case !ok:
				rep.Pending = append(rep.Pending, m.Name)
			case sum != m.Checksum():
				rep.Drifted = append(rep.Drifted, m.Name)
			}
		}
		if n := len(rep.Pending); n > 0 {
			warn(fmt.Sprintf("%d file migrasi belum dijalankan. Jalankan `kancil migrate up` (pratinjau dulu dengan `kancil migrate preview`).", n), "files", rep.Pending)
		}
		if len(rep.Drifted) > 0 {
			warn("File migrasi yang sudah dijalankan isinya berubah. Kembalikan isinya dan buat file migrasi baru.", "files", rep.Drifted)
		}
	}

	if opts.WarnRuleDrift {
		items, err := s.WarnRuleDrift(ctx, migs)
		if err != nil {
			warn("Gagal memeriksa drift rule: "+err.Error(), "err", err)
		} else {
			rep.RuleDriftChecked = true
			rep.RuleDrift = items
			if len(items) > 0 {
				hint := "Buat snapshot migrasi di mesin dev supaya perubahan ini masuk file, atau kembalikan rule-nya."
				warn(fmt.Sprintf("%d rule di database berbeda dari file migrasi. %s", len(items), hint), "count", len(items))
			}
		}
	}
	return rep
}

func appliedMigrations(ctx context.Context, s *Service) (map[string]string, error) {
	var exists bool
	if err := s.Pool.QueryRow(ctx, `SELECT to_regclass('_migrations') IS NOT NULL`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return map[string]string{}, nil
	}
	return migrate.Applied(ctx, s.Pool)
}
