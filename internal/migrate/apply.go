package migrate

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/schema"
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
			// Field yang akan hidden/hilang: dibaca dari database (bukan dari "before" file) sebelum
			// metadata ditimpa, lalu nilainya dibuang dari event realtime lama sesudahnya.
			var scrub []string
			if a.Fields != nil {
				var err error
				if scrub, err = fieldsToScrub(ctx, tx, m.ID, oldName, a.Fields); err != nil {
					return fmt.Errorf("metadata update %s: %w", m.Collection, err)
				}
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
			// Event realtime yang masih bisa di-replay ikut nama baru dan skema baru.
			if a.Name != "" && a.Name != oldName {
				if _, err := tx.Exec(ctx, `UPDATE _realtime_outbox SET collection = $1 WHERE collection = $2`, a.Name, oldName); err != nil {
					return fmt.Errorf("metadata update %s: %w", m.Collection, err)
				}
			}
			newName := oldName
			if a.Name != "" {
				newName = a.Name
			}
			for _, f := range scrub {
				if _, err := tx.Exec(ctx, `UPDATE _realtime_outbox SET data = data - $2::text WHERE collection = $1 AND data ? $2::text`, newName, f); err != nil {
					return fmt.Errorf("metadata update %s: %w", m.Collection, err)
				}
			}
			// Opsi public field file berlaku untuk berkas yang sudah ada: samakan di transaksi migrasi ini.
			for _, f := range a.Fields {
				if f.Type != schema.FieldFile {
					continue
				}
				if _, err := tx.Exec(ctx, `UPDATE _files SET is_public = $3
					WHERE target_collection = $1 AND target_field = $2 AND status IN ('pending', 'attached') AND is_public <> $3`,
					newName, f.Name, f.Public); err != nil {
					return fmt.Errorf("metadata update %s: %w", m.Collection, err)
				}
			}
		case OpDelete:
			tag, err := tx.Exec(ctx, `DELETE FROM _collections WHERE id::text = $1`, m.ID)
			if err == nil && tag.RowsAffected() == 0 {
				_, err = tx.Exec(ctx, `DELETE FROM _collections WHERE name = $1`, m.Collection)
			}
			if err != nil {
				return fmt.Errorf("metadata delete %s: %w", m.Collection, err)
			}
			if _, err := tx.Exec(ctx, `DELETE FROM _realtime_outbox WHERE collection = $1`, m.Collection); err != nil {
				return fmt.Errorf("metadata delete %s: %w", m.Collection, err)
			}
		}
	}
	return nil
}

// fieldsToScrub mengembalikan nama field di database yang akan menjadi hidden atau hilang bila
// metadata diganti dengan after. Collection yang belum ada menghasilkan daftar kosong (kasus
// "tidak ditemukan" dilaporkan oleh UPDATE sesudahnya).
func fieldsToScrub(ctx context.Context, tx pgx.Tx, id, name string, after []schema.Field) ([]string, error) {
	var raw []byte
	err := tx.QueryRow(ctx, `SELECT fields FROM _collections WHERE id::text = $1`, id).Scan(&raw)
	if err == pgx.ErrNoRows {
		err = tx.QueryRow(ctx, `SELECT fields FROM _collections WHERE name = $1`, name).Scan(&raw)
	}
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var current []schema.Field
	if err := json.Unmarshal(raw, &current); err != nil {
		return nil, err
	}
	next := make(map[string]schema.Field, len(after))
	for _, f := range after {
		next[f.Name] = f
	}
	var out []string
	for _, f := range current {
		if n, ok := next[f.Name]; !ok || (n.Hidden && !f.Hidden) {
			out = append(out, f.Name)
		}
	}
	return out, nil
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
	// Semua pemanggil adalah perubahan lewat admin (generator): lama eksekusinya tidak diukur.
	_, err := tx.Exec(ctx, recordSQL, m.Name, m.Checksum(), ViaUI, nil, "", "")
	return err
}
