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

// Regex bentuk pernyataan utuh (satu nama, satu aksi), dipakai ReverseDDL di down.go.
var (
	reCreateTable = regexp.MustCompile(`(?is)^CREATE TABLE (?:IF NOT EXISTS )?("?[\w]+"?)`)
	reAddColumn   = regexp.MustCompile(`(?is)^ALTER TABLE ("?[\w]+"?) ADD COLUMN (?:IF NOT EXISTS )?("?[\w]+"?)(.*)$`)
	reRenameCol   = regexp.MustCompile(`(?is)^ALTER TABLE ("?[\w]+"?) RENAME COLUMN ("?[\w]+"?) TO ("?[\w]+"?)`)
	reRenameTable = regexp.MustCompile(`(?is)^ALTER TABLE ("?[\w]+"?) RENAME TO ("?[\w]+"?)`)
	reIndex       = regexp.MustCompile(`(?is)^CREATE (UNIQUE )?INDEX (?:IF NOT EXISTS )?("?[\w]+"?) ON ("?[\w]+"?)`)
)

// id: nama (boleh berskema dan/atau dikutip) tabel, kolom, atau index.
const id = `(?:"[^"]+"|\w+)(?:\.(?:"[^"]+"|\w+))?`

var (
	reStCreate       = regexp.MustCompile(`(?is)^CREATE (?:UNLOGGED |TEMP(?:ORARY)? )?TABLE (?:IF NOT EXISTS )?(` + id + `)`)
	reDropTable      = regexp.MustCompile(`(?is)^DROP TABLE (?:IF EXISTS )?(.*)$`)
	reDropOther      = regexp.MustCompile(`(?is)^DROP (SCHEMA|DATABASE|EXTENSION|TYPE|DOMAIN|MATERIALIZED VIEW|VIEW|SEQUENCE|FUNCTION|PROCEDURE|TRIGGER|ROLE|USER)\b`)
	reDropIndex      = regexp.MustCompile(`(?is)^DROP INDEX (?:CONCURRENTLY )?(?:IF EXISTS )?(.*)$`)
	reTruncate       = regexp.MustCompile(`(?is)^TRUNCATE (?:TABLE )?(?:ONLY )?(.*)$`)
	reDelete         = regexp.MustCompile(`(?is)^DELETE FROM (?:ONLY )?(` + id + `)(.*)$`)
	reUpdate         = regexp.MustCompile(`(?is)^UPDATE (?:ONLY )?(` + id + `)\s+SET\b`)
	reInsert         = regexp.MustCompile(`(?is)^INSERT INTO (` + id + `)`)
	reAlterTable     = regexp.MustCompile(`(?is)^ALTER TABLE (?:IF EXISTS )?(?:ONLY )?(` + id + `) (.*)$`)
	reActAdd         = regexp.MustCompile(`(?is)^ADD (?:COLUMN )?(?:IF NOT EXISTS )?(` + id + `)(.*)$`)
	reActDropCol     = regexp.MustCompile(`(?is)^DROP (?:COLUMN )?(?:IF EXISTS )?(` + id + `)\s*(?:CASCADE|RESTRICT)?$`)
	reActDropConstr  = regexp.MustCompile(`(?is)^DROP CONSTRAINT (?:IF EXISTS )?(` + id + `)`)
	reActNotNull     = regexp.MustCompile(`(?is)^ALTER (?:COLUMN )?(` + id + `) SET NOT NULL`)
	reActType        = regexp.MustCompile(`(?is)^ALTER (?:COLUMN )?(` + id + `) (?:SET DATA )?TYPE (.*)$`)
	reActRenameCol   = regexp.MustCompile(`(?is)^RENAME (?:COLUMN )?(` + id + `) TO (` + id + `)`)
	reActRenameTable = regexp.MustCompile(`(?is)^RENAME TO (` + id + `)`)
	reStIndex        = regexp.MustCompile(`(?is)^CREATE (UNIQUE )?INDEX (?:CONCURRENTLY )?(?:IF NOT EXISTS )?(` + id + `) ON (?:ONLY )?(` + id + `)`)
	reTrailing       = regexp.MustCompile(`(?is)\s+(?:RESTART IDENTITY|CONTINUE IDENTITY|CASCADE|RESTRICT)\b.*$`)
)

var (
	reAddConstraint = regexp.MustCompile(`(?is)^ADD (?:CONSTRAINT|PRIMARY|UNIQUE|FOREIGN|CHECK|EXCLUDE)\b`)
	reWhere         = regexp.MustCompile(`(?is)\bWHERE\b`)
)

// ref adalah nama objek: name untuk ditampilkan (tanpa skema dan kutip) dan sql untuk dipakai
// di query hitung (berkutip, skema dipertahankan).
type ref struct{ name, sql string }

func mkRef(s string) ref {
	parts := strings.Split(strings.TrimSpace(s), ".")
	// Titik di dalam nama berkutip tidak didukung; id di atas tidak mengizinkannya.
	for i, p := range parts {
		parts[i] = unquote(p)
	}
	return ref{name: parts[len(parts)-1], sql: pgx.Identifier(parts).Sanitize()}
}

