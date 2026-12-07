package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Tingkat dampak.
const (
	SeveritySafe   = "safe"
	SeverityWarn   = "warn"
	SeverityDanger = "danger"
)

// Impact adalah satu dampak migrasi yang mudah dibaca (bentuknya sama dengan admin UI).
type Impact struct {
	Kind     string `json:"kind"` // create_table, drop_table, add_column, drop_column, alter_column, index, rule, metadata, other
	Table    string `json:"table"`
	Column   string `json:"column,omitempty"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Rows     *int64 `json:"rows,omitempty"`
	Severity string `json:"severity"`
}

// Conflict: nilai "sebelum" di file berbeda dengan isi database saat ini (mis. rule sudah
// diubah langsung di production). Perbedaan rule hanya peringatan; lainnya butuh --force.
type Conflict struct {
	Collection string `json:"collection"`
	Key        string `json:"key"` // name, type, fields, rules, indexes
	Expected   any    `json:"expected"`
	Actual     any    `json:"actual"`
	// Incoming: nilai yang akan ditulis file (untuk konflik rule).
	Incoming any    `json:"incoming,omitempty"`
	Severity string `json:"severity"`
	Message  string `json:"message,omitempty"`
}

// FilePreview adalah pratinjau satu file migrasi.
type FilePreview struct {
	File        string     `json:"file"`
	Status      string     `json:"status"` // pending, drift (sudah dijalankan tapi isinya berubah)
	Summary     string     `json:"summary,omitempty"`
	Destructive bool       `json:"destructive"`
	Impacts     []Impact   `json:"impacts"`
	Conflicts   []Conflict `json:"conflicts"`
	// DryRun: hasil menjalankan file di transaksi yang di-ROLLBACK.
	DryRun string `json:"dryRun"` // ok, failed, skipped (file sebelumnya gagal), not_run (drift)
	Error  string `json:"error,omitempty"`
}

// Report adalah pratinjau semua migrasi yang belum dijalankan.
type Report struct {
	Files []FilePreview `json:"files"`
	// Blocked: ada file yang akan gagal, drift, atau konflik non-rule (butuh --force).
	Blocked bool `json:"blocked"`
}

// Preview menghitung dampak migrasi yang belum dijalankan tanpa mengubah apa pun: analisis
// DDL dengan jumlah baris dari data saat ini, perbandingan metadata "sebelum" dengan
// _collections, lalu dry-run semua file berurutan di satu transaksi yang selalu di-ROLLBACK.
func Preview(ctx context.Context, pool *pgxpool.Pool, migs []Migration) (*Report, error) {
	return preview(ctx, pool, migs)
}

type beginner interface {
	Begin(context.Context) (pgx.Tx, error)
}

func preview(ctx context.Context, db beginner, migs []Migration) (*Report, error) {
	rep := &Report{Files: []FilePreview{}}
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Pratinjau tidak boleh menahan tabel production lama-lama.
	for _, stmt := range []string{`SET LOCAL lock_timeout = '3s'`, `SET LOCAL statement_timeout = '60s'`} {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return nil, err
		}
	}
	if err := EnsureTable(ctx, tx); err != nil {
		return nil, err
	}
	applied, err := Applied(ctx, tx)
	if err != nil {
		return nil, err
	}

	failed := false
	for _, m := range migs {
		prev, done := applied[m.Name]
		if done && prev == m.Checksum() {
			continue
		}
		fp := FilePreview{File: m.Name, Status: "pending", Impacts: []Impact{}, Conflicts: []Conflict{}}
		fp.Summary, fp.Destructive = headerInfo(m.SQL)
		meta, err := ParseMetadata(m.SQL)
		if err != nil {
			fp.DryRun, fp.Error = "failed", err.Error()
			rep.Blocked, failed = true, true
			rep.Files = append(rep.Files, fp)
			continue
		}
		// Analisis dihitung terhadap kondisi database pada titik ini di dry-run, jadi file
		// berikutnya melihat hasil file sebelumnya.
		fp.Impacts = append(fp.Impacts, analyzeDDL(ctx, tx, m.SQL)...)
		conflicts, metaImpacts := compareMetadata(ctx, tx, meta)
		fp.Conflicts = append(fp.Conflicts, conflicts...)
		fp.Impacts = append(fp.Impacts, metaImpacts...)
		for _, c := range conflicts {
			if c.Severity == SeverityDanger {
				rep.Blocked = true
			}
		}
		for _, im := range fp.Impacts {
			if im.Severity == SeverityDanger {
				fp.Destructive = true
			}
		}
		switch {
		case done:
			fp.Status, fp.DryRun = "drift", "not_run"
			fp.Error = "File sudah dijalankan tetapi isinya berubah (checksum berbeda). Buat file migrasi baru, jangan ubah file lama."
			rep.Blocked = true
		case failed:
			fp.DryRun = "skipped"
		default:
			if err := dryRun(ctx, tx, m, meta); err != nil {
				fp.DryRun, fp.Error = "failed", err.Error()
				rep.Blocked, failed = true, true
			} else {
				fp.DryRun = "ok"
			}
		}
		rep.Files = append(rep.Files, fp)
	}
	return rep, nil
}

// dryRun menjalankan satu file di savepoint; savepoint dibatalkan bila gagal supaya
// transaksi tetap bisa dipakai untuk melaporkan file lain.
func dryRun(ctx context.Context, tx pgx.Tx, m Migration, meta []MetaChange) error {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	if _, err := sp.Exec(ctx, m.SQL); err != nil {
		_ = sp.Rollback(ctx)
		return err
	}
	if err := ApplyMetadata(ctx, sp, meta); err != nil {
		_ = sp.Rollback(ctx)
		return err
	}
	return sp.Commit(ctx) // RELEASE SAVEPOINT; transaksi luar tetap di-ROLLBACK
}

var headerSummary = regexp.MustCompile(`(?m)^-- summary: (.*)$`)
var headerDestructive = regexp.MustCompile(`(?m)^-- destructive: (true|false)$`)

func headerInfo(sql string) (string, bool) {
	var sum string
	if m := headerSummary.FindStringSubmatch(sql); m != nil {
		sum = m[1]
	}
	d := false
	if m := headerDestructive.FindStringSubmatch(sql); m != nil {
		d = m[1] == "true"
	}
	return sum, d
}

// Statements memecah SQL menjadi statement (komentar baris dibuang). Cukup untuk DDL buatan
// generator; tidak menangani titik koma di dalam string literal.
func Statements(sql string) []string {
	var lines []string
	for _, l := range strings.Split(sql, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "--") {
			lines = append(lines, l)
		}
	}
	var out []string
	for _, st := range strings.Split(strings.Join(lines, "\n"), ";") {
		if st = strings.TrimSpace(st); st != "" {
			out = append(out, st)
		}
	}
	return out
}

var (
	reCreateTable = regexp.MustCompile(`(?is)^CREATE TABLE (?:IF NOT EXISTS )?("?[\w]+"?)`)
	reDropTable   = regexp.MustCompile(`(?is)^DROP TABLE (?:IF EXISTS )?("?[\w]+"?)`)
	reAddColumn   = regexp.MustCompile(`(?is)^ALTER TABLE ("?[\w]+"?) ADD COLUMN (?:IF NOT EXISTS )?("?[\w]+"?)(.*)$`)
	reDropColumn  = regexp.MustCompile(`(?is)^ALTER TABLE ("?[\w]+"?) DROP COLUMN (?:IF EXISTS )?("?[\w]+"?)`)
	reSetNotNull  = regexp.MustCompile(`(?is)^ALTER TABLE ("?[\w]+"?) ALTER COLUMN ("?[\w]+"?) SET NOT NULL`)
	reAlterType   = regexp.MustCompile(`(?is)^ALTER TABLE ("?[\w]+"?) ALTER COLUMN ("?[\w]+"?) (?:SET DATA )?TYPE (.*)$`)
	reRenameCol   = regexp.MustCompile(`(?is)^ALTER TABLE ("?[\w]+"?) RENAME COLUMN ("?[\w]+"?) TO ("?[\w]+"?)`)
	reRenameTable = regexp.MustCompile(`(?is)^ALTER TABLE ("?[\w]+"?) RENAME TO ("?[\w]+"?)`)
	reIndex       = regexp.MustCompile(`(?is)^CREATE (UNIQUE )?INDEX (?:IF NOT EXISTS )?("?[\w]+"?) ON ("?[\w]+"?)`)
)

func unquote(s string) string { return strings.Trim(s, `"`) }

func quote(s string) string { return pgx.Identifier{s}.Sanitize() }

// count menjalankan query hitung; nil bila tabel/kolom belum ada.
func count(ctx context.Context, tx pgx.Tx, q string) *int64 {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return nil
	}
	defer func() { _ = sp.Rollback(ctx) }()
	var n int64
	if err := sp.QueryRow(ctx, q).Scan(&n); err != nil {
		return nil
	}
	return &n
}

