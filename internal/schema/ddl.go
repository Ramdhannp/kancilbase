package schema

import (
	"strings"

	"github.com/jackc/pgx/v5"
)

// Ident meng-quote identifier Postgres dengan aman.
func Ident(name string) string { return pgx.Identifier{name}.Sanitize() }

var sqlTypes = map[string]string{
	FieldText:     "text",
	FieldNumber:   "double precision",
	FieldBool:     "boolean",
	FieldDate:     "timestamptz",
	FieldJSON:     "jsonb",
	FieldRelation: "uuid",
	FieldFile:     "text",
	FieldSelect:   "text",
}

// ColumnDef menghasilkan definisi kolom untuk CREATE TABLE / ADD COLUMN.
func ColumnDef(f Field) string {
	switch f.Name {
	case "id":
		return Ident("id") + " uuid PRIMARY KEY DEFAULT gen_random_uuid()"
	case "created_at", "updated_at":
		return Ident(f.Name) + " timestamptz NOT NULL DEFAULT now()"
	}
	var b strings.Builder
	b.WriteString(Ident(f.Name))
	b.WriteString(" ")
	b.WriteString(sqlTypes[f.Type])
	// bool selalu punya nilai (default false), jadi "wajib" tidak berlaku.
	if f.Type == FieldBool {
		b.WriteString(" NOT NULL DEFAULT false")
	} else if f.Required {
		b.WriteString(" NOT NULL")
	}
	if f.Type == FieldRelation && f.RelationTo != "" {
		b.WriteString(" REFERENCES ")
		b.WriteString(Ident(f.RelationTo))
		b.WriteString(" (" + Ident("id") + ")")
	}
	return b.String()
}

// CreateTableSQL menghasilkan statement pembuatan tabel collection.
func CreateTableSQL(name string, fields []Field) []string {
	var cols []string
	for _, f := range fields {
		if f.HasColumn() {
			cols = append(cols, "  "+ColumnDef(f))
		}
	}
	stmts := []string{"CREATE TABLE " + Ident(name) + " (\n" + strings.Join(cols, ",\n") + "\n)"}
	for _, f := range fields {
		if f.Name == "email" {
			stmts = append(stmts, "CREATE UNIQUE INDEX "+Ident(name+"_email_lower_idx")+" ON "+Ident(name)+" (lower("+Ident("email")+"))")
		}
	}
	return stmts
}

// RenameTableSQL mengganti nama tabel; foreign key yang merujuknya ikut mengikuti.
func RenameTableSQL(from, to string) []string {
	stmts := []string{"ALTER TABLE " + Ident(from) + " RENAME TO " + Ident(to)}
	// Index email ikut di-rename agar penamaan tetap konsisten.
	stmts = append(stmts, "ALTER INDEX IF EXISTS "+Ident(from+"_email_lower_idx")+" RENAME TO "+Ident(to+"_email_lower_idx"))
	return stmts
}

// DropTableSQL menghapus tabel collection.
func DropTableSQL(name string) []string {
	return []string{"DROP TABLE " + Ident(name)}
}
