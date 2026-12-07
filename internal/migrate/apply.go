package migrate

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// schemaChannel sama dengan collections.SchemaChannel: instance lain membuang cache
// collection setelah migrasi mengubah _collections.
const schemaChannel = "kancil_schema"

// ParseMetadata membaca baris metadata (setelah penanda "-- kancil:metadata") dari isi file.
// File tanpa penanda (mis. migrasi sistem atau SQL tulisan tangan) tidak punya metadata.
func ParseMetadata(sql string) ([]MetaChange, error) {
	idx := strings.Index(sql, MetadataMarker)
	if idx < 0 {
		return nil, nil
	}
	var out []MetaChange
	for i, line := range strings.Split(sql[idx+len(MetadataMarker):], "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "--") {
			return nil, fmt.Errorf("baris metadata %d bukan komentar: %q", i, line)
		}
		body := strings.TrimSpace(strings.TrimPrefix(line, "--"))
		if !strings.HasPrefix(body, "{") {
			continue // komentar biasa
		}
		var m MetaChange
		if err := json.Unmarshal([]byte(body), &m); err != nil {
			return nil, fmt.Errorf("metadata tidak valid di baris %d: %w", i, err)
		}
		if m.Collection == "" || (m.Op != OpCreate && m.Op != OpUpdate && m.Op != OpDelete) {
			return nil, fmt.Errorf("metadata baris %d: collection/op tidak valid", i)
		}
		out = append(out, m)
	}
	return out, nil
}

func marshal(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// ApplyMetadata menerapkan perubahan metadata ke _collections. Setiap perubahan menetapkan
// nilai "after" (bukan menambah), sehingga hasilnya sama walau diterapkan dari kondisi apa pun.
func ApplyMetadata(ctx context.Context, tx pgx.Tx, meta []MetaChange) error {
	for _, m := range meta {
		switch m.Op {
		case OpCreate:
			a := m.After
			if a == nil {
				return fmt.Errorf("metadata create %s tanpa after", m.Collection)
			}
			name := a.Name
			if name == "" {
				name = m.Collection
			}
			typ := a.Type
			if typ == "" {
				typ = "base"
			}
			rules := []byte(`{"list":null,"view":null,"create":null,"update":null,"delete":null}`)
			if a.Rules != nil {
				rules = marshal(a.Rules)
			}
			indexes := []byte(`[]`)
			if a.Indexes != nil {
				indexes = marshal(*a.Indexes)
			}
			fields := marshal(a.Fields)
			if a.Fields == nil {
				fields = []byte(`[]`)
			}
			q := `INSERT INTO _collections (id, name, type, fields, rules, indexes)
			      VALUES (coalesce(NULLIF($1, '')::uuid, gen_random_uuid()), $2, $3, $4, $5, $6)
			      ON CONFLICT (%s) DO UPDATE SET name = EXCLUDED.name, type = EXCLUDED.type,
			        fields = EXCLUDED.fields, rules = EXCLUDED.rules, indexes = EXCLUDED.indexes, updated_at = now()`
			conflict := "id"
			if m.ID == "" {
				conflict = "name"
			}
			if _, err := tx.Exec(ctx, fmt.Sprintf(q, conflict), m.ID, name, typ, fields, rules, indexes); err != nil {
				return fmt.Errorf("metadata create %s: %w", m.Collection, err)
			}
		case OpUpdate:
			a := m.After
			if a == nil {
				return fmt.Errorf("metadata update %s tanpa after", m.Collection)
			}
			sets := []string{"updated_at = now()"}
			var args []any
			add := func(col string, v any) {
				args = append(args, v)
				sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
			}
			if a.Name != "" {
				add("name", a.Name)
			}
			if a.Type != "" {
				add("type", a.Type)
			}
			if a.Fields != nil {
				add("fields", marshal(a.Fields))
			}
			if a.Rules != nil {
				add("rules", marshal(a.Rules))
			}
			if a.Indexes != nil {
				add("indexes", marshal(*a.Indexes))
			}
			// Cocokkan lewat id; bila tidak ada (mis. collection bawaan "users" yang id-nya
			// dibuat acak di tiap database), pakai nama sebelum perubahan.
			oldName := m.Collection
			if m.Before != nil && m.Before.Name != "" {
				oldName = m.Before.Name
			}
			set := `UPDATE _collections SET ` + strings.Join(sets, ", ") + ` WHERE `
			n := len(args) + 1
			tag, err := tx.Exec(ctx, set+fmt.Sprintf("id::text = $%d", n), append(args, m.ID)...)
			if err == nil && tag.RowsAffected() == 0 {
				tag, err = tx.Exec(ctx, set+fmt.Sprintf("name = $%d", n), append(args, oldName)...)
			}
			if err != nil {
				return fmt.Errorf("metadata update %s: %w", m.Collection, err)
			}
			if tag.RowsAffected() == 0 {
				return fmt.Errorf("metadata update %s: collection tidak ditemukan di _collections", m.Collection)
			}
		case OpDelete:
			tag, err := tx.Exec(ctx, `DELETE FROM _collections WHERE id::text = $1`, m.ID)
			if err == nil && tag.RowsAffected() == 0 {
				_, err = tx.Exec(ctx, `DELETE FROM _collections WHERE name = $1`, m.Collection)
			}
			if err != nil {
				return fmt.Errorf("metadata delete %s: %w", m.Collection, err)
			}
		}
	}
	return nil
}

// EnsureTable membuat tabel _migrations bila belum ada.
func EnsureTable(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, createMigrationsTable)
	return err
}

// RecordApplied mencatat migrasi sebagai sudah dijalankan (dipakai generator: database yang
// membuat file sudah berisi perubahannya, jadi tidak boleh menjalankannya lagi).
func RecordApplied(ctx context.Context, tx pgx.Tx, m Migration) error {
	if err := EnsureTable(ctx, tx); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO _migrations (file, checksum) VALUES ($1, $2)`, m.Name, m.Checksum())
	return err
}