func analyzeDDL(ctx context.Context, tx pgx.Tx, sql string) []Impact {
	var out []Impact
	rows := func(t string) *int64 { return count(ctx, tx, `SELECT count(*) FROM `+quote(t)) }
	for _, st := range Statements(sql) {
		oneLine := strings.Join(strings.Fields(st), " ")
		if m := reCreateTable.FindStringSubmatch(st); m != nil {
			t := unquote(m[1])
			out = append(out, Impact{Kind: "create_table", Table: t, Title: "Buat tabel " + t, Detail: "Tidak menyentuh data yang ada.", Severity: SeveritySafe})
		} else if m := reDropTable.FindStringSubmatch(st); m != nil {
			t := unquote(m[1])
			im := Impact{Kind: "drop_table", Table: t, Title: "Hapus tabel " + t, Detail: "Semua baris hilang permanen.", Rows: rows(t), Severity: SeverityDanger}
			if im.Rows != nil && *im.Rows == 0 {
				im.Detail, im.Severity = "Tabel kosong: tidak ada data yang hilang.", SeverityWarn
			}
			out = append(out, im)
		} else if m := reAddColumn.FindStringSubmatch(st); m != nil {
			t, c, rest := unquote(m[1]), unquote(m[2]), strings.ToUpper(m[3])
			notNull := strings.Contains(rest, "NOT NULL") && !strings.Contains(rest, "DEFAULT")
			n := rows(t)
			im := Impact{Kind: "add_column", Table: t, Column: c, Title: "Tambah kolom " + t + "." + c, Rows: n, Severity: SeveritySafe}
			switch {
			case notNull:
				im.Detail = "NOT NULL tanpa DEFAULT: gagal bila tabel sudah berisi."
				if n != nil && *n > 0 {
					im.Severity = SeverityDanger
				}
			case strings.Contains(rest, "DEFAULT"):
				im.Detail = "Baris lama diisi nilai DEFAULT."
			default:
				im.Detail = "Baris lama bernilai NULL."
			}
			out = append(out, im)
		} else if m := reDropColumn.FindStringSubmatch(st); m != nil {
			t, c := unquote(m[1]), unquote(m[2])
			filled := count(ctx, tx, `SELECT count(*) FROM `+quote(t)+` WHERE `+quote(c)+` IS NOT NULL`)
			im := Impact{Kind: "drop_column", Table: t, Column: c, Title: "Hapus kolom " + t + "." + c,
				Detail: "Isi kolom hilang permanen (baris yang terisi dihitung di sini).", Rows: filled, Severity: SeverityDanger}
			if filled != nil && *filled == 0 {
				im.Detail, im.Severity = "Kolom belum pernah diisi: tidak ada data yang hilang.", SeverityWarn
			}
			out = append(out, im)
		} else if m := reSetNotNull.FindStringSubmatch(st); m != nil {
			t, c := unquote(m[1]), unquote(m[2])
			nulls := count(ctx, tx, `SELECT count(*) FROM `+quote(t)+` WHERE `+quote(c)+` IS NULL`)
			im := Impact{Kind: "alter_column", Table: t, Column: c, Title: "Wajibkan kolom " + t + "." + c, Detail: "Kolom tidak boleh kosong lagi.", Rows: nulls, Severity: SeverityWarn}
			if nulls != nil && *nulls > 0 {
				im.Detail, im.Severity = fmt.Sprintf("%d baris masih kosong: migrasi akan gagal sampai diisi.", *nulls), SeverityDanger
			}
			out = append(out, im)
		} else if m := reAlterType.FindStringSubmatch(st); m != nil {
			t, c := unquote(m[1]), unquote(m[2])
			out = append(out, Impact{Kind: "alter_column", Table: t, Column: c, Title: "Ubah tipe " + t + "." + c,
				Detail: "Nilai lama dikonversi; nilai yang tidak bisa dikonversi membuat migrasi gagal. " + oneLine, Rows: rows(t), Severity: SeverityDanger})
		} else if m := reRenameCol.FindStringSubmatch(st); m != nil {
			t := unquote(m[1])
			out = append(out, Impact{Kind: "alter_column", Table: t, Column: unquote(m[2]), Title: "Ganti nama kolom " + t + "." + unquote(m[2]) + " → " + unquote(m[3]),
				Detail: "Data tetap; client yang memakai nama lama perlu diperbarui.", Severity: SeverityWarn})
		} else if m := reRenameTable.FindStringSubmatch(st); m != nil {
			t := unquote(m[1])
			out = append(out, Impact{Kind: "alter_column", Table: t, Title: "Ganti nama tabel " + t + " → " + unquote(m[2]),
				Detail: "Data tetap; endpoint REST ikut berganti nama.", Rows: rows(t), Severity: SeverityWarn})
		} else if m := reIndex.FindStringSubmatch(st); m != nil {
			t := unquote(m[3])
			im := Impact{Kind: "index", Table: t, Title: "Index " + unquote(m[2]), Detail: "Mempercepat query.", Rows: rows(t), Severity: SeveritySafe}
			if m[1] != "" {
				im.Detail, im.Severity = "Unik: gagal bila ada nilai ganda.", SeverityWarn
			}
			out = append(out, im)
		} else {
			if len(oneLine) > 160 {
				oneLine = oneLine[:160] + "…"
			}
			out = append(out, Impact{Kind: "other", Table: "—", Title: "Perintah lain", Detail: oneLine, Severity: SeverityWarn})
		}
	}
	return out
}

