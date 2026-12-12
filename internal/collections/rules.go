package collections

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/filter"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// RuleOps adalah operasi yang punya rule, sesuai urutan tampilan.
var RuleOps = []string{"list", "view", "create", "update", "delete"}

// RuleChangeKind menandai baris _logs yang berisi perubahan rule. Riwayat permanennya ada di
// tabel _rule_changes (migrasi 0010); _logs hanya salinan log umum yang ikut retensi.
const RuleChangeKind = "rule_change"

// MaxRuleLength sama dengan batas parser.
const MaxRuleLength = filter.MaxLength

// MaxReasonLength: panjang maksimum alasan perubahan rule yang disimpan.
const MaxReasonLength = 500

// Actor adalah pelaku perubahan (dicatat di _logs).
type Actor struct {
	Collection string // mis. "_superusers"
	ID         string // uuid record aktor (boleh kosong)
	Display    string // mis. email, untuk tampilan riwayat
	// Konteks request untuk audit (boleh kosong).
	IP        string
	UserAgent string
	Method    string
	Path      string
	// Reason: alasan perubahan dari pengguna (dianjurkan di production).
	Reason string
}

// RuleChange adalah satu entri riwayat perubahan rule.
type RuleChange struct {
	ID           string    `json:"id"`
	CollectionID string    `json:"collectionId"`
	Op           string    `json:"op"`
	Before       *string   `json:"before"`
	After        *string   `json:"after"`
	Actor        string    `json:"actor"`
	At           time.Time `json:"at"`
	// Env: mode server saat rule diubah.
	Env    string `json:"env,omitempty"`
	Reason string `json:"reason,omitempty"`
	IP     string `json:"ip,omitempty"`
	// RecordedIn: file migrasi yang memuat perubahan ini. Kosong = belum ada di file
	// (mis. diubah langsung di production); snapshot migrasi menyusulkannya.
	RecordedIn string `json:"recordedIn,omitempty"`
}

func ruleOf(r *schema.Rules, op string) **string {
	switch op {
	case "list":
		return &r.List
	case "view":
		return &r.View
	case "create":
		return &r.Create
	case "update":
		return &r.Update
	case "delete":
		return &r.Delete
	}
	return nil
}

// SetRule mengganti rule satu operasi.
func SetRule(r *schema.Rules, op string, rule *string) {
	if p := ruleOf(r, op); p != nil {
		*p = rule
	}
}

// RuleFor mengembalikan rule satu operasi.
func RuleFor(r schema.Rules, op string) *string {
	if p := ruleOf(&r, op); p != nil {
		return *p
	}
	return nil
}

// NormalizeRules merapikan rule: spasi di tepi dibuang, string kosong = null (hanya superuser).
func NormalizeRules(r schema.Rules) schema.Rules {
	for _, op := range RuleOps {
		p := ruleOf(&r, op)
		if *p == nil {
			continue
		}
		v := strings.TrimSpace(**p)
		if v == "" {
			*p = nil
		} else {
			*p = &v
		}
	}
	return r
}

// ValidateRules memeriksa setiap rule terhadap skema collection: sintaks, field yang dirujuk
// (termasuk traversal relasi), tipe nilai, dan batas panjang. Error berupa ValidationError
// dengan Field "rules.<op>".
func ValidateRules(c *schema.Collection, r schema.Rules, resolve filter.Resolver) error {
	for _, op := range RuleOps {
		rule := RuleFor(r, op)
		if rule == nil {
			continue
		}
		field := "rules." + op
		if len(*rule) > MaxRuleLength {
			return &schema.ValidationError{Field: field, Message: fmt.Sprintf("Rule maksimal %d karakter.", MaxRuleLength)}
		}
		n, err := filter.Parse(*rule)
		if err == nil {
			var args filter.Args
			_, err = filter.Compile(n, c, "t", resolve, filter.Context{Now: time.Now()}, filter.Options{AllowHidden: true}, &args)
		}
		if err != nil {
			return &schema.ValidationError{Field: field, Message: "Rule " + op + " tidak valid: " + err.Error()}
		}
	}
	return nil
}

