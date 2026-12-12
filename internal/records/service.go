// Package records menjalankan CRUD record pada tabel collection dengan pagination,
// sort, pilihan kolom, dan expand relasi. Field hidden tidak pernah ikut dibaca.
package records

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// Record adalah satu baris dalam bentuk JSON.
type Record = map[string]any

var (
	// ErrNotFound: record tidak ada.
	ErrNotFound = errors.New("Record tidak ditemukan.")
	// ErrReferenced: record masih dirujuk lewat relation (foreign key).
	ErrReferenced = errors.New("Record masih dirujuk record lain. Hapus atau ubah record yang merujuk terlebih dahulu.")
	// ErrForbidden: rule operasi menolak (HTTP 403).
	ErrForbidden = errors.New("Rule menolak akses.")
)

// FieldErrors adalah kesalahan validasi per field (HTTP 400).
type FieldErrors map[string]string

func (e FieldErrors) Error() string {
	for _, k := range e.keys() {
		return e[k]
	}
	return "Data tidak valid."
}

func (e FieldErrors) keys() []string {
	keys := make([]string, 0, len(e))
	for k := range e {
		keys = append(keys, k)
	}
	sort.Strings(keys) // urutan stabil untuk pesan utama
	return keys
}

// Service menjalankan query record.
type Service struct {
	Pool *pgxpool.Pool
	// Hooks menjalankan JS hooks record (nil = tanpa hook).
	Hooks HookRunner
	// Files memasang/melepas berkas field file di transaksi record (nil = field file tidak bisa diisi).
	Files *files.Service
}

// Paging.
const (
	DefaultPerPage = 30
	MaxPerPage     = 500
)

// ListQuery adalah parameter list.
type ListQuery struct {
	Page    int
	PerPage int
	Sort    string
	Fields  []string
	Expand  []string
	// SkipTotal melewati hitung total (lebih cepat untuk tabel besar / infinite scroll):
	// totalItems dan totalPages bernilai -1.
	SkipTotal bool
}

// ListResult adalah format respons list: { page, perPage, totalItems, totalPages, items }.
// Halaman di luar jangkauan tetap 200 dengan items kosong dan metadata yang benar.
type ListResult struct {
	Page       int      `json:"page"`
	PerPage    int      `json:"perPage"`
	TotalItems int64    `json:"totalItems"`
	TotalPages int      `json:"totalPages"`
	Items      []Record `json:"items"`
}

// Alias adalah alias tabel collection di query baca; Cond dikompilasi terhadap alias ini.
const Alias = "t"

// Cond adalah potongan WHERE berparameter ($1..$n sesuai Args) untuk tabel beralias Alias,
// mis. hasil kompilasi rule akses digabung filter dari client.
type Cond struct {
	SQL  string
	Args []any
}

// All adalah kondisi tanpa batasan (superuser / internal).
var All = Cond{SQL: "TRUE"}

func (c Cond) none() bool { return strings.TrimSpace(c.SQL) == "FALSE" }

func (c Cond) sql() string {
	if strings.TrimSpace(c.SQL) == "" {
		return "TRUE"
	}
	return c.SQL
}

// param mengembalikan placeholder berikutnya setelah argumen kondisi.
func (c Cond) param(i int) string { return "$" + strconv.Itoa(len(c.Args)+i) }

// Expander memutuskan apakah relasi ke collection target boleh di-expand dan baris mana
// yang boleh terlihat (rule view collection target), serta menyediakan metadatanya.
type Expander func(ctx context.Context, relationTo string) (*schema.Collection, Cond, bool)

// ---- kolom ----

func visibleFields(c *schema.Collection) []schema.Field {
	var out []schema.Field
	for _, f := range c.Fields {
		if !f.Hidden {
			out = append(out, f)
		}
	}
	return out
}

func selectList(c *schema.Collection) string { return selectFields(c, visibleFields(c)) }

// selectFields menyusun daftar kolom SELECT untuk fields milik c (alias tabel: Alias). Field berkas
// banyak tidak punya kolom: nilainya array id berkas berurutan yang dirangkai dari _record_files.
func selectFields(c *schema.Collection, fields []schema.Field) string {
	if len(fields) == 0 {
		return "1 AS " + schema.Ident("_") // tidak ada kolom diminta: tetap satu baris per record
	}
	cols := make([]string, len(fields))
	for i, f := range fields {
		if f.Multi() {
			cols[i] = multiFilesExpr(c, f) + " AS " + schema.Ident(f.Name)
			continue
		}
		col := schema.Ident(f.Name)
		if f.Name == "id" || f.Type == schema.FieldRelation {
			col += "::text"
		}
		cols[i] = col + " AS " + schema.Ident(f.Name)
	}
	return strings.Join(cols, ", ")
}

// multiFilesExpr: subquery yang mengembalikan array JSON id berkas (berurutan) sebuah field berkas banyak.
// Nama collection dan field sudah lolos validasi nama (huruf kecil, angka, "_"), tetap di-escape.
func multiFilesExpr(c *schema.Collection, f schema.Field) string {
	lit := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	return `(SELECT COALESCE(jsonb_agg(rf.file_id::text ORDER BY rf.position), '[]'::jsonb) FROM _record_files rf WHERE rf.collection = ` +
		lit(c.Name) + ` AND rf.field = ` + lit(f.Name) + ` AND rf.record_id = ` + Alias + `.id)`
}

