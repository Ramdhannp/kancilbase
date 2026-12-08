package records

import (
	"fmt"
	"strings"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// MaxFields membatasi jumlah entri ?fields= per request.
const MaxFields = 100

// projection adalah hasil parse ?fields=.
//
//	fields=id,title           → hanya id dan title (expand utuh bila diminta lewat ?expand=)
//	fields=*,expand.owner.name → semua field, dan dari owner hanya name
//	fields=title,expand.owner  → title + record owner utuh
//
// Kolom yang tidak diminta tidak dibaca dari database sama sekali.
type projection struct {
	all    bool            // semua field level atas
	top    map[string]bool // field level atas yang diminta
	expand map[string]map[string]bool
	// expandFiltered: fields menyebut expand.*, sehingga relasi yang tidak disebut tidak dikirim.
	expandFiltered bool
	tree           expandTree
}

func fieldsError(format string, a ...any) error {
	return &schema.ValidationError{Field: "fields", Message: fmt.Sprintf(format, a...)}
}

// parseProjection memvalidasi ?fields= dan ?expand= terhadap field yang terlihat.
// Field di dalam expand.<relasi>.<field> divalidasi saat relasi di-expand.
func parseProjection(c *schema.Collection, fields, expandNames []string) (*projection, error) {
	visible := map[string]schema.Field{}
	for _, f := range visibleFields(c) {
		visible[f.Name] = f
	}
	tree, err := parseExpand(c, expandNames)
	if err != nil {
		return nil, err
	}
	expandSet := map[string]bool{}
	for name := range tree {
		expandSet[name] = true
	}
	p := &projection{all: len(fields) == 0, top: map[string]bool{}, expand: map[string]map[string]bool{}, tree: tree}
	if len(fields) > MaxFields {
		return nil, fieldsError("Maksimal %d entri di fields.", MaxFields)
	}
	for _, name := range fields {
		switch {
		case name == "*":
			p.all = true
		case name == "expand":
			p.expandFiltered = true
			for rel := range expandSet {
				p.expand[rel] = nil
			}
		case strings.HasPrefix(name, "expand."):
			parts := strings.SplitN(strings.TrimPrefix(name, "expand."), ".", 2)
			rel := parts[0]
			if !expandSet[rel] {
				return nil, fieldsError("“%s” butuh expand=%s.", name, rel)
			}
			p.expandFiltered = true
			if len(parts) == 1 {
				p.expand[rel] = nil // record relasi utuh
				continue
			}
			sub := parts[1]
			if strings.Contains(sub, ".") {
				return nil, fieldsError("“%s”: expand bertingkat belum didukung di fields.", name)
			}
			set, seen := p.expand[rel]
			if seen && set == nil {
				continue // sudah utuh
			}
			if set == nil {
				set = map[string]bool{}
				p.expand[rel] = set
			}
			set[sub] = true
		default:
			if _, ok := visible[name]; !ok {
				return nil, fieldsError("Field “%s” tidak ada.", name)
			}
			p.top[name] = true
		}
	}
	return p, nil
}

// columns adalah field yang perlu dibaca: yang diminta + kolom relasi untuk expand.
func (p *projection) columns(c *schema.Collection) []schema.Field {
	need := map[string]bool{}
	for k := range p.top {
		need[k] = true
	}
	for rel := range p.tree {
		need[rel] = true
		need["id"] = true // relasi balik dicocokkan lewat id record induk
	}
	var out []schema.Field
	for _, f := range visibleFields(c) {
		if p.all || need[f.Name] {
			out = append(out, f)
		}
	}
	return out
}

// apply membuang kolom bantu dan memangkas record expand.
func (p *projection) apply(rec Record) Record {
	out := rec
	if !p.all {
		out = Record{}
		for f := range p.top {
			out[f] = rec[f]
		}
	}
	exp, ok := rec["expand"].(map[string]any)
	if !ok {
		delete(out, "expand")
		return out
	}
	if !p.expandFiltered {
		out["expand"] = exp
		return out
	}
	kept := map[string]any{}
	pick := func(r Record, set map[string]bool) Record {
		if set == nil {
			return r
		}
		sub := Record{}
		for f := range set {
			sub[f] = r[f]
		}
		return sub
	}
	for rel, set := range p.expand {
		switch v := exp[rel].(type) {
		case Record: // relasi maju
			kept[rel] = pick(v, set)
		case []Record: // relasi balik
			list := make([]Record, len(v))
			for i, r := range v {
				list[i] = pick(r, set)
			}
			kept[rel] = list
		}
	}
	if len(kept) > 0 {
		out["expand"] = kept
	} else {
		delete(out, "expand")
	}
	return out
}

// checkExpandFields memastikan expand.<relasi>.<field> merujuk field terlihat di collection tujuan.
func (p *projection) checkExpandFields(rel string, target *schema.Collection) error {
	visible := map[string]bool{}
	for _, f := range visibleFields(target) {
		visible[f.Name] = true
	}
	for f := range p.expand[rel] {
		if !visible[f] && f != "expand" { // "expand" = pertahankan expand tingkat berikutnya
			return fieldsError("Field “%s” tidak ada di %s.", f, target.Name)
		}
	}
	return nil
}