// UpdateRules menyimpan rule collection. Berbeda dengan perubahan skema, rule boleh diubah
// walau skema dikunci (production). Setiap operasi yang berubah dicatat di _logs dalam
// transaksi yang sama, lalu instance lain diberi tahu lewat NOTIFY.
// Mode dev (Migrations diisi): perubahan juga ditulis sebagai file migrasi metadata.
func (s *Service) UpdateRules(ctx context.Context, idOrName string, rules schema.Rules, actor Actor, dryRun bool) (*schema.Collection, []RuleChange, error) {
	c, changes, _, err := s.UpdateRulesWithMigration(ctx, idOrName, rules, actor, dryRun)
	return c, changes, err
}

// UpdateRulesWithMigration sama dengan UpdateRules dan mengembalikan path file migrasi
// yang ditulis (kosong bila tidak ada).
func (s *Service) UpdateRulesWithMigration(ctx context.Context, idOrName string, rules schema.Rules, actor Actor, dryRun bool) (*schema.Collection, []RuleChange, string, error) {
	rules = NormalizeRules(rules)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, nil, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if !dryRun {
		// Lock migrasi diambil sebelum row lock _collections (urutan yang sama dengan migrasi)
		// supaya perubahan rule tidak menyelip di tengah migrasi dan tidak deadlock.
		if err := migrate.AcquireXactLock(ctx, tx, s.lockTimeout(), s.Pool); err != nil {
			return nil, nil, "", err
		}
	}

	c, err := scan(tx.QueryRow(ctx, `SELECT `+selectCols+` FROM _collections WHERE id::text = $1 OR name = $1 FOR UPDATE`, idOrName))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, "", ErrNotFound
	}
	if err != nil {
		return nil, nil, "", err
	}
	resolve := func(name string) (*schema.Collection, bool) {
		if name == c.Name {
			return c, true
		}
		t, err := get(ctx, tx, name)
		return t, err == nil
	}
	if err := ValidateRules(c, rules, resolve); err != nil {
		return nil, nil, "", err
	}

	var changes []RuleChange
	for _, op := range RuleOps {
		before, after := RuleFor(c.Rules, op), RuleFor(rules, op)
		if equalRule(before, after) {
			continue
		}
		changes = append(changes, RuleChange{CollectionID: c.ID, Op: op, Before: before, After: after, Actor: actor.Display})
	}
	beforeState := *c
	c.Rules = rules
	if len(changes) == 0 || dryRun {
		return c, changes, "", nil
	}

	raw, _ := json.Marshal(rules)
	if err := tx.QueryRow(ctx, `UPDATE _collections SET rules = $1, updated_at = now() WHERE id = $2 RETURNING updated_at`, raw, c.ID).Scan(&c.UpdatedAt); err != nil {
		return nil, nil, "", err
	}
	var pending migrate.Pending
	var hasFile bool
	if s.Migrations != nil {
		pending, hasFile = s.Migrations.Prepare(migrate.NewFile(nil, migrate.DiffCollections([]*schema.Collection{&beforeState}, []*schema.Collection{c})))
		if hasFile {
			defer func() {
				if hasFile {
					s.Migrations.Release(pending)
				}
			}()
			if err := migrate.RecordApplied(ctx, tx, pending.Migration()); err != nil {
				return nil, nil, "", err
			}
		}
	}
	env := s.env()
	// Di production perubahan rule langsung mengubah akses data live tanpa file migrasi
	// yang di-review, jadi dicatat sebagai warn.
	level := "info"
	if env == EnvProduction {
		level = "warn"
	}
	reason := strings.TrimSpace(actor.Reason)
	if r := []rune(reason); len(r) > MaxReasonLength {
		reason = string(r[:MaxReasonLength])
	}
	for i := range changes {
		ch := &changes[i]
		ch.Env, ch.Reason, ch.IP = env, reason, actor.IP
		if hasFile {
			ch.RecordedIn = pending.Name
		}
		data, _ := json.Marshal(map[string]any{
			"kind": RuleChangeKind, "action": "rule.change", "collectionId": ch.CollectionID, "collection": c.Name,
			"op": ch.Op, "before": ch.Before, "after": ch.After, "actor": ch.Actor,
			"env": env, "reason": reason, "recordedIn": ch.RecordedIn, "userAgent": actor.UserAgent,
		})
		var actorID any
		if actor.ID != "" {
			actorID = actor.ID
		}
		// Satu baris di _logs (log umum, ikut retensi) dan satu di _rule_changes (riwayat
		// permanen, sumber riwayat & pulihkan).
		var logID int64
		if err := tx.QueryRow(ctx,
			`INSERT INTO _logs (level, message, collection, actor_collection, actor_id, method, path, ip, data)
			 VALUES ($1, $2, $3, NULLIF($4, ''), $5::uuid, NULLIF($6, ''), NULLIF($7, ''), NULLIF($8, ''), $9)
			 RETURNING id, created_at`,
			level, fmt.Sprintf("Rule %s collection %s diubah", ch.Op, c.Name), c.Name, actor.Collection, actorID,
			actor.Method, actor.Path, actor.IP, data,
		).Scan(&logID, &ch.At); err != nil {
			return nil, nil, "", err
		}
		if err := tx.QueryRow(ctx,
			`INSERT INTO _rule_changes (collection_id, collection, op, before, after, actor, actor_collection, actor_id,
			                            env, reason, recorded_in, ip, user_agent, log_id, created_at)
			 VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''), $8::uuid, $9, $10, $11, NULLIF($12, ''), NULLIF($13, ''), $14, $15)
			 RETURNING id::text`,
			ch.CollectionID, c.Name, ch.Op, ch.Before, ch.After, ch.Actor, actor.Collection, actorID,
			env, reason, ch.RecordedIn, actor.IP, actor.UserAgent, logID, ch.At,
		).Scan(&ch.ID); err != nil {
			return nil, nil, "", err
		}
	}
	if _, err := tx.Exec(ctx, `SELECT pg_notify($1, '')`, SchemaChannel); err != nil {
		return nil, nil, "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, nil, "", err
	}
	s.Invalidate()
	var path string
	if hasFile {
		res := &Result{}
		s.commitMigration(pending, res)
		hasFile = false
		path = res.Migration
	}
	return c, changes, path, nil
}

