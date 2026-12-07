package migrate

import (
	"fmt"
	"sort"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// Baseline menyusun kondisi _collections yang dijelaskan oleh file-file migrasi: metadata
// setiap file diputar ulang berurutan (create → isi lengkap, update → kunci yang berubah,
// delete → hapus). Kuncinya id collection.
func Baseline(migs []Migration) (map[string]*schema.Collection, error) {
	state := map[string]*schema.Collection{}
	for _, c := range BuiltinCollections() {
		state["builtin:"+c.Name] = c
	}
	byName := func(name string) (string, bool) {
		for id, c := range state {
			if c.Name == name {
				return id, true
			}
		}
		return "", false
	}
	for _, m := range migs {
		meta, err := ParseMetadata(m.SQL)
		if err != nil {
			return nil, fmt.Errorf("migrasi %s: %w", m.Name, err)
		}
		for _, ch := range meta {
			id := ch.ID
			if _, ok := state[id]; !ok || id == "" {
				old := ch.Collection
				if ch.Before != nil && ch.Before.Name != "" {
					old = ch.Before.Name
				}
				if found, ok := byName(old); ok && ch.Op != OpCreate {
					id = found
				}
			}
			switch ch.Op {
			case OpCreate:
				if id == "" {
					id = "name:" + ch.Collection
				}
				c := &schema.Collection{ID: id, Name: ch.Collection}
				apply(c, ch.After)
				state[id] = c
			case OpUpdate:
				if c, ok := state[id]; ok {
					apply(c, ch.After)
				}
			case OpDelete:
				delete(state, id)
			}
		}
	}
	return state, nil
}

// BuiltinCollections adalah collection yang dibuat migrasi sistem (0001_init.sql) di setiap
// database, sebagai titik awal Baseline. Harus sama dengan isi migrasi sistem (dijaga test).
func BuiltinCollections() []*schema.Collection {
	none := schema.Rules{}
	return []*schema.Collection{{
		Name: "users",
		Type: schema.TypeAuth,
		Fields: []schema.Field{
			{Name: "id", Type: "text", System: true, Required: true},
			{Name: "email", Type: "text", System: true, Required: true},
			{Name: "password_hash", Type: "text", System: true, Required: true, Hidden: true},
			{Name: "verified", Type: "bool", System: true},
			{Name: "name", Type: "text"},
			{Name: "created_at", Type: "date", System: true},
			{Name: "updated_at", Type: "date", System: true},
		},
		Rules:   none,
		Indexes: []string{},
	}}
}

func apply(c *schema.Collection, s *CollectionState) {
	if s == nil {
		return
	}
	if s.Name != "" {
		c.Name = s.Name
	}
	if s.Type != "" {
		c.Type = s.Type
	}
	if s.Fields != nil {
		c.Fields = s.Fields
	}
	if s.Rules != nil {
		c.Rules = *s.Rules
	}
	if s.Indexes != nil {
		c.Indexes = *s.Indexes
	}
}

// SnapshotFile menyusun file migrasi susulan: DDL dan metadata yang membawa kondisi
// baseline (hasil file migrasi) ke kondisi current (isi database). Dipakai bila ada
// perubahan yang belum tertulis sebagai file, mis. file gagal ditulis atau rule diubah
// langsung di production. Baseline sudah memuat collection bawaan (BuiltinCollections).
func SnapshotFile(baseline map[string]*schema.Collection, current []*schema.Collection) File {
	// Collection di database dicocokkan dengan baseline lewat id, lalu nama (collection
	// bawaan dan database lain bisa punya id berbeda); yang cocok lewat nama memakai id
	// database ini supaya metadata file menunjuk id yang nyata.
	base := map[string]*schema.Collection{}
	baseByName := map[string]string{}
	for id, c := range baseline {
		cc := *c
		cc.ID = id
		base[id] = &cc
		baseByName[c.Name] = id
	}
	after := make([]*schema.Collection, 0, len(current))
	for _, c := range current {
		if _, ok := base[c.ID]; !ok {
			if id, ok := baseByName[c.Name]; ok {
				b := base[id]
				delete(base, id)
				b.ID = c.ID
				base[c.ID] = b
			}
		}
		after = append(after, c)
	}
	before := make([]*schema.Collection, 0, len(base))
	for _, c := range base {
		before = append(before, c)
	}
	meta := DiffCollections(before, after)

	byID := func(list []*schema.Collection) map[string]*schema.Collection {
		m := map[string]*schema.Collection{}
		for _, c := range list {
			m[c.ID] = c
		}
		return m
	}
	bm, am := byID(before), byID(after)
	var ddl []string
	// Urutan: create, update, delete — tabel baru ada sebelum relation yang merujuknya
	// ditambahkan, dan relation dihapus sebelum tabel tujuannya.
	ordered := append([]MetaChange(nil), meta...)
	rank := map[string]int{OpCreate: 0, OpUpdate: 1, OpDelete: 2}
	sort.SliceStable(ordered, func(i, j int) bool { return rank[ordered[i].Op] < rank[ordered[j].Op] })
	for _, ch := range ordered {
		switch ch.Op {
		case OpCreate:
			c := am[ch.ID]
			ddl = append(ddl, schema.CreateTableSQL(c.Name, c.Fields)...)
		case OpDelete:
			ddl = append(ddl, schema.DropTableSQL(bm[ch.ID].Name)...)
		case OpUpdate:
			ddl = append(ddl, alterSQL(bm[ch.ID], am[ch.ID])...)
		}
	}
	f := NewFile(ddl, meta)
	if len(ddl) == 0 && len(meta) > 0 {
		f.Summary = "snapshot metadata " + f.Summary
	} else if len(meta) > 0 {
		f.Summary = "snapshot " + f.Summary
	}
	return f
}

// alterSQL: DDL dari kondisi b ke a untuk satu collection. Field dicocokkan lewat nama;
// field yang diganti namanya tercatat sebagai hapus + tambah (destruktif, jadi ditandai
// untuk dikonfirmasi saat migrasi dijalankan).
func alterSQL(b, a *schema.Collection) []string {
	var out []string
	table := b.Name
	if b.Name != a.Name {
		out = append(out, schema.RenameTableSQL(b.Name, a.Name)...)
		table = a.Name
	}
	old := map[string]schema.Field{}
	for _, f := range b.Fields {
		old[f.Name] = f
	}
	seen := map[string]bool{}
	for _, f := range a.Fields {
		seen[f.Name] = true
		prev, ok := old[f.Name]
		switch {
		case !ok:
			out = append(out, schema.AddColumnSQL(table, f)...)
		case prev.Type != f.Type:
			// Tipe kolom tidak bisa diubah di tempat: kolom dibuat ulang.
			out = append(out, schema.DropColumnSQL(table, f.Name)...)
			out = append(out, schema.AddColumnSQL(table, f)...)
		default:
			out = append(out, schema.AlterColumnSQL(table, prev, f)...)
		}
	}
	for _, f := range b.Fields {
		if !seen[f.Name] {
			out = append(out, schema.DropColumnSQL(table, f.Name)...)
		}
	}
	return out
}

// RuleDrift adalah satu rule yang di database berbeda dari hasil file-file migrasi.
type RuleDrift struct {
	Collection string `json:"collection"`
	Op         string `json:"op"`
	InFiles    string `json:"inFiles"`
	InDatabase string `json:"inDatabase"`
}

// RuleDrifts membandingkan rule tiap collection di database dengan baseline file migrasi.
// Collection yang belum ada di baseline (belum pernah tertulis di file) dilewati: itu
// selisih skema, bukan drift rule, dan dilaporkan snapshot.
func RuleDrifts(baseline map[string]*schema.Collection, current []*schema.Collection) []RuleDrift {
	byName := map[string]*schema.Collection{}
	for _, c := range baseline {
		byName[c.Name] = c
	}
	var out []RuleDrift
	for _, c := range current {
		b, ok := baseline[c.ID]
		if !ok {
			b, ok = byName[c.Name]
		}
		if !ok {
			continue
		}
		for _, op := range RuleOps {
			want, got := ruleText(b.Rules, op), ruleText(c.Rules, op)
			if want != got {
				out = append(out, RuleDrift{Collection: c.Name, Op: op, InFiles: want, InDatabase: got})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Collection != out[j].Collection {
			return out[i].Collection < out[j].Collection
		}
		return indexOf(RuleOps, out[i].Op) < indexOf(RuleOps, out[j].Op)
	})
	return out
}

func indexOf(list []string, v string) int {
	for i, x := range list {
		if x == v {
			return i
		}
	}
	return len(list)
}
