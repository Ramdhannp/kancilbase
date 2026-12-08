package collections

import (
	"context"
	"sort"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// FieldMeta adalah metadata satu field untuk jalur REST otomatis. Kemampuan diturunkan dari
// aturan yang sama dengan pemakainya: filter (filter.Compile menolak field hidden), sort
// (records.ParseSort hanya field terlihat), dan expand (records: relation yang tidak hidden).
type FieldMeta struct {
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	Required   bool     `json:"required"`
	Hidden     bool     `json:"hidden"`
	System     bool     `json:"system"`
	RelationTo string   `json:"relationTo,omitempty"`
	Options    []string `json:"options,omitempty"`
	Filterable bool     `json:"filterable"`
	Sortable   bool     `json:"sortable"`
	Expandable bool     `json:"expandable"`
}

// RelationRef menunjuk field relation di collection lain yang mengarah ke collection ini.
type RelationRef struct {
	Collection string `json:"collection"`
	Field      string `json:"field"`
	Required   bool   `json:"required"`
	// Expand: nama ?expand= relasi balik ("<collection>_via_<field>"); kosong bila tidak bisa
	// disematkan (field relation hidden, atau collection asal internal).
	Expand string `json:"expand,omitempty"`
}

// CollectionMeta adalah entri registri: collection beserta metadata turunan yang sering dipakai.
type CollectionMeta struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	IsSystem bool   `json:"isSystem"`
	// Routable: dilayani di /api/collections (nama tidak berawalan "_").
	Routable bool `json:"routable"`
	// LabelField: field label record (schema.LabelField), dipakai pemilih relasi.
	LabelField string      `json:"labelField"`
	Fields     []FieldMeta `json:"fields"`
	// Incoming: relation dari collection lain ke collection ini (urut nama).
	Incoming []RelationRef `json:"incoming"`

	collection *schema.Collection
	fields     map[string]int
}

// Collection definisi asli (jangan diubah: dibagi antar-request).
func (m *CollectionMeta) Collection() *schema.Collection { return m.collection }

// Field metadata satu field berdasarkan nama.
func (m *CollectionMeta) Field(name string) (FieldMeta, bool) {
	i, ok := m.fields[name]
	if !ok {
		return FieldMeta{}, false
	}
	return m.Fields[i], true
}

// RegistrySnapshot isi registri pada satu waktu.
type RegistrySnapshot struct {
	// Generation naik setiap kali registri dibangun ulang dari _collections.
	Generation  uint64            `json:"generation"`
	LoadedAt    time.Time         `json:"loadedAt"`
	Collections []*CollectionMeta `json:"collections"`
}

func buildMeta(all []*schema.Collection) map[string]*CollectionMeta {
	out := make(map[string]*CollectionMeta, len(all))
	for _, c := range all {
		m := &CollectionMeta{
			ID: c.ID, Name: c.Name, Type: c.Type, IsSystem: c.IsSystem,
			Routable: IsRoutable(c), LabelField: schema.LabelField(c),
			Fields: make([]FieldMeta, 0, len(c.Fields)), Incoming: []RelationRef{},
			collection: c, fields: make(map[string]int, len(c.Fields)),
		}
		for _, f := range c.Fields {
			m.fields[f.Name] = len(m.Fields)
			m.Fields = append(m.Fields, FieldMeta{
				Name: f.Name, Type: f.Type, Required: f.Required, Hidden: f.Hidden, System: f.System,
				RelationTo: f.RelationTo, Options: f.Options,
				Filterable: !f.Hidden,
				Sortable:   !f.Hidden,
				Expandable: !f.Hidden && f.Type == schema.FieldRelation,
			})
		}
		out[c.Name] = m
	}
	for _, c := range all {
		for _, f := range c.Fields {
			if f.Type != schema.FieldRelation {
				continue
			}
			if target := out[f.RelationTo]; target != nil {
				ref := RelationRef{Collection: c.Name, Field: f.Name, Required: f.Required}
				if !f.Hidden && IsRoutable(c) {
					ref.Expand = c.Name + "_via_" + f.Name
				}
				target.Incoming = append(target.Incoming, ref)
			}
		}
	}
	for _, m := range out {
		sort.Slice(m.Incoming, func(i, j int) bool {
			a, b := m.Incoming[i], m.Incoming[j]
			if a.Collection != b.Collection {
				return a.Collection < b.Collection
			}
			return a.Field < b.Field
		})
	}
	return out
}

// Meta mencari entri registri (nama atau id) dari cache, sama seperti Lookup.
func (s *Service) Meta(ctx context.Context, idOrName string) (*CollectionMeta, error) {
	if err := s.ensureFresh(ctx); err != nil {
		return nil, err
	}
	s.cache.mu.RLock()
	defer s.cache.mu.RUnlock()
	c := s.cache.findLocked(idOrName)
	if c == nil {
		return nil, ErrNotFound
	}
	return s.cache.meta[c.Name], nil
}

// Registry mengembalikan seluruh isi registri (urut nama), memuat ulang bila kedaluwarsa.
func (s *Service) Registry(ctx context.Context) (*RegistrySnapshot, error) {
	if err := s.ensureFresh(ctx); err != nil {
		return nil, err
	}
	s.cache.mu.RLock()
	defer s.cache.mu.RUnlock()
	snap := &RegistrySnapshot{Generation: s.cache.generation, LoadedAt: s.cache.loadedAt, Collections: make([]*CollectionMeta, 0, len(s.cache.meta))}
	for _, m := range s.cache.meta {
		snap.Collections = append(snap.Collections, m)
	}
	sort.Slice(snap.Collections, func(i, j int) bool { return snap.Collections[i].Name < snap.Collections[j].Name })
	return snap, nil
}
