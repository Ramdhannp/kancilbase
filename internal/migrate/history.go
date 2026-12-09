package migrate

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Status satu file migrasi pada riwayat gabungan folder migrasi + _migrations.
const (
	StatusApplied = "applied" // tercatat, checksum sama dengan isi file sekarang
	StatusPending = "pending" // ada di folder, belum tercatat
	StatusChanged = "changed" // tercatat, tetapi isi file berubah sejak dijalankan
	StatusMissing = "missing" // tercatat, tetapi file tidak ada di folder
)

// Scope membedakan migrasi proyek (folder pengguna) dari migrasi tabel sistem (ikut binary).
const (
	ScopeProject = "project"
	ScopeSystem  = "system"
)

// HistoryEntry satu baris riwayat migrasi untuk admin UI.
type HistoryEntry struct {
	Name             string     `json:"name"`
	Scope            string     `json:"scope"`
	Status           string     `json:"status"`
	RecordedChecksum string     `json:"recordedChecksum,omitempty"`
	CurrentChecksum  string     `json:"currentChecksum,omitempty"`
	AppliedAt        *time.Time `json:"appliedAt,omitempty"`
	AppliedVia       string     `json:"appliedVia,omitempty"`
	DurationMs       *int       `json:"durationMs,omitempty"`
	AppliedBy        *Applier   `json:"appliedBy,omitempty"`
}

// Applier pelaku migrasi yang dijalankan lewat admin. Email hanya terisi untuk superuser.
type Applier struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	Email      string `json:"email,omitempty"`
}

type recorded struct {
	checksum string
	at       time.Time
	via      string
	duration *int
	by       *Applier
}

// History menggabungkan file migrasi (proyek dan sistem) dengan isi _migrations: satu entri per
// nama, terurut menurut nama. Entri sistem hanya memakai status applied/pending/changed karena
// filenya ikut binary; "missing" hanya untuk entri proyek. Hanya membaca database.
func History(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, project []Migration) ([]HistoryEntry, error) {
	rows, err := q.Query(ctx, `
		SELECT m.file, m.checksum, m.applied_at, m.applied_via, m.duration_ms,
		       m.applied_by_collection, m.applied_by_id::text, su.email
		FROM _migrations m
		LEFT JOIN _superusers su ON m.applied_by_collection = '_superusers' AND su.id = m.applied_by_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	have := map[string]recorded{}
	for rows.Next() {
		var file string
		var r recorded
		var col, id, email *string
		if err := rows.Scan(&file, &r.checksum, &r.at, &r.via, &r.duration, &col, &id, &email); err != nil {
			return nil, err
		}
		if col != nil && id != nil {
			r.by = &Applier{Collection: *col, ID: *id}
			if email != nil {
				r.by.Email = *email
			}
		}
		have[file] = r
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var out []HistoryEntry
	seen := map[string]bool{}
	add := func(m Migration) {
		seen[m.Name] = true
		e := HistoryEntry{Name: m.Name, Scope: scopeOf(m.Name), CurrentChecksum: m.Checksum(), Status: StatusPending}
		if r, ok := have[m.Name]; ok {
			fill(&e, r)
			e.Status = StatusApplied
			if r.checksum != e.CurrentChecksum {
				e.Status = StatusChanged
			}
		}
		out = append(out, e)
	}
	for _, m := range System() {
		add(m)
	}
	for _, m := range project {
		if strings.HasPrefix(m.Name, "system/") {
			continue // nama yang dicadangkan untuk migrasi sistem
		}
		add(m)
	}
	for name, r := range have {
		if seen[name] || strings.HasPrefix(name, "system/") {
			continue
		}
		e := HistoryEntry{Name: name, Scope: ScopeProject, Status: StatusMissing}
		fill(&e, r)
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func scopeOf(name string) string {
	if strings.HasPrefix(name, "system/") {
		return ScopeSystem
	}
	return ScopeProject
}

func fill(e *HistoryEntry, r recorded) {
	at := r.at
	e.RecordedChecksum, e.AppliedAt, e.AppliedVia, e.DurationMs, e.AppliedBy = r.checksum, &at, r.via, r.duration, r.by
}
