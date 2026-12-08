package records

import (
	"context"
	"strconv"
	"strings"

	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/jackc/pgx/v5"
)

// LabelFields adalah field yang dipakai sebagai label record (urutan prioritas), sama dengan
// LABEL_FIELDS di ui/src/lib/records.ts. Bila tidak ada, label = id.
var LabelFields = []string{"name", "title", "email", "slug", "body"}

// Batas daftar opsi per request.
const (
	DefaultOptionsLimit = 20
	MaxOptionsLimit     = 100
)

// Option adalah satu pilihan untuk field select (Value) atau relation (ID + Label).
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// OptionsResult adalah isi pemilih nilai sebuah field di form record admin.
type OptionsResult struct {
	Field string `json:"field"`
	Type  string `json:"type"`
	// Collection tujuan untuk relation.
	Collection string   `json:"collection,omitempty"`
	LabelField string   `json:"labelField,omitempty"`
	Items      []Option `json:"items"`
	// HasMore: ada opsi lain di luar Limit (persempit dengan q).
	HasMore bool `json:"hasMore"`
}

// OptionsQuery: Q mencari (tanpa beda huruf besar/kecil) di label atau awalan id;
// IDs meresolusi id tertentu menjadi label (untuk nilai yang sudah terpilih) dan mengabaikan Q.
type OptionsQuery struct {
	Q     string
	IDs   []string
	Limit int
}

// LabelField memilih field label collection: field pertama di LabelFields yang ada dan tidak hidden.
func LabelField(c *schema.Collection) string {
	for _, name := range LabelFields {
		if f, ok := c.Field(name); ok && !f.Hidden {
			return name
		}
	}
	return "id"
}

// FieldOptions mengembalikan pilihan nilai untuk field select atau relation. Untuk relation,
// target adalah collection tujuan; hanya untuk superuser (admin UI), jadi rule tidak dievaluasi.
func (s *Service) FieldOptions(ctx context.Context, c *schema.Collection, fieldName string, target *schema.Collection, q OptionsQuery) (*OptionsResult, error) {
	f, ok := c.Field(fieldName)
	if !ok || f.Hidden {
		return nil, &schema.ValidationError{Field: "field", Message: "Field “" + fieldName + "” tidak ada."}
	}
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultOptionsLimit
	}
	if limit > MaxOptionsLimit {
		limit = MaxOptionsLimit
	}
	res := &OptionsResult{Field: f.Name, Type: f.Type, Items: []Option{}}
	switch f.Type {
	case schema.FieldSelect:
		needle := strings.ToLower(strings.TrimSpace(q.Q))
		for _, o := range f.Options {
			if needle != "" && !strings.Contains(strings.ToLower(o), needle) {
				continue
			}
			if len(res.Items) == limit {
				res.HasMore = true
				break
			}
			res.Items = append(res.Items, Option{Value: o, Label: o})
		}
		return res, nil
	case schema.FieldRelation:
		if target == nil || target.Name != f.RelationTo {
			return nil, &schema.ValidationError{Field: "field", Message: "Collection tujuan relation tidak ditemukan."}
		}
		res.Collection = target.Name
		res.LabelField = LabelField(target)
		items, more, err := s.relationOptions(ctx, target, res.LabelField, q, limit)
		if err != nil {
			return nil, err
		}
		res.Items, res.HasMore = items, more
		return res, nil
	default:
		return nil, &schema.ValidationError{Field: "field", Message: "Opsi hanya tersedia untuk field select dan relation."}
	}
}

func (s *Service) relationOptions(ctx context.Context, target *schema.Collection, labelField string, q OptionsQuery, limit int) ([]Option, bool, error) {
	label := schema.Ident(labelField) + "::text"
	sql := "SELECT id::text, COALESCE(" + label + ", '') FROM " + schema.Ident(target.Name)
	var args []any
	switch {
	case len(q.IDs) > 0:
		// Id yang bukan uuid valid tidak cocok dengan apa pun (bukan error 500).
		sql += " WHERE id::text = ANY($1::text[])"
		args = append(args, q.IDs)
		limit = len(q.IDs)
	case strings.TrimSpace(q.Q) != "":
		sql += " WHERE " + label + " ILIKE $1 OR id::text LIKE $2"
		needle := strings.TrimSpace(q.Q)
		args = append(args, "%"+escapeLike(needle)+"%", escapeLike(strings.ToLower(needle))+"%")
	}
	sql += " ORDER BY " + label + " NULLS LAST, id LIMIT " + strconv.Itoa(limit+1)

	rows, err := s.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, false, err
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Option, error) {
		var o Option
		err := r.Scan(&o.Value, &o.Label)
		if o.Label == "" {
			o.Label = o.Value
		}
		return o, err
	})
	if err != nil {
		return nil, false, err
	}
	more := len(items) > limit
	if more {
		items = items[:limit]
	}
	return items, more, nil
}

// escapeLike meng-escape % _ \ agar teks pencarian dicari apa adanya.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