// refs memecah daftar nama dipisah koma ("a, public.b CASCADE") menjadi ref.
func refs(list string) []ref {
	list = reTrailing.ReplaceAllString(strings.TrimSpace(list), "")
	var out []ref
	for _, part := range splitTop(list) {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, mkRef(part))
		}
	}
	return out
}

// splitTop memecah s pada koma di luar tanda kurung dan tanda kutip.
func splitTop(s string) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == ',' && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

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

// analyzeDDL menilai tiap statement terhadap data saat ini. Aturannya: apa pun yang bisa
// menghapus atau merusak data bertanda danger (tabel/kolom berisi, TRUNCATE, DELETE, DROP
// SCHEMA dan sejenisnya, perubahan tipe, NOT NULL pada kolom yang masih kosong), dan yang tidak
// dikenali bertanda warn. Pernyataan dengan beberapa nama (DROP TABLE a, b) atau beberapa aksi
// (ALTER TABLE t DROP COLUMN a, DROP COLUMN b) dinilai satu per satu. Jenis dampak dibatasi pada
// yang dikenal admin UI; DML dan DROP lain dilaporkan sebagai "other" dengan judul spesifik.
func analyzeDDL(ctx context.Context, tx pgx.Tx, sql string) []Impact {
	var out []Impact
	rows := func(t ref) *int64 { return count(ctx, tx, `SELECT count(*) FROM `+t.sql) }
	for _, st := range Statements(sql) {
		oneLine := strings.Join(strings.Fields(st), " ")
		short := oneLine
		if len(short) > 160 {
			short = short[:160] + "…"
		}
		switch {
		case reStCreate.MatchString(st):
			t := mkRef(reStCreate.FindStringSubmatch(st)[1])
			out = append(out, Impact{Kind: "create_table", Table: t.name, Title: "Buat tabel " + t.name, Detail: "Tidak menyentuh data yang ada.", Severity: SeveritySafe})
		case reDropTable.MatchString(st):
			for _, t := range refs(reDropTable.FindStringSubmatch(st)[1]) {
				im := Impact{Kind: "drop_table", Table: t.name, Title: "Hapus tabel " + t.name, Detail: "Semua baris hilang permanen.", Rows: rows(t), Severity: SeverityDanger}
				if im.Rows != nil && *im.Rows == 0 {
					im.Detail, im.Severity = "Tabel kosong: tidak ada data yang hilang.", SeverityWarn
				}
				out = append(out, im)
			}
		case reDropOther.MatchString(st):
			what := strings.ToLower(reDropOther.FindStringSubmatch(st)[1])
			out = append(out, Impact{Kind: "other", Table: "—", Title: "Hapus " + what, Detail: "Objek dan isinya bisa hilang permanen. " + short, Severity: SeverityDanger})
		case reDropIndex.MatchString(st):
			for _, ix := range refs(reDropIndex.FindStringSubmatch(st)[1]) {
				out = append(out, Impact{Kind: "index", Table: "—", Title: "Hapus index " + ix.name, Detail: "Data tetap; query yang memakai index ini bisa melambat.", Severity: SeverityWarn})
			}
		case reTruncate.MatchString(st):
			for _, t := range refs(reTruncate.FindStringSubmatch(st)[1]) {
				im := Impact{Kind: "other", Table: t.name, Title: "Kosongkan tabel " + t.name, Detail: "Semua baris hilang permanen.", Rows: rows(t), Severity: SeverityDanger}
				if im.Rows != nil && *im.Rows == 0 {
					im.Detail, im.Severity = "Tabel kosong: tidak ada data yang hilang.", SeverityWarn
				}
				out = append(out, im)
			}
		case reDelete.MatchString(st):
			m := reDelete.FindStringSubmatch(st)
			t := mkRef(m[1])
			im := Impact{Kind: "other", Table: t.name, Title: "Hapus baris dari " + t.name, Rows: rows(t), Severity: SeverityDanger}
			if reWhere.MatchString(m[2]) {
				im.Detail = "Baris yang cocok dengan WHERE hilang permanen (jumlah di sini = seluruh baris tabel)."
			} else {
				im.Detail = "Semua baris hilang permanen."
			}
			if im.Rows != nil && *im.Rows == 0 {
				im.Detail, im.Severity = "Tabel kosong: tidak ada data yang hilang.", SeverityWarn
			}
			out = append(out, im)
		case reUpdate.MatchString(st):
			t := mkRef(reUpdate.FindStringSubmatch(st)[1])
			out = append(out, Impact{Kind: "other", Table: t.name, Title: "Ubah data " + t.name, Detail: "Nilai lama ditimpa; tidak bisa dikembalikan tanpa cadangan.", Rows: rows(t), Severity: SeverityWarn})
		case reInsert.MatchString(st):
			t := mkRef(reInsert.FindStringSubmatch(st)[1])
			out = append(out, Impact{Kind: "other", Table: t.name, Title: "Tambah data ke " + t.name, Detail: "Menambah baris; tidak menghapus data yang ada.", Severity: SeveritySafe})
		case reAlterTable.MatchString(st):
			m := reAlterTable.FindStringSubmatch(st)
			t := mkRef(m[1])
			unknown := false
			for _, act := range splitTop(m[2]) {
				act = strings.TrimSpace(act)
				if ims := alterAction(ctx, tx, t, act, oneLine, rows); ims != nil {
					out = append(out, ims...)
				} else {
					unknown = true
				}
			}
			if unknown {
				out = append(out, Impact{Kind: "other", Table: "—", Title: "Perintah lain", Detail: short, Severity: SeverityWarn})
			}
		case reStIndex.MatchString(st):
			m := reStIndex.FindStringSubmatch(st)
			t := mkRef(m[3])
			im := Impact{Kind: "index", Table: t.name, Title: "Index " + mkRef(m[2]).name, Detail: "Mempercepat query.", Rows: rows(t), Severity: SeveritySafe}
			if m[1] != "" {
				im.Detail, im.Severity = "Unik: gagal bila ada nilai ganda.", SeverityWarn
			}
			out = append(out, im)
		default:
			out = append(out, Impact{Kind: "other", Table: "—", Title: "Perintah lain", Detail: short, Severity: SeverityWarn})
		}
	}
	return out
}

