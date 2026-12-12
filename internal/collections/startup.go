package collections

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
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
	// PublicWrites: collection yang operasi tulisnya (create/update/delete) terbuka untuk siapa
	// pun, termasuk anonim. create di collection auth (pendaftaran) tidak dihitung. Di production
	// setiap temuan juga masuk Warnings dan log.
	PublicWrites []PublicWriteItem `json:"publicWrites"`
	Pending      []string          `json:"pending"`
	Drifted      []string          `json:"drifted"` // file yang sudah dijalankan tetapi isinya berubah
	// SchemaUnlocked: server production dengan perubahan skema dari admin UI yang sedang diizinkan.
	SchemaUnlocked bool `json:"schemaUnlocked"`
	// Missing: file yang tercatat di _migrations tetapi tidak ada di folder (folder tidak ikut ter-deploy).
	Missing  []string `json:"missing"`
	Warnings []string `json:"warnings"`
}

// PublicWriteItem adalah collection dengan operasi tulis publik.
type PublicWriteItem struct {
	Collection string   `json:"collection"`
	Ops        []string `json:"ops"`
}

// StartupCheck memeriksa folder migrasi terhadap database: file yang belum dijalankan,
// file yang berubah setelah dijalankan, dan (bila diaktifkan) rule yang berbeda dari file
// migrasi. Setiap temuan ditulis ke log sebagai warn. Error membaca folder atau database
// tidak menghentikan startup; ditulis sebagai peringatan di laporan.
func (s *Service) StartupCheck(ctx context.Context, migs []migrate.Migration, opts StartupOptions) *StartupReport {
	rep := &StartupReport{At: time.Now().UTC(), Env: s.env(), RuleDrift: []RuleDriftItem{}, PublicWrites: []PublicWriteItem{}, Pending: []string{}, Drifted: []string{}, Missing: []string{}, Warnings: []string{}}
	warn := func(msg string, attrs ...any) {
		rep.Warnings = append(rep.Warnings, msg)
		s.logger().Warn(msg, attrs...)
	}

	applied, err := appliedMigrations(ctx, s)
	if err != nil {
		warn("Gagal membaca _migrations: "+err.Error(), "err", err)
	} else {
		cmp := migrate.Compare(applied, migs)
		rep.Pending, rep.Missing = cmp.Pending, cmp.Missing
		for _, d := range cmp.Drifted {
			rep.Drifted = append(rep.Drifted, d.File)
		}
		if n := len(rep.Pending); n > 0 {
			warn(fmt.Sprintf("%d file migrasi belum dijalankan. Jalankan `kancil migrate up` (lihat daftarnya dulu dengan `kancil migrate status`).", n), "files", rep.Pending)
		}
		if len(rep.Drifted) > 0 {
			warn("File migrasi yang sudah dijalankan isinya berubah. Kembalikan isinya dan buat file migrasi baru.", "files", rep.Drifted)
		}
		if len(rep.Missing) > 0 {
			warn(fmt.Sprintf("%d file migrasi tercatat di _migrations tetapi tidak ada di folder migrasi. Pastikan folder migrations/ ikut ter-deploy di instance ini (atau arahkan --migrations-dir).", len(rep.Missing)), "files", rep.Missing)
		}
	}

	// Kunci skema di production terbuka: skema bisa berbeda antar-instance. Diingatkan di tiap
	// startup supaya izin yang lupa dikunci kembali tidak tersembunyi.
	if s.env() == EnvProduction {
		if lock, err := s.SchemaLock(ctx); err != nil {
			warn("Gagal membaca kunci perubahan skema: "+err.Error(), "err", err)
		} else if lock.Allowed {
			who := lock.ChangedBy
			if who == "" {
				who = "tidak diketahui"
			}
			rep.SchemaUnlocked = true
			warn("Perubahan skema dari admin UI di production sedang DIIZINKAN (dibuka oleh "+who+"). Skema bisa berbeda antar-instance; kunci kembali di Migrasi → Pengaturan mode bila tidak diperlukan.", "changedBy", lock.ChangedBy)
		}
	}

	if cols, err := list(ctx, s.Pool); err != nil {
		warn("Gagal membaca collection untuk memeriksa rule publik: "+err.Error(), "err", err)
	} else {
		for _, c := range cols {
			var ops []string
			for _, op := range LockStatus(c, nil).Public {
				if op == "list" || op == "view" || (op == "create" && c.Type == schema.TypeAuth) {
					continue
				}
				ops = append(ops, op)
			}
			if len(ops) == 0 {
				continue
			}
			rep.PublicWrites = append(rep.PublicWrites, PublicWriteItem{Collection: c.Name, Ops: ops})
			if s.env() == EnvProduction {
				warn(fmt.Sprintf("Collection %s terbuka untuk siapa pun (termasuk anonim) pada operasi tulis: %s.", c.Name, strings.Join(ops, ", ")),
					"collection", c.Name, "ops", ops)
			}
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