func equalRule(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// RuleHistory mengembalikan riwayat perubahan rule satu collection (terbaru dulu).
// Riwayat mengikuti id collection, jadi tetap utuh walau collection di-rename.
func (s *Service) RuleHistory(ctx context.Context, idOrName string, limit int) ([]RuleChange, error) {
	c, err := s.Get(ctx, idOrName)
	if err != nil {
		return nil, err
	}
	page, err := s.QueryRuleChanges(ctx, RuleChangeQuery{CollectionID: c.ID, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := make([]RuleChange, len(page.Items))
	for i, e := range page.Items {
		out[i] = e.RuleChange
	}
	return out, nil
}

// ruleChangeCols dan scanRuleChange membaca satu baris _rule_changes.
const ruleChangeCols = `id::text, collection_id::text, collection, op, before, after, actor, env, reason,
	recorded_in, coalesce(ip, ''), created_at`

func scanRuleChange(row pgx.Row, ch *RuleChange, collection *string) error {
	return row.Scan(&ch.ID, &ch.CollectionID, collection, &ch.Op, &ch.Before, &ch.After, &ch.Actor, &ch.Env,
		&ch.Reason, &ch.RecordedIn, &ch.IP, &ch.At)
}

// RuleChangeQuery menyaring riwayat perubahan rule. Semua saringan bersifat AND; yang kosong
// diabaikan.
type RuleChangeQuery struct {
	// CollectionID membatasi ke satu collection (mengikuti id, tahan rename).
	CollectionID string
	// CollectionName membatasi ke nama collection saat perubahan terjadi (mis. collection yang
	// sudah dihapus). Diabaikan bila CollectionID terisi.
	CollectionName string
	Ops            []string  // salah satu dari RuleOps
	Actor          string    // nama pelaku persis seperti tercatat
	Since, Until   time.Time // Since inklusif, Until eksklusif; nol = tanpa batas
	Search         string    // teks di rule sebelum/sesudah, alasan, pelaku, atau nama collection
	Env            string    // "" = semua mode
	// Unrecorded: hanya perubahan yang belum termuat di file migrasi.
	Unrecorded bool
	Limit      int
	// Cursor: NextCursor dari halaman sebelumnya; kosong = halaman pertama.
	Cursor string
}

// RuleAuditQuery adalah nama lama RuleChangeQuery.
type RuleAuditQuery = RuleChangeQuery

// RuleChangePage adalah satu halaman hasil QueryRuleChanges.
type RuleChangePage struct {
	Items []RuleAuditEntry `json:"items"`
	// Total: jumlah semua perubahan yang cocok dengan saringan (tanpa memperhitungkan Cursor).
	Total int `json:"total"`
	// NextCursor kosong bila tidak ada halaman berikutnya.
	NextCursor string `json:"nextCursor,omitempty"`
}

// RuleAuditEntry adalah satu perubahan rule beserta nama collection saat itu.
type RuleAuditEntry struct {
	RuleChange
	Collection string `json:"collection"`
}

// ErrBadCursor: cursor tidak dikenal (bukan dari QueryRuleChanges, atau barisnya sudah dihapus).
var ErrBadCursor = &schema.ValidationError{Field: "cursor", Message: "Cursor tidak valid."}

// QueryRuleChanges membaca _rule_changes (terbaru dulu) dengan saringan dan halaman berbasis
// cursor. Urutan stabil (created_at, id) sehingga perubahan baru tidak menggeser halaman.
func (s *Service) QueryRuleChanges(ctx context.Context, q RuleChangeQuery) (*RuleChangePage, error) {
	if q.Limit <= 0 || q.Limit > 200 {
		q.Limit = 50
	}
	for _, op := range q.Ops {
		if !isRuleOp(op) {
			return nil, &schema.ValidationError{Field: "op", Message: "Operasi rule tidak dikenal: " + op + "."}
		}
	}
	var (
		where []string
		args  []any
	)
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", fmt.Sprintf("$%d", len(args))))
	}
	switch {
	case q.CollectionID != "":
		add("collection_id = ?::uuid", q.CollectionID)
	case q.CollectionName != "":
		add("collection = ?", q.CollectionName)
	}
	if len(q.Ops) > 0 {
		add("op = ANY(?)", q.Ops)
	}
	if q.Actor != "" {
		add("actor = ?", q.Actor)
	}
	if !q.Since.IsZero() {
		add("created_at >= ?", q.Since)
	}
	if !q.Until.IsZero() {
		add("created_at < ?", q.Until)
	}
	if q.Env != "" {
		add("env = ?", q.Env)
	}
	if q.Unrecorded {
		where = append(where, "recorded_in = ''")
	}
	if needle := strings.TrimSpace(q.Search); needle != "" {
		add(`(coalesce(before, '') ILIKE ? ESCAPE '\' OR coalesce(after, '') ILIKE ? ESCAPE '\' OR reason ILIKE ? ESCAPE '\'
		      OR actor ILIKE ? ESCAPE '\' OR collection ILIKE ? ESCAPE '\')`, "%"+escapeLike(needle)+"%")
	}
	filterSQL := ""
	if len(where) > 0 {
		filterSQL = " WHERE " + strings.Join(where, " AND ")
	}
	page := &RuleChangePage{Items: []RuleAuditEntry{}}
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM _rule_changes`+filterSQL, args...).Scan(&page.Total); err != nil {
		return nil, err
	}
	pageWhere := filterSQL
	if q.Cursor != "" {
		id, err := strconv.ParseInt(q.Cursor, 10, 64)
		if err != nil || id < 1 {
			return nil, ErrBadCursor
		}
		args = append(args, id)
		cond := fmt.Sprintf("(created_at, id) < (SELECT created_at, id FROM _rule_changes WHERE id = $%d)", len(args))
		if pageWhere == "" {
			pageWhere = " WHERE " + cond
		} else {
			pageWhere += " AND " + cond
		}
		var exists bool
		if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM _rule_changes WHERE id = $1)`, id).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrBadCursor
		}
	}
	args = append(args, q.Limit+1)
	rows, err := s.Pool.Query(ctx,
		`SELECT `+ruleChangeCols+` FROM _rule_changes`+pageWhere+
			fmt.Sprintf(" ORDER BY created_at DESC, id DESC LIMIT $%d", len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e RuleAuditEntry
		if err := scanRuleChange(rows, &e.RuleChange, &e.Collection); err != nil {
			return nil, err
		}
		page.Items = append(page.Items, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(page.Items) > q.Limit {
		page.Items = page.Items[:q.Limit]
		page.NextCursor = page.Items[q.Limit-1].ID
	}
	return page, nil
}

func isRuleOp(op string) bool {
	for _, o := range RuleOps {
		if o == op {
			return true
		}
	}
	return false
}

// escapeLike meng-escape % _ \ agar teks pencarian dicari apa adanya.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// RuleAudit mengembalikan perubahan rule di semua collection (terbaru dulu), mis. untuk
// meninjau rule yang diubah langsung di production dan belum masuk file migrasi.
func (s *Service) RuleAudit(ctx context.Context, q RuleAuditQuery) ([]RuleAuditEntry, error) {
	page, err := s.QueryRuleChanges(ctx, q)
	if err != nil {
		return nil, err
	}
	return page.Items, nil
}
