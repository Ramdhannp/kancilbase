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
	for name := range tree {
		if err := checkRelation(c, name); err != nil {
			return nil, err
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

// expand mengisi rec["expand"][relasi] secara rekursif: satu query per relasi per tingkat
// (bukan per record), dan hanya record relasi yang lolos rule view collection tujuan.
// proj (boleh nil) memvalidasi expand.<relasi>.<field> di tingkat pertama.
func (s *Service) expand(ctx context.Context, c *schema.Collection, items []Record, tree expandTree, proj *projection, allow Expander) error {
	if len(tree) == 0 || len(items) == 0 || allow == nil {
		return nil
	}
	for _, name := range tree.names() {
		if err := checkRelation(c, name); err != nil {
			return err
		}
		f, _ := c.Field(name)
		target, cond, ok := allow(ctx, f.RelationTo)
		if target != nil {
			if proj != nil {
				if err := proj.checkExpandFields(name, target); err != nil {
					return err
				}
			}
			// Validasi tingkat berikutnya walau record relasi tidak boleh dilihat,
			// supaya path yang salah selalu dibalas 400.
			for child := range tree[name] {
				if err := checkRelation(target, child); err != nil {
					return err
				}
			}
		}
		if !ok || cond.none() {
			continue // tidak boleh dilihat: relasi tidak di-expand, tanpa error
		}
		idSet := map[string]bool{}
		var ids []string
		for _, it := range items {
			if id, ok := it[name].(string); ok && !idSet[id] {
				idSet[id] = true
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		rows, err := s.Pool.Query(ctx,
			`SELECT `+selectList(target)+` FROM `+schema.Ident(target.Name)+` `+Alias+
				` WHERE `+Alias+`.id = ANY(`+cond.param(1)+`::uuid[]) AND `+cond.sql(),
			append(append([]any{}, cond.Args...), ids)...)
		if err != nil {
			return err
		}
		related, err := scanRecords(rows)
		if err != nil {
			return err
		}
		// Tingkat berikutnya untuk semua record relasi sekaligus.
		if err := s.expand(ctx, target, related, tree[name], nil, allow); err != nil {
			return err
		}
		byID := map[string]Record{}
		for _, r := range related {
			byID[r["id"].(string)] = r
		}
		for _, it := range items {
			id, _ := it[name].(string)
			rel, ok := byID[id]
			if !ok {
				continue
			}
			exp, _ := it["expand"].(map[string]any)
			if exp == nil {
				exp = map[string]any{}
				it["expand"] = exp
			}
			// Record relasi yang sama bisa dipakai beberapa item; salinan dangkal mencegah
			// pemangkasan fields pada satu item ikut mengubah item lain.
			cp := make(Record, len(rel))
			for k, v := range rel {
				cp[k] = v
			}
			exp[name] = cp
		}
	}
	return nil
}