// applyMultiFiles mengisi field berkas banyak pada record hasil tulis dengan daftar yang baru disimpan
// (SELECT/RETURNING terjadi sebelum _record_files diselaraskan, jadi masih memuat daftar lama).
func applyMultiFiles(c *schema.Collection, rec Record, values map[string]any) {
	for _, f := range c.Fields {
		if !f.Multi() {
			continue
		}
		if v, ok := values[f.Name]; ok {
			rec[f.Name] = idList(v)
		}
	}
}

// idList menyalin daftar id berkas sebagai []any, bentuk yang sama dengan hasil SELECT.
func idList(v any) []any {
	list, _ := v.([]string)
	out := make([]any, len(list))
	for i, id := range list {
		out[i] = id
	}
	return out
}

func scanRecords(rows pgx.Rows) ([]Record, error) {
	defer rows.Close()
	descs := rows.FieldDescriptions()
	var out []Record
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		rec := make(Record, len(vals))
		for i, d := range descs {
			rec[d.Name] = vals[i]
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// IsUUID memeriksa format id record.
func IsUUID(s string) bool { return uuidPattern.MatchString(s) }

// ---- list ----

// MaxSortFields membatasi jumlah kolom pengurutan per request.
const MaxSortFields = 8

// ParseSort mengubah "-created_at,title" menjadi ORDER BY yang aman: "-" = turun, "+"/tanpa
// tanda = naik, beberapa kolom dipisah koma dan diterapkan berurutan. Hanya field yang
// terlihat (bukan hidden) yang boleh dipakai; "@random" mengacak urutan. Nilai kosong (null)
// selalu di akhir di kedua arah, dan id ditambahkan sebagai pemecah seri agar pagination stabil.
func ParseSort(c *schema.Collection, sort string) (string, error) {
	visible := map[string]bool{}
	for _, f := range visibleFields(c) {
		visible[f.Name] = f.HasColumn() // berkas banyak bukan kolom: tidak bisa dipakai mengurutkan
	}
	var current string // item sort yang sedang diperiksa, ikut dikirim di data.sort.item
	invalid := func(format string, a ...any) error {
		detail := map[string]any{"code": "invalid_sort"}
		if current != "" {
			detail["item"] = current
		}
		return &schema.ValidationError{Field: "sort", Message: fmt.Sprintf(format, a...), Detail: detail}
	}
	var parts []string
	seen := map[string]bool{}
	hasID, random := false, false
	for _, item := range strings.Split(sort, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		current = item
		dir := "ASC"
		if strings.HasPrefix(item, "-") {
			dir, item = "DESC", strings.TrimSpace(item[1:])
		} else if strings.HasPrefix(item, "+") {
			item = strings.TrimSpace(item[1:])
		}
		switch {
		case item == "":
			return "", invalid("Tanda “%s” harus diikuti nama field.", current)
		case strings.HasPrefix(item, "-") || strings.HasPrefix(item, "+"):
			return "", invalid("Tanda arah urutan hanya boleh satu: “%s”.", current)
		case strings.Contains(item, "."):
			return "", invalid("Mengurutkan lewat relasi (“%s”) belum didukung; urutkan dengan field collection ini.", item)
		}
		if item == "@random" {
			if random {
				return "", invalid("“@random” hanya boleh sekali.")
			}
			random = true
			parts = append(parts, "random()")
			continue
		}
		if !visible[item] {
			return "", invalid("Tidak bisa mengurutkan berdasarkan “%s”.", item)
		}
		if seen[item] {
			return "", invalid("Field “%s” disebut lebih dari sekali di sort.", item)
		}
		seen[item] = true
		if item == "id" {
			hasID = true
		}
		parts = append(parts, Alias+"."+schema.Ident(item)+" "+dir+" NULLS LAST")
	}
	if len(parts) > MaxSortFields {
		current = ""
		return "", invalid("Maksimal %d kolom pengurutan.", MaxSortFields)
	}
	if len(parts) == 0 {
		parts = append(parts, Alias+"."+schema.Ident("created_at")+" DESC")
	}
	if !hasID && !random {
		parts = append(parts, Alias+"."+schema.Ident("id")+" ASC") // tie-breaker agar pagination stabil
	}
	return strings.Join(parts, ", "), nil
}

// List mengambil satu halaman record yang memenuhi where (rule list + filter client).
// Baris yang tidak lolos tersaring diam-diam: hasilnya tetap 200 (keberadaan data tidak bocor).
func (s *Service) List(ctx context.Context, c *schema.Collection, q ListQuery, where Cond, expand Expander) (*ListResult, error) {
	if q.Page == 0 {
		q.Page = 1
	}
	if q.PerPage == 0 {
		q.PerPage = DefaultPerPage
	}
	if q.Page < 1 {
		return nil, &schema.ValidationError{Field: "page", Message: "page minimal 1."}
	}
	if q.PerPage < 1 || q.PerPage > MaxPerPage {
		return nil, &schema.ValidationError{Field: "perPage", Message: fmt.Sprintf("perPage harus 1–%d.", MaxPerPage)}
	}
	res := &ListResult{Page: q.Page, PerPage: q.PerPage, Items: []Record{}}
	if q.SkipTotal {
		res.TotalItems, res.TotalPages = -1, -1
	}
	// Ditolak rule list: kosong tanpa memeriksa sort/fields/expand, sama seperti filter, supaya
	// pemanggil tanpa akses tidak bisa menebak nama field dari pesan validasi.
	if where.none() {
		return res, nil
	}
	orderBy, err := ParseSort(c, q.Sort)
	if err != nil {
		return nil, err
	}
	proj, err := parseProjection(c, q.Fields, q.Expand)
	if err != nil {
		return nil, err
	}

	from := ` FROM ` + schema.Ident(c.Name) + ` ` + Alias + ` WHERE ` + where.sql()
	offset := int64(q.Page-1) * int64(q.PerPage)
	args := append(append([]any{}, where.Args...), q.PerPage, offset)
	var items []Record
	// Total dan isi halaman dibaca dari snapshot yang sama, jadi metadata selalu cocok dengan items.
	err = pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if !q.SkipTotal {
			if err := tx.QueryRow(ctx, `SELECT count(*)`+from, where.Args...).Scan(&res.TotalItems); err != nil {
				return err
			}
			if res.TotalItems == 0 || offset >= res.TotalItems {
				return nil // tidak perlu query halaman
			}
		}
		rows, err := tx.Query(ctx,
			`SELECT `+selectFields(c, proj.columns(c))+from+` ORDER BY `+orderBy+` LIMIT `+where.param(1)+` OFFSET `+where.param(2),
			args...)
		if err != nil {
			return err
		}
		items, err = scanRecords(rows)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := s.expand(ctx, c, items, proj.tree, proj, expand); err != nil {
		return nil, err
	}
	for _, it := range items {
		res.Items = append(res.Items, proj.apply(it))
	}
	if !q.SkipTotal {
		res.TotalPages = int(math.Ceil(float64(res.TotalItems) / float64(q.PerPage)))
	}
	return res, nil
}

// ---- view ----

// ViewQuery adalah parameter bentuk respons satu record (?fields=, ?expand=).
type ViewQuery struct {
	Fields []string
	Expand []string
}

// Get mengambil satu record berdasarkan id yang memenuhi where (rule view):
// SELECT ... WHERE id = $n AND <rule>. Tidak lolos = ErrNotFound (404).
func (s *Service) Get(ctx context.Context, c *schema.Collection, id string, where Cond, q ViewQuery, allow Expander) (Record, error) {
	proj, err := parseProjection(c, q.Fields, q.Expand)
	if err != nil {
		return nil, err
	}
	if !IsUUID(id) {
		return nil, ErrNotFound
	}
	if where.none() {
		return nil, ErrNotFound
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT `+selectFields(c, proj.columns(c))+` FROM `+schema.Ident(c.Name)+` `+Alias+` WHERE `+Alias+`.id = `+where.param(1)+` AND `+where.sql(),
		append(append([]any{}, where.Args...), id)...)
	if err != nil {
		return nil, err
	}
	items, err := scanRecords(rows)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrNotFound
	}
	if err := s.expand(ctx, c, items, proj.tree, proj, allow); err != nil {
		return nil, err
	}
	return proj.apply(items[0]), nil
}

// ---- tulis ----

var emailPattern = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

// writable menentukan field yang boleh diisi lewat API.
func writable(c *schema.Collection, f schema.Field, superuser bool) bool {
	switch {
	case f.Name == "id" || f.Name == "created_at" || f.Name == "updated_at" || f.Name == "password_hash":
		return false
	case !f.System:
		return true
	case c.Type == schema.TypeAuth && f.Name == "email":
		return true
	case c.Type == schema.TypeAuth && f.Name == "verified":
		return superuser
	}
	return false
}

// convert mengubah nilai JSON menjadi nilai SQL sesuai tipe field.
func convert(f schema.Field, v any) (any, string) {
	if v == nil {
		if f.Type == schema.FieldBool {
			return false, ""
		}
		return nil, ""
	}
	switch f.Type {
	case schema.FieldText:
		s, ok := v.(string)
		if !ok {
			return nil, "Harus berupa teks."
		}
		if f.Name == "email" {
			s = strings.TrimSpace(s)
			if s != "" && !emailPattern.MatchString(s) {
				return nil, "Format email tidak valid."
			}
		}
		if s == "" {
			return nil, ""
		}
		return s, ""
	case schema.FieldNumber:
		switch n := v.(type) {
		case float64:
			return n, ""
		case string:
			if n == "" {
				return nil, ""
			}
			if x, err := strconv.ParseFloat(n, 64); err == nil {
				return x, ""
			}
		}
		return nil, "Harus berupa angka."
	case schema.FieldBool:
		b, ok := v.(bool)
		if !ok {
			return nil, "Harus true atau false."
		}
		return b, ""
	case schema.FieldDate:
		s, ok := v.(string)
		if !ok {
			return nil, "Tanggal harus string RFC 3339."
		}
		if s == "" {
			return nil, ""
		}
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return nil, "Format tanggal tidak valid (RFC 3339)."
		}
		return t, ""
	case schema.FieldJSON:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, "JSON tidak valid."
		}
		return string(b), ""
	case schema.FieldRelation:
		s, ok := v.(string)
		if !ok {
			return nil, "Harus berupa id record."
		}
		if s == "" {
			return nil, ""
		}
		if !IsUUID(s) {
			return nil, "Id record tidak valid."
		}
		return s, ""
	case schema.FieldSelect:
		s, ok := v.(string)
		if !ok {
			return nil, "Harus berupa teks."
		}
		if s == "" {
			return nil, ""
		}
		for _, o := range f.Options {
			if o == s {
				return s, ""
			}
		}
		return nil, "Pilih salah satu opsi: " + strings.Join(f.Options, ", ") + "."
	case schema.FieldFile:
		if f.Multi() {
			return convertFileList(f, v)
		}
		s, ok := v.(string)
		if !ok {
			return nil, "Harus berupa id berkas hasil unggahan."
		}
		if s == "" {
			return nil, ""
		}
		id, ok := files.ParseID(s)
		if !ok {
			return nil, "Id berkas tidak valid. Unggah dulu lewat POST /api/files."
		}
		return id, ""
	}
	return nil, "Tipe field tidak dikenal."
}

// convertFileList memvalidasi nilai field berkas banyak: array id berkas hasil unggahan (urutannya
// dipertahankan). null atau [] mengosongkan field. Kepemilikan dan status berkas diperiksa saat
// dipasang (files.Service.Sync) di transaksi yang sama dengan penyimpanan record.
func convertFileList(f schema.Field, v any) (any, string) {
	if v == nil {
		return []string{}, ""
	}
	var raw []any
	switch x := v.(type) {
	case []any:
		raw = x
	case []string:
		for _, s := range x {
			raw = append(raw, s)
		}
	default:
		return nil, "Harus berupa array id berkas hasil unggahan."
	}
	if len(raw) > f.MaxFiles {
		return nil, fmt.Sprintf("Maksimal %d berkas.", f.MaxFiles)
	}
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, item := range raw {
		s, ok := item.(string)
		if !ok {
			return nil, "Setiap isi array harus berupa id berkas hasil unggahan."
		}
		id, ok := files.ParseID(s)
		if !ok {
			return nil, "Id berkas tidak valid. Unggah dulu lewat POST /api/files."
		}
		if seen[id] {
			return nil, "Berkas yang sama diisi lebih dari sekali."
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, ""
}

// prepare memvalidasi body dan menghasilkan kolom → nilai. create=true mewajibkan field required.
func prepare(c *schema.Collection, body map[string]any, create, superuser bool, knownEmail string) (map[string]any, FieldErrors) {
	errs := FieldErrors{}
	values := map[string]any{}
	known := map[string]bool{}

	for _, f := range c.Fields {
		if f.Hidden && !superuser && f.Name != "password_hash" {
			// Field hidden hanya bisa diisi superuser (atau hook, yang memanggil prepare sebagai
			// superuser). Bagi pemanggil lain field ini diperlakukan seperti tidak ada, termasuk
			// pesannya, supaya keberadaannya tidak bocor dan nilainya tidak bisa dipalsukan
			// (mis. field "role" yang dipakai rule akses).
			continue
		}
		known[f.Name] = true
		raw, present := body[f.Name]
		if !writable(c, f, superuser) {
			if present && f.Name != "id" && f.Name != "created_at" && f.Name != "updated_at" {
				errs[f.Name] = "Field ini tidak bisa diisi lewat API."
			}
			continue
		}
		if !present {
			if create && f.Required && f.Type != schema.FieldBool {
				errs[f.Name] = "Wajib diisi."
			}
			continue
		}
		v, msg := convert(f, raw)
		if msg != "" {
			errs[f.Name] = msg
			continue
		}
		if f.Required && (v == nil || (f.Multi() && len(v.([]string)) == 0)) {
			errs[f.Name] = "Wajib diisi."
			continue
		}
		values[f.Name] = v
	}

	if c.Type == schema.TypeAuth {
		known["password"], known["passwordConfirm"] = true, true
		pw, hasPw := body["password"].(string)
		if create && !hasPw {
			errs["password"] = "Password wajib diisi."
		} else if hasPw {
			// Kebijakan yang sama dengan superuser; email dari body, atau email record saat ini
			// (knownEmail) bila body tidak mengubah email.
			email := knownEmail
			if e, ok := body["email"].(string); ok {
				email = e
			}
			if issues := auth.PasswordIssues(pw, email); len(issues) > 0 {
				errs["password"] = strings.Join(issues, " ")
			} else if confirm, ok := body["passwordConfirm"]; ok && confirm != pw {
				errs["passwordConfirm"] = "Konfirmasi password tidak sama."
			} else {
				hash, err := auth.HashPassword(pw)
				if err != nil {
					errs["password"] = "Gagal memproses password."
				} else {
					values["password_hash"] = hash
				}
			}
		}
	}

	for k := range body {
		if !known[k] {
			errs[k] = "Field tidak dikenal."
		}
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return values, nil
}

func translateWriteError(c *schema.Collection, err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}
	switch pgErr.Code {
	case "23505": // unique_violation
		if strings.Contains(pgErr.ConstraintName, "email") {
			return FieldErrors{"email": "Email sudah dipakai."}
		}
		return FieldErrors{"id": "Nilai harus unik."}
	case "23503": // foreign_key_violation
		for _, f := range c.Fields {
			if f.Type == schema.FieldRelation && strings.Contains(pgErr.ConstraintName, f.Name) {
				return FieldErrors{f.Name: "Record tujuan tidak ditemukan."}
			}
		}
		return FieldErrors{"relation": "Record tujuan tidak ditemukan."}
	case "23502": // not_null_violation
		return FieldErrors{pgErr.ColumnName: "Wajib diisi."}
	}
	return err
}

// Create menyimpan record baru lalu memeriksa rule create terhadap baris barunya, dalam satu
// transaksi (PRD 2.3): INSERT → SELECT ... WHERE id = $n AND <rule>. Bila baris baru tidak
// lolos, transaksi di-ROLLBACK dan ErrForbidden dikembalikan: tidak ada yang tersimpan.
func (s *Service) Create(ctx context.Context, c *schema.Collection, body map[string]any, superuser bool, check Cond) (Record, error) {
	if check.none() {
		return nil, ErrForbidden
	}
	values, errs := prepare(c, body, true, superuser, "")
	if errs != nil {
		return nil, errs
	}
	var before func(tx pgx.Tx) (map[string]any, error)
	if s.hasHook(HookCreate.BeforeEvent(), c) {
		// Hook before* berjalan di transaksi yang sama: perubahan lewat $app.db() ikut ROLLBACK bila
		// rule create gagal. Field yang diubah hook divalidasi ulang sebagai kode server (tepercaya).
		before = func(tx pgx.Tx) (map[string]any, error) {
			ev := &HookEvent{Collection: c, Action: HookCreate, Record: maps.Clone(body), Auth: authFrom(ctx), System: systemFrom(ctx), DB: tx}
			if err := s.Hooks.RunBefore(ctx, ev); err != nil {
				return nil, err
			}
			v, errs := prepare(c, ev.Record, true, true, "")
			if errs != nil {
				return nil, errs
			}
			return v, nil
		}
	}
	rec, err := s.insertChecked(ctx, c, values, check, false, before)
	if err != nil {
		return nil, err
	}
	s.runAfter(ctx, c, HookCreate, rec, nil)
	return rec, nil
}

// errSimulated menandai rollback yang disengaja pada simulasi.
var errSimulated = errors.New("simulasi")

// insertChecked: INSERT → SELECT dengan rule dalam satu transaksi. simulate=true selalu
// me-ROLLBACK (dipakai uji akses), sehingga hasilnya sama persis dengan request sungguhan.
func (s *Service) insertChecked(ctx context.Context, c *schema.Collection, values map[string]any, check Cond, simulate bool, before func(pgx.Tx) (map[string]any, error)) (Record, error) {
	var rec Record
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if before != nil {
			v, err := before(tx)
			if err != nil {
				return err
			}
			values = v
		}
		q, args := insertSQL(c, values)
		var id string
		if err := tx.QueryRow(ctx, q+` RETURNING id::text`, args...).Scan(&id); err != nil {
			return translateWriteError(c, err)
		}
		rows, err := tx.Query(ctx,
			`SELECT `+selectList(c)+` FROM `+schema.Ident(c.Name)+` `+Alias+` WHERE `+Alias+`.id = `+check.param(1)+` AND `+check.sql(),
			append(append([]any{}, check.Args...), id)...)
		if err != nil {
			return err
		}
		items, err := scanRecords(rows)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			return ErrForbidden // ROLLBACK
		}
		rec = items[0]
		applyMultiFiles(c, rec, values)
		// Berkas dipasang setelah rule create lolos, di transaksi yang sama: gagal di sini
		// membatalkan INSERT.
		// Simulasi hanya menguji rule: tidak ada berkas yang dipasang atau diperiksa.
		if !simulate {
			if err := s.attachNew(ctx, tx, c, id, values); err != nil {
				return err
			}
		}
		if simulate {
			return errSimulated
		}
		return emit(ctx, tx, c, EventCreate, rec)
	})
	if errors.Is(err, errSimulated) {
		return rec, nil
	}
	if err != nil {
		return nil, err
	}
	return rec, nil
}

// SimulateCreate menjalankan create sungguhan (validasi, constraint, rule create pada baris
// baru) lalu selalu ROLLBACK: tidak ada yang tersimpan. Hasilnya ErrForbidden bila rule
// menolak, FieldErrors bila data tidak valid, atau record yang akan dibuat.
func (s *Service) SimulateCreate(ctx context.Context, c *schema.Collection, body map[string]any, superuser bool, check Cond) (Record, error) {
	if check.none() {
		return nil, ErrForbidden
	}
	values, errs := prepare(c, body, true, superuser, "")
	if errs != nil {
		return nil, errs
	}
	// Simulasi tidak menjalankan hook: hook bisa punya efek samping di luar database.
	return s.insertChecked(ctx, c, values, check, true, nil)
}

func insertSQL(c *schema.Collection, values map[string]any) (string, []any) {
	cols := make([]string, 0, len(values))
	for col := range values {
		if f, ok := c.Field(col); ok && f.Multi() {
			continue // berkas banyak: tidak punya kolom, dipasang lewat files.Sync
		}
		cols = append(cols, col)
	}
	sort.Strings(cols)
	marks := make([]string, 0, len(cols))
	args := make([]any, 0, len(cols))
	quoted := make([]string, 0, len(cols))
	for _, col := range cols {
		args = append(args, values[col])
		quoted = append(quoted, schema.Ident(col))
		marks = append(marks, fmt.Sprintf("$%d", len(args)))
	}
	q := `INSERT INTO ` + schema.Ident(c.Name)
	if len(cols) == 0 {
		return q + ` DEFAULT VALUES`, args
	}
	return q + ` (` + strings.Join(quoted, ", ") + `) VALUES (` + strings.Join(marks, ", ") + `)`, args
}

// Matches memeriksa apakah record id ada dan memenuhi kondisi (dipakai simulasi rule
// view/update/delete: sama dengan WHERE id = $n AND <rule> pada operasi sungguhan).
func (s *Service) Matches(ctx context.Context, c *schema.Collection, id string, cond Cond) (bool, error) {
	if !IsUUID(id) || cond.none() {
		return false, nil
	}
	var ok bool
	err := s.Pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM `+schema.Ident(c.Name)+` `+Alias+` WHERE `+Alias+`.id = `+cond.param(1)+` AND `+cond.sql()+`)`,
		append(append([]any{}, cond.Args...), id)...).Scan(&ok)
	return ok, err
}

// Count menghitung record yang memenuhi kondisi.
func (s *Service) Count(ctx context.Context, c *schema.Collection, cond Cond) (int64, error) {
	if cond.none() {
		return 0, nil
	}
	var n int64
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM `+schema.Ident(c.Name)+` `+Alias+` WHERE `+cond.sql(), cond.Args...).Scan(&n)
	return n, err
}

// LoadAuth membaca record auth lengkap (termasuk field hidden) untuk dipakai sebagai
// @request.auth.* di server. Hasilnya tidak pernah dikirim ke client.
func (s *Service) LoadAuth(ctx context.Context, c *schema.Collection, id string) (Record, error) {
	if !IsUUID(id) {
		return nil, ErrNotFound
	}
	cols := make([]string, 0, len(c.Fields))
	for _, f := range c.Fields {
		if !f.HasColumn() {
			continue // berkas banyak: bukan kolom, tidak dipakai sebagai @request.auth.*
		}
		col := schema.Ident(f.Name)
		if f.Name == "id" || f.Type == schema.FieldRelation {
			col += "::text"
		}
		cols = append(cols, col+" AS "+schema.Ident(f.Name))
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+strings.Join(cols, ", ")+` FROM `+schema.Ident(c.Name)+` WHERE id = $1`, id)
	if err != nil {
		return nil, err
	}
	items, err := scanRecords(rows)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrNotFound
	}
	return items[0], nil
}

// ValidateShape memeriksa ?fields= dan ?expand= sebelum operasi tulis dijalankan.
func ValidateShape(c *schema.Collection, fields, expandNames []string) error {
	_, err := parseProjection(c, fields, expandNames)
	return err
}

// Shape menerapkan ?fields= dan ?expand= pada satu record hasil tulis.
func (s *Service) Shape(ctx context.Context, c *schema.Collection, rec Record, fields, expandNames []string, allow Expander) (Record, error) {
	proj, err := parseProjection(c, fields, expandNames)
	if err != nil {
		return nil, err
	}
	if err := s.expand(ctx, c, []Record{rec}, proj.tree, proj, allow); err != nil {
		return nil, err
	}
	return proj.apply(rec), nil
}

// Update mengubah sebagian field record (PATCH): hanya field yang ada di body yang diubah,
// updated_at selalu diperbarui. Rule update (check) dievaluasi terhadap data SEBELUM diubah:
// UPDATE ... WHERE id = $n AND <rule>. Tidak ada baris yang cocok = ErrNotFound; pemanggil
// memutuskan 404/403 dari akses view.
func (s *Service) Update(ctx context.Context, c *schema.Collection, id string, body map[string]any, superuser bool, check Cond) (Record, error) {
	return s.update(ctx, c, id, body, superuser, check, nil, nil)
}

// UpdateSystem mengubah record lewat jalur update yang sama dengan PATCH (hook before/after,
// sinkronisasi berkas, event realtime lewat outbox) dalam konteks sistem: rule update pengguna
// tidak dinilai, field sistem seperti verified boleh diisi, dan hook menerima HookEvent.System =
// true tanpa Auth. Untuk perubahan yang sahnya sudah dibuktikan di luar rule, mis. token
// verifikasi email. within (opsional) dijalankan lebih dulu di transaksi yang sama, sebelum hook
// before*; errornya membatalkan semuanya (token yang sudah terpakai tidak memicu hook).
func (s *Service) UpdateSystem(ctx context.Context, c *schema.Collection, id string, body map[string]any, within func(context.Context, pgx.Tx) error) (Record, error) {
	return s.update(WithSystem(ctx), c, id, body, true, All, nil, within)
}

// RemoveFile melepas satu berkas dari field berkas banyak sebuah record lewat jalur update biasa (rule
// update, hook, event realtime). Daftar sisanya dihitung di transaksi yang sama setelah barisnya dikunci,
// jadi dua penghapusan atau update serentak tidak saling menimpa. ErrNotFound bila record tidak lolos
// check atau berkas sudah tidak ada di daftar; FieldErrors bila field wajib dan daftarnya jadi kosong.
func (s *Service) RemoveFile(ctx context.Context, c *schema.Collection, id, field, fileID string, superuser bool, check Cond) (Record, error) {
	f, ok := c.Field(field)
	if !ok || !f.Multi() {
		return nil, ErrNotFound
	}
	return s.update(ctx, c, id, nil, superuser, check, func(tx pgx.Tx) (map[string]any, error) {
		cur, err := files.Current(ctx, tx, files.Link{Collection: c.Name, Field: f.Name, RecordID: id})
		if err != nil {
			return nil, err
		}
		rest := make([]any, 0, len(cur))
		found := false
		for _, x := range cur {
			if x == fileID {
				found = true
				continue
			}
			rest = append(rest, x)
		}
		if !found {
			return nil, ErrNotFound
		}
		return map[string]any{f.Name: rest}, nil
	}, nil)
}

// update adalah isi Update. adjust (opsional) dijalankan di dalam transaksi, sesudah baris dikunci, dan
// menghasilkan body yang dipakai; tanpa adjust, body dari pemanggil.
func (s *Service) update(ctx context.Context, c *schema.Collection, id string, body map[string]any, superuser bool, check Cond, adjust func(pgx.Tx) (map[string]any, error), within func(context.Context, pgx.Tx) error) (Record, error) {
	if !IsUUID(id) || check.none() {
		return nil, ErrNotFound
	}
	var knownEmail string
	if _, hasPw := body["password"]; hasPw && c.Type == schema.TypeAuth {
		// Email saat ini dipakai pemeriksaan "password mengandung email"; baris yang tidak ada
		// dibiarkan jatuh ke ErrNotFound di UPDATE.
		_ = s.Pool.QueryRow(ctx, `SELECT email FROM `+schema.Ident(c.Name)+` WHERE id = $1`, id).Scan(&knownEmail)
	}
	var values map[string]any
	if adjust == nil {
		v, errs := prepare(c, body, false, superuser, knownEmail)
		if errs != nil {
			return nil, errs
		}
		values = v
	}
	var rec, original Record
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		// F-04: ganti password/email record auth oleh non-superuser wajib oldPassword. Diperiksa lebih
		// dulu, pada baris yang sudah dikunci dengan rule update, sebelum hook atau perubahan apa pun.
		if err := requireOldPassword(ctx, tx, c, id, body, superuser, check); err != nil {
			return err
		}
		if within != nil {
			if err := within(ctx, tx); err != nil {
				return err
			}
		}
		if adjust != nil {
			if _, err := lockRow(ctx, tx, c, id, check); err != nil {
				return err
			}
			b, err := adjust(tx)
			if err != nil {
				return err
			}
			body = b
			v, errs := prepare(c, body, false, superuser, knownEmail)
			if errs != nil {
				return errs
			}
			values = v
		}
		if s.hasHook(HookUpdate.BeforeEvent(), c) {
			// Hook hanya berjalan bila baris lolos rule update; barisnya dikunci sampai COMMIT.
			row, err := lockRow(ctx, tx, c, id, check)
			if err != nil {
				return err
			}
			original = row
			// e.record = baris lama + perubahan dari body, seperti hasil akhir yang akan disimpan.
			merged := maps.Clone(map[string]any(row))
			maps.Copy(merged, body)
			ev := &HookEvent{Collection: c, Action: HookUpdate, Record: merged, Original: maps.Clone(row), Auth: authFrom(ctx), System: systemFrom(ctx), DB: tx}
			if err := s.Hooks.RunBefore(ctx, ev); err != nil {
				return err
			}
			v, errs := prepare(c, changedFields(body, row, ev.Record), false, true, knownEmail)
			if errs != nil {
				return errs
			}
			values = v
		}
		if err := resetVerifiedOnEmailChange(ctx, tx, c, id, values); err != nil {
			return err
		}
		var oldFiles map[string]string
		if s.Files != nil {
			o, err := fileColumns(ctx, tx, c, id, values)
			if err != nil {
				return err
			}
			oldFiles = o
		}
		r, err := updateRow(ctx, tx, c, id, values, check)
		if err != nil {
			return err
		}
		rec = r
		applyMultiFiles(c, rec, values)
		if err := s.syncUpdated(ctx, tx, c, id, values, oldFiles); err != nil {
			return err
		}
		// Ganti password mencabut sesi lain di transaksi yang sama: pemilik lama (atau pencuri
		// token) tidak bisa terus memakai refresh token lama.
		if _, changed := values["password_hash"]; changed && c.Type == schema.TypeAuth {
			if _, err := auth.RevokeAll(ctx, tx, c.Name, id, sessionFrom(ctx), auth.RevokePasswordChanged, time.Now()); err != nil {
				return err
			}
		}
		return emit(ctx, tx, c, EventUpdate, rec)
	})
	if err != nil {
		return nil, err
	}
	s.runAfter(ctx, c, HookUpdate, rec, original)
	return rec, nil
}

// resetVerifiedOnEmailChange menurunkan `verified` bila email record auth diganti ke alamat lain:
// status terverifikasi milik alamat lama tidak boleh menempel pada alamat yang belum dibuktikan
// (rule `@request.auth.verified = true` bisa dilewati). Tidak berlaku untuk perubahan sistem
// (konfirmasi verifikasi) dan bila body mengisi `verified` secara eksplisit (hanya superuser yang
// boleh, lihat writable). Perbedaan huruf besar-kecil saja tidak dianggap penggantian.
func resetVerifiedOnEmailChange(ctx context.Context, tx pgx.Tx, c *schema.Collection, id string, values map[string]any) error {
	if c.Type != schema.TypeAuth || systemFrom(ctx) {
		return nil
	}
	next, ok := values["email"].(string)
	if !ok {
		return nil
	}
	if _, explicit := values["verified"]; explicit {
		return nil
	}
	var current string
	if err := tx.QueryRow(ctx, `SELECT email FROM `+schema.Ident(c.Name)+` WHERE id = $1`, id).Scan(&current); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // dibiarkan jatuh ke ErrNotFound di UPDATE
		}
		return err
	}
	if !sameEmail(current, next) {
		values["verified"] = false
	}
	return nil
}

func updateRow(ctx context.Context, tx pgx.Tx, c *schema.Collection, id string, values map[string]any, check Cond) (Record, error) {
	args := append([]any{}, check.Args...)
	args = append(args, id)
	idParam := len(args)
	sets := []string{schema.Ident("updated_at") + " = now()"}
	cols := make([]string, 0, len(values))
	for col := range values {
		if f, ok := c.Field(col); ok && f.Multi() {
			continue // berkas banyak: tidak punya kolom, diselaraskan lewat files.Sync
		}
		cols = append(cols, col)
	}
	sort.Strings(cols) // urutan parameter stabil
	for _, col := range cols {
		args = append(args, values[col])
		sets = append(sets, fmt.Sprintf("%s = $%d", schema.Ident(col), len(args)))
	}
	rows, err := tx.Query(ctx,
		`UPDATE `+schema.Ident(c.Name)+` `+Alias+` SET `+strings.Join(sets, ", ")+
			fmt.Sprintf(` WHERE `+Alias+`.id = $%d AND `, idParam)+check.sql()+
			` RETURNING `+selectList(c), args...)
	if err != nil {
		return nil, translateWriteError(c, err)
	}
	items, err := scanRecords(rows)
	if err != nil {
		return nil, translateWriteError(c, err)
	}
	if len(items) == 0 {
		return nil, ErrNotFound
	}
	return items[0], nil
}

// Delete menghapus record bila lolos rule delete: DELETE ... WHERE id = $n AND <rule>.
// Tidak ada baris yang cocok = ErrNotFound; pemanggil memutuskan 404/403 dari akses view.
// Sesi & token milik record auth ikut dihapus di transaksi yang sama.
func (s *Service) Delete(ctx context.Context, c *schema.Collection, id string, check Cond) error {
	if !IsUUID(id) || check.none() {
		return ErrNotFound
	}
	var deleted Record
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if s.hasHook(HookDelete.BeforeEvent(), c) || s.hasHook(HookDelete.AfterEvent(), c) {
			row, err := lockRow(ctx, tx, c, id, check)
			if err != nil {
				return err
			}
			deleted = row
			if s.hasHook(HookDelete.BeforeEvent(), c) {
				if err := s.Hooks.RunBefore(ctx, &HookEvent{Collection: c, Action: HookDelete, Record: maps.Clone(row), Original: row, Auth: authFrom(ctx), System: systemFrom(ctx), DB: tx}); err != nil {
					return err
				}
			}
		}
		var oldFiles map[string]string
		if s.Files != nil {
			o, err := fileColumns(ctx, tx, c, id, nil)
			if err != nil {
				return err
			}
			oldFiles = o
		}
		// RETURNING memberi snapshot baris sebelum hilang, untuk event delete realtime.
		rows, err := tx.Query(ctx,
			`DELETE FROM `+schema.Ident(c.Name)+` `+Alias+` WHERE `+Alias+`.id = `+check.param(1)+` AND `+check.sql()+
				` RETURNING `+selectList(c),
			append(append([]any{}, check.Args...), id)...)
		var items []Record
		if err == nil {
			items, err = scanRecords(rows)
		}
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23503" {
				return ErrReferenced
			}
			return err
		}
		if len(items) == 0 {
			return ErrNotFound
		}
		// Data terakhir = baris tepat saat DELETE (termasuk perubahan hook before* di transaksi
		// ini). Event realtime dan hook after* memakai data yang sama.
		deleted = items[0]
		if err := s.releaseDeleted(ctx, tx, c, id, oldFiles); err != nil {
			return err
		}
		if err := emit(ctx, tx, c, EventDelete, deleted); err != nil {
			return err
		}
		if c.Type == schema.TypeAuth {
			return auth.DeleteRecordSessions(ctx, tx, c.Name, id)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.runAfter(ctx, c, HookDelete, deleted, deleted)
	return nil
}
