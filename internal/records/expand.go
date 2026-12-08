package records

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// Batas expand: kedalaman rantai relasi (owner.team.lead = 3) dan jumlah path per request.
const (
	MaxExpandDepth = 6
	MaxExpandPaths = 20
)

// expandTree adalah ?expand= yang sudah dipecah per tingkat:
// "owner.team,comments" → {owner: {team: {}}, comments: {}}.
type expandTree map[string]expandTree

func expandError(format string, a ...any) error {
	return &schema.ValidationError{Field: "expand", Message: fmt.Sprintf(format, a...)}
}

// parseExpand memecah daftar path expand menjadi pohon dan memeriksa batasnya.
// Nama relasi di tingkat pertama divalidasi terhadap c; tingkat berikutnya divalidasi saat
// collection tujuan diketahui.
func parseExpand(c *schema.Collection, paths []string) (expandTree, error) {
	if len(paths) > MaxExpandPaths {
		return nil, expandError("Maksimal %d path expand.", MaxExpandPaths)
	}
	tree := expandTree{}
	for _, path := range paths {
		parts := strings.Split(path, ".")
		if len(parts) > MaxExpandDepth {
			return nil, expandError("“%s”: expand maksimal %d tingkat.", path, MaxExpandDepth)
		}
		node := tree
		for _, p := range parts {
			if p == "" {
				return nil, expandError("Path expand “%s” tidak valid.", path)
			}
			next, ok := node[p]
			if !ok {
				next = expandTree{}
				node[p] = next
			}
			node = next
		}
	}
	// Nama yang merupakan field di c divalidasi sekarang. Nama lain mungkin relasi balik
	// (<collection>_via_<field>), yang butuh collection lain: divalidasi di expand().
	for name := range tree {
		if _, isField := c.Field(name); isField {
			if err := checkRelation(c, name); err != nil {
				return nil, err
			}
		}
	}
	return tree, nil
}

func checkRelation(c *schema.Collection, name string) error {
	f, ok := c.Field(name)
	if !ok || f.Hidden || f.Type != schema.FieldRelation {
		return expandError("“%s” bukan field relation di %s.", name, c.Name)
	}
	return nil
}