// alterAction menilai satu aksi dari ALTER TABLE; nil bila aksinya tidak dikenali.
func alterAction(ctx context.Context, tx pgx.Tx, t ref, act, stmt string, rows func(ref) *int64) []Impact {
	switch {
	case reActAdd.MatchString(act) && !reAddConstraint.MatchString(act):
		m := reActAdd.FindStringSubmatch(act)
		c, rest := mkRef(m[1]).name, strings.ToUpper(m[2])
		notNull := strings.Contains(rest, "NOT NULL") && !strings.Contains(rest, "DEFAULT")
		n := rows(t)
		im := Impact{Kind: "add_column", Table: t.name, Column: c, Title: "Tambah kolom " + t.name + "." + c, Rows: n, Severity: SeveritySafe}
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
		return []Impact{im}
	case reActDropCol.MatchString(act):
		c := mkRef(reActDropCol.FindStringSubmatch(act)[1])
		filled := count(ctx, tx, `SELECT count(*) FROM `+t.sql+` WHERE `+quote(c.name)+` IS NOT NULL`)
		im := Impact{Kind: "drop_column", Table: t.name, Column: c.name, Title: "Hapus kolom " + t.name + "." + c.name,
			Detail: "Isi kolom hilang permanen (baris yang terisi dihitung di sini).", Rows: filled, Severity: SeverityDanger}
		if filled != nil && *filled == 0 {
			im.Detail, im.Severity = "Kolom belum pernah diisi: tidak ada data yang hilang.", SeverityWarn
		}
		return []Impact{im}
	case reActDropConstr.MatchString(act):
		n := mkRef(reActDropConstr.FindStringSubmatch(act)[1]).name
		return []Impact{{Kind: "alter_column", Table: t.name, Title: "Hapus constraint " + n, Detail: "Data tetap; aturan integritas data berkurang.", Severity: SeverityWarn}}
	case reActNotNull.MatchString(act):
		c := mkRef(reActNotNull.FindStringSubmatch(act)[1])
		nulls := count(ctx, tx, `SELECT count(*) FROM `+t.sql+` WHERE `+quote(c.name)+` IS NULL`)
		im := Impact{Kind: "alter_column", Table: t.name, Column: c.name, Title: "Wajibkan kolom " + t.name + "." + c.name, Detail: "Kolom tidak boleh kosong lagi.", Rows: nulls, Severity: SeverityWarn}
		if nulls != nil && *nulls > 0 {
			im.Detail, im.Severity = fmt.Sprintf("%d baris masih kosong: migrasi akan gagal sampai diisi.", *nulls), SeverityDanger
		}
		return []Impact{im}
	case reActType.MatchString(act):
		c := mkRef(reActType.FindStringSubmatch(act)[1]).name
		return []Impact{{Kind: "alter_column", Table: t.name, Column: c, Title: "Ubah tipe " + t.name + "." + c,
			Detail: "Nilai lama dikonversi; nilai yang tidak bisa dikonversi membuat migrasi gagal. " + stmt, Rows: rows(t), Severity: SeverityDanger}}
	case reActRenameCol.MatchString(act):
		m := reActRenameCol.FindStringSubmatch(act)
		from, to := mkRef(m[1]).name, mkRef(m[2]).name
		return []Impact{{Kind: "alter_column", Table: t.name, Column: from, Title: "Ganti nama kolom " + t.name + "." + from + " → " + to,
			Detail: "Data tetap; client yang memakai nama lama perlu diperbarui.", Severity: SeverityWarn}}
	case reActRenameTable.MatchString(act):
		return []Impact{{Kind: "alter_column", Table: t.name, Title: "Ganti nama tabel " + t.name + " → " + mkRef(reActRenameTable.FindStringSubmatch(act)[1]).name,
			Detail: "Data tetap; endpoint REST ikut berganti nama.", Rows: rows(t), Severity: SeverityWarn}}
	}
	return nil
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
