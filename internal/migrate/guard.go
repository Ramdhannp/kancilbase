package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrWouldFail: dry-run menunjukkan file migrasi akan gagal; tidak ada yang dijalankan.
var ErrWouldFail = errors.New("migrasi akan gagal")

// AnalyzeDDL menghitung dampak statement DDL terhadap data saat ini di tx, SEBELUM
// statement itu dijalankan (jumlah baris yang akan hilang, kolom yang masih kosong, dst).
func AnalyzeDDL(ctx context.Context, tx pgx.Tx, stmts ...string) []Impact {
	return analyzeDDL(ctx, tx, strings.Join(stmts, ";\n"))
}

// HasDanger: ada dampak yang bisa menghapus atau merusak data.
func HasDanger(impacts []Impact) bool {
	for _, im := range impacts {
		if im.Severity == SeverityDanger {
			return true
		}
	}
	return false
}

// ConfirmationRequired: perubahan destruktif ditolak karena belum dikonfirmasi. Tidak ada
// yang diubah. Files berisi pratinjau file yang butuh konfirmasi (atau --force untuk
// konflik metadata).
type ConfirmationRequired struct {
	Files []FilePreview `json:"files"`
}

func (e *ConfirmationRequired) Error() string {
	names := make([]string, len(e.Files))
	for i, f := range e.Files {
		names[i] = f.File
	}
	return "migrasi destruktif butuh konfirmasi: " + strings.Join(names, ", ")
}

// UpOptions mengatur pemeriksaan sebelum migrasi dijalankan.
type UpOptions struct {
	// Confirm berisi nama file destruktif yang sudah dikonfirmasi pengguna.
	Confirm []string
	// ConfirmAll mengonfirmasi semua file destruktif (mis. flag --yes di CI).
	ConfirmAll bool
	// Force menjalankan file walau metadata "sebelum" berbeda dengan database.
	Force bool
	// LockTimeout: batas menunggu migrasi lain; 0 = DefaultLockTimeout, <0 = tanpa batas.
	LockTimeout time.Duration
	// Via asal eksekusi untuk riwayat (ViaCLI atau ViaUI; kosong = ViaCLI) dan Actor pelakunya
	// bila lewat admin.
	Via   string
	Actor Actor
	// Env: mode server (dev/production) untuk jejak audit perubahan rule oleh file migrasi.
	Env string
}

func (o UpOptions) confirmed(name string) bool {
	if o.ConfirmAll {
		return true
	}
	for _, c := range o.Confirm {
		if c == name {
			return true
		}
	}
	return false
}

// needsGuard: alasan file harus ditahan, atau "" bila aman dijalankan.
func (o UpOptions) needsGuard(fp FilePreview) string {
	if fp.Destructive && !o.confirmed(fp.File) {
		return "destructive"
	}
	if !o.Force {
		for _, c := range fp.Conflicts {
			// Konflik rule hanya peringatan di pratinjau, tetapi menjalankan file akan menimpa
			// rule yang diubah langsung di database: butuh Force juga.
			if c.Severity == SeverityDanger || strings.HasPrefix(c.Key, "rules.") {
				return "conflict"
			}
		}
	}
	return ""
}

// UpChecked menjalankan migrasi pengguna dengan pengaman: setelah lock migrasi didapat,
// semua file pending dipratinjau dulu (dry-run). Bila ada file yang akan gagal, drift,
// destruktif tanpa konfirmasi, atau konflik metadata tanpa Force, tidak ada satu file pun
// yang dijalankan. Pemeriksaan diulang di transaksi tiap file.
func UpChecked(ctx context.Context, pool *pgxpool.Pool, migs []Migration, opts UpOptions) ([]string, error) {
	return up(ctx, pool, migs, runOptions{
		lockTimeout: opts.LockTimeout,
		via:         opts.Via,
		actor:       opts.Actor,
		env:         opts.Env,
		// Pratinjau berjalan di bawah lock yang sama dengan eksekusi, jadi tidak ada migrasi
		// lain yang bisa menyelip di antaranya.
		locked: func(ctx context.Context, conn *pgxpool.Conn) error {
			rep, err := preview(ctx, conn, migs)
			if err != nil {
				return err
			}
			var held []FilePreview
			for _, fp := range rep.Files {
				switch {
				case fp.Status == "drift":
					return fmt.Errorf("%w: %s", ErrChecksumMismatch, fp.File)
				case fp.DryRun == "failed":
					return fmt.Errorf("%w: %s: %s", ErrWouldFail, fp.File, fp.Error)
				case opts.needsGuard(fp) != "":
					held = append(held, fp)
				}
			}
			if len(held) > 0 {
				return &ConfirmationRequired{Files: held}
			}
			return nil
		},
		// Diperiksa ulang di transaksi file: perubahan skema dari luar migrasi (mis. SQL
		// manual) tetap tertangkap.
		check: func(ctx context.Context, tx pgx.Tx, m Migration, meta []MetaChange) error {
			fp := FilePreview{File: m.Name}
			_, fp.Destructive = headerInfo(m.SQL)
			fp.Impacts = analyzeDDL(ctx, tx, m.SQL)
			fp.Conflicts, _ = compareMetadata(ctx, tx, meta)
			if HasDanger(fp.Impacts) {
				fp.Destructive = true
			}
			if opts.needsGuard(fp) != "" {
				return &ConfirmationRequired{Files: []FilePreview{fp}}
			}
			return logRuleOverwrites(ctx, tx, m.Name, fp.Conflicts)
		},
	})
}

// RuleOverwriteKind menandai entri _logs saat migrasi (dengan Force) menimpa rule yang
// berbeda di database.
const RuleOverwriteKind = "rule_overwritten"

// logRuleOverwrites mencatat rule yang ditimpa migrasi, di transaksi file yang sama.
func logRuleOverwrites(ctx context.Context, tx pgx.Tx, file string, conflicts []Conflict) error {
	for _, c := range conflicts {
		if !strings.HasPrefix(c.Key, "rules.") {
			continue
		}
		op := strings.TrimPrefix(c.Key, "rules.")
		data, _ := json.Marshal(map[string]any{
			"kind": RuleOverwriteKind, "action": "rule.overwrite", "collection": c.Collection, "op": op, "file": file,
			"before": c.Actual, "after": c.Incoming, "expected": c.Expected,
		})
		if _, err := tx.Exec(ctx,
			`INSERT INTO _logs (level, message, collection, data) VALUES ('warn', $1, $2, $3)`,
			fmt.Sprintf("Migrasi %s menimpa rule %s collection %s yang diubah di luar file migrasi", file, op, c.Collection), c.Collection, data); err != nil {
			return err
		}
	}
	return nil
}