// currentState membaca kondisi collection saat ini (lewat id, lalu nama).
func currentState(ctx context.Context, tx pgx.Tx, id, name string) (map[string]json.RawMessage, bool) {
	var raw []byte
	err := tx.QueryRow(ctx, `SELECT jsonb_build_object('name', name, 'type', type, 'fields', fields, 'rules', rules, 'indexes', indexes)
		FROM _collections WHERE id::text = $1 OR (name = $2 AND NOT EXISTS (SELECT 1 FROM _collections WHERE id::text = $1)) LIMIT 1`, id, name).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) || err != nil {
		return nil, false
	}
	var m map[string]json.RawMessage
	_ = json.Unmarshal(raw, &m)
	return m, true
}

func canon(v any) string {
	b, _ := json.Marshal(v)
	var x any
	_ = json.Unmarshal(b, &x)
	b, _ = json.Marshal(x)
	return string(b)
}

func compareMetadata(ctx context.Context, tx pgx.Tx, meta []MetaChange) ([]Conflict, []Impact) {
	var conflicts []Conflict
	var impacts []Impact
	for _, m := range meta {
		oldName := m.Collection
		if m.Before != nil && m.Before.Name != "" {
			oldName = m.Before.Name
		}
		cur, exists := currentState(ctx, tx, m.ID, oldName)
		switch m.Op {
		case OpCreate:
			if exists {
				conflicts = append(conflicts, Conflict{Collection: m.Collection, Key: "collection", Expected: "belum ada", Actual: "sudah ada", Severity: SeverityDanger})
			}
		case OpDelete:
			if !exists {
				impacts = append(impacts, Impact{Kind: "metadata", Table: m.Collection, Title: "Metadata " + m.Collection, Detail: "Sudah tidak ada di _collections; dilewati.", Severity: SeverityWarn})
			}
		case OpUpdate:
			if !exists {
				conflicts = append(conflicts, Conflict{Collection: m.Collection, Key: "collection", Expected: "ada", Actual: "tidak ditemukan", Severity: SeverityDanger})
				continue
			}
			check := func(key string, expected any, present bool) {
				if !present {
					return
				}
				var actual any
				_ = json.Unmarshal(cur[key], &actual)
				if canon(expected) == canon(actual) {
					return
				}
				sev := SeverityDanger
				if key == "rules" {
					sev = SeverityWarn // rule boleh diubah langsung di production
				}
				conflicts = append(conflicts, Conflict{Collection: m.Collection, Key: key, Expected: expected, Actual: actual, Severity: sev})
			}
			b := m.Before
			if b == nil {
				continue
			}
			check("name", b.Name, b.Name != "")
			check("type", b.Type, b.Type != "")
			check("fields", b.Fields, b.Fields != nil)
			if b.Rules != nil {
				conflicts = append(conflicts, ruleConflicts(m, cur["rules"])...)
			}
			if b.Indexes != nil {
				check("indexes", *b.Indexes, true)
			}
			if a := m.After; a != nil && a.Rules != nil && b.Rules != nil {
				for _, op := range RuleOps {
					before, after := ruleText(b.Rules, op), ruleText(a.Rules, op)
					if before != after {
						impacts = append(impacts, Impact{Kind: "rule", Table: m.Collection, Column: op, Title: "Rule " + op,
							Detail: before + " → " + after, Severity: SeveritySafe})
					}
				}
			}
		}
	}
	return conflicts, impacts
}

