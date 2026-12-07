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
	expandSet := map[string]bool{}
	for _, name := range expandNames {
		if f, ok := visible[name]; !ok || f.Type != schema.FieldRelation {
			return nil, &schema.ValidationError{Field: "expand", Message: fmt.Sprintf("“%s” bukan field relation.", name)}
		}
		expandSet[name] = true
	}
	p := &projection{all: len(fields) == 0, top: map[string]bool{}, expand: map[string]map[string]bool{}}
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
func (p *projection) columns(c *schema.Collection, expandNames []string) []schema.Field {
	need := map[string]bool{}
	for k := range p.top {
		need[k] = true
	}
	for _, rel := range expandNames {
		need[rel] = true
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
	for rel, set := range p.expand {
		r, ok := exp[rel].(Record)
		if !ok {
			continue
		}
		if set == nil {
			kept[rel] = r
			continue
		}
		sub := Record{}
		for f := range set {
			sub[f] = r[f]
		}
		kept[rel] = sub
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
		if !visible[f] {
			return fieldsError("Field “%s” tidak ada di %s.", f, target.Name)
		}
	}
	return nil
}