func (t expandTree) names() []string {
	out := make([]string, 0, len(t))
	for k := range t {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// expandRef adalah satu nama expand yang sudah di-resolve.
type expandRef struct {
	target *schema.Collection // collection record yang disematkan
	cond   Cond               // rule view target untuk pemanggil
	ok     bool               // false: target tidak boleh dilihat (dilewati tanpa error)
	// back adalah nama field relation di target yang menunjuk ke collection asal; kosong untuk
	// relasi maju (field relation di collection asal).
	back string
}

// MaxBackRelationItems membatasi jumlah record relasi balik per record induk.
const MaxBackRelationItems = 100

// resolveExpand mengubah satu nama di ?expand= menjadi relasi:
//   - field relation di c (relasi maju, hasilnya satu record), atau
//   - relasi balik "<collection>_via_<field>": record di <collection> yang field relation
//     <field>-nya menunjuk ke record ini (hasilnya array), atau
//   - "<collection>" saja bila tepat ada satu field relation di collection itu yang menunjuk ke c.
func resolveExpand(ctx context.Context, c *schema.Collection, name string, allow Expander) (expandRef, error) {
	if f, isField := c.Field(name); isField {
		if err := checkRelation(c, name); err != nil {
			return expandRef{}, err
		}
		target, cond, ok := allow(ctx, f.RelationTo)
		return expandRef{target: target, cond: cond, ok: ok}, nil
	}
	collName, fieldName := name, ""
	if i := strings.Index(name, "_via_"); i > 0 {
		collName, fieldName = name[:i], name[i+len("_via_"):]
	}
	notRelation := expandError("“%s” bukan field relation di %s, dan bukan relasi balik (<collection>_via_<field>).", name, c.Name)
	if strings.HasPrefix(collName, "_") {
		return expandRef{}, notRelation // collection internal tidak bisa disematkan
	}
	target, cond, ok := allow(ctx, collName)
	if target == nil {
		return expandRef{}, notRelation
	}
	var candidates []string
	for _, f := range target.Fields {
		if f.Type == schema.FieldRelation && !f.Hidden && f.RelationTo == c.Name && (fieldName == "" || f.Name == fieldName) {
			candidates = append(candidates, f.Name)
		}
	}
	switch {
	case len(candidates) == 1:
		return expandRef{target: target, cond: cond, ok: ok, back: candidates[0]}, nil
	case len(candidates) == 0 && fieldName != "":
		return expandRef{}, expandError("“%s”: %s tidak punya field relation “%s” yang menunjuk ke %s.", name, target.Name, fieldName, c.Name)
	case len(candidates) == 0:
		return expandRef{}, notRelation
	}
	opts := make([]string, len(candidates))
	for i, f := range candidates {
		opts[i] = target.Name + "_via_" + f
	}
	return expandRef{}, expandError("“%s” ambigu: %s punya beberapa relasi ke %s. Pakai salah satu: %s.", name, target.Name, c.Name, strings.Join(opts, ", "))
}

// validateExpand me-resolve seluruh pohon expand (semua tingkat) sebelum ada record yang
// disematkan, supaya path yang salah selalu dibalas 400, termasuk saat hasilnya kosong atau
// record relasi tidak boleh dilihat.
func validateExpand(ctx context.Context, c *schema.Collection, tree expandTree, proj *projection, allow Expander) error {
	for _, name := range tree.names() {
		ref, err := resolveExpand(ctx, c, name, allow)
		if err != nil {
			return err
		}
		if ref.target == nil {
			continue
		}
		if proj != nil {
			if err := proj.checkExpandFields(name, ref.target); err != nil {
				return err
			}
		}
		if err := validateExpand(ctx, ref.target, tree[name], nil, allow); err != nil {
			return err
		}
	}
	return nil
}

// expand mengisi rec["expand"][nama] secara rekursif: satu query per relasi per tingkat
// (bukan per record), dan hanya record relasi yang lolos rule view collection tujuan.
// Relasi maju berisi satu record; relasi balik berisi array (maks. MaxBackRelationItems per
// induk, urut created_at). proj (boleh nil) memvalidasi expand.<relasi>.<field> di tingkat pertama.
func (s *Service) expand(ctx context.Context, c *schema.Collection, items []Record, tree expandTree, proj *projection, allow Expander) error {
	if len(tree) == 0 || allow == nil {
		return nil
	}
	if err := validateExpand(ctx, c, tree, proj, allow); err != nil {
		return err
	}
	return s.expandLevel(ctx, c, items, tree, allow)
}

func (s *Service) expandLevel(ctx context.Context, c *schema.Collection, items []Record, tree expandTree, allow Expander) error {
	if len(items) == 0 {
		return nil
	}
	for _, name := range tree.names() {
		ref, err := resolveExpand(ctx, c, name, allow)
		if err != nil {
			return err
		}
		if !ref.ok || ref.target == nil || ref.cond.none() {
			continue // tidak boleh dilihat: relasi tidak di-expand, tanpa error
		}
		key := name // relasi maju: nilai field relation; relasi balik: id record induk
		if ref.back != "" {
			key = "id"
		}
		idSet := map[string]bool{}
		var ids []string
		for _, it := range items {
			if id, ok := it[key].(string); ok && !idSet[id] {
				idSet[id] = true
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		related, err := s.fetchRelated(ctx, ref, ids)
		if err != nil {
			return err
		}
		// Tingkat berikutnya untuk semua record relasi sekaligus.
		if err := s.expandLevel(ctx, ref.target, related, tree[name], allow); err != nil {
			return err
		}
		if ref.back == "" {
			byID := map[string]Record{}
			for _, r := range related {
				byID[r["id"].(string)] = r
			}
			for _, it := range items {
				id, _ := it[name].(string)
				if rel, ok := byID[id]; ok {
					expandMap(it)[name] = copyRecord(rel)
				}
			}
			continue
		}
		byParent := map[string][]Record{}
		for _, r := range related {
			parent, _ := r[ref.back].(string)
			byParent[parent] = append(byParent[parent], r)
		}
		for _, it := range items {
			id, _ := it["id"].(string)
			rels := byParent[id]
			if len(rels) == 0 {
				continue
			}
			list := make([]Record, len(rels))
			for i, r := range rels {
				list[i] = copyRecord(r)
			}
			expandMap(it)[name] = list
		}
	}
	return nil
}

// fetchRelated membaca record relasi untuk ids: relasi maju menurut id record tujuan, relasi
// balik menurut field relation-nya (maks. MaxBackRelationItems per induk).
func (s *Service) fetchRelated(ctx context.Context, ref expandRef, ids []string) ([]Record, error) {
	from := ` FROM ` + schema.Ident(ref.target.Name) + ` ` + Alias
	args := append(append([]any{}, ref.cond.Args...), ids)
	var q string
	if ref.back == "" {
		q = `SELECT ` + selectList(ref.target) + from +
			` WHERE ` + Alias + `.id = ANY(` + ref.cond.param(1) + `::uuid[]) AND ` + ref.cond.sql()
	} else {
		fk := Alias + "." + schema.Ident(ref.back)
		order := Alias + ".id"
		if _, ok := ref.target.Field("created_at"); ok {
			order = Alias + "." + schema.Ident("created_at") + ", " + order
		}
		q = `SELECT * FROM (SELECT ` + selectList(ref.target) +
			`, row_number() OVER (PARTITION BY ` + fk + ` ORDER BY ` + order + `) AS ` + schema.Ident(rowNumCol) + from +
			` WHERE ` + fk + ` = ANY(` + ref.cond.param(1) + `::uuid[]) AND ` + ref.cond.sql() +
			`) x WHERE x.` + schema.Ident(rowNumCol) + ` <= ` + fmt.Sprint(MaxBackRelationItems) +
			` ORDER BY x.` + schema.Ident(rowNumCol)
	}
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	related, err := scanRecords(rows)
	if err != nil {
		return nil, err
	}
	for _, r := range related {
		delete(r, rowNumCol)
	}
	return related, nil
}

const rowNumCol = "__kancil_rn"

func expandMap(it Record) map[string]any {
	exp, _ := it["expand"].(map[string]any)
	if exp == nil {
		exp = map[string]any{}
		it["expand"] = exp
	}
	return exp
}

// copyRecord: record relasi yang sama bisa dipakai beberapa item; salinan dangkal mencegah
// pemangkasan fields pada satu item ikut mengubah item lain.
func copyRecord(r Record) Record {
	cp := make(Record, len(r))
	for k, v := range r {
		cp[k] = v
	}
	return cp
}