// RuleOps adalah operasi rule dengan urutan tetap.
var RuleOps = []string{"list", "view", "create", "update", "delete"}

// ruleConflicts: rule di database (actual) berbeda dari "sebelum" di file, dan menjalankan
// file akan menimpanya (nilai file berbeda dari database). Biasanya karena rule diubah
// langsung di production. Dilaporkan per operasi sebagai peringatan; menjalankan file
// tetap butuh Force supaya perubahan production tidak hilang diam-diam.
func ruleConflicts(m MetaChange, current json.RawMessage) []Conflict {
	var actual map[string]*string
	_ = json.Unmarshal(current, &actual)
	after := m.Before.Rules
	if m.After != nil && m.After.Rules != nil {
		after = m.After.Rules
	}
	var out []Conflict
	for _, op := range RuleOps {
		exp, act, inc := ruleText(m.Before.Rules, op), textOf(actual[op]), ruleText(after, op)
		if act == exp || act == inc {
			continue
		}
		out = append(out, Conflict{
			Collection: m.Collection, Key: "rules." + op, Expected: exp, Actual: act, Incoming: inc, Severity: SeverityWarn,
			Message: fmt.Sprintf("Rule %s di database (%s) berbeda dari yang dikira file (%s) dan akan ditimpa menjadi %s.", op, act, exp, inc),
		})
	}
	return out
}

func textOf(v *string) string {
	if v == nil {
		return "kosong"
	}
	return *v
}

func ruleText(r interface{}, op string) string {
	b, _ := json.Marshal(r)
	var m map[string]*string
	_ = json.Unmarshal(b, &m)
	if v := m[op]; v != nil {
		return *v
	}
	return "kosong"
}
