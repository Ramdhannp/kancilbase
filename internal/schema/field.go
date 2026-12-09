package schema

import (
	"regexp"
	"strings"
)

// ReservedFieldNames tidak boleh dipakai untuk field buatan pengguna.
var ReservedFieldNames = []string{"id", "created_at", "updated_at", "collection_id", "expand"}

var mimePattern = regexp.MustCompile(`^[a-zA-Z]+/[a-zA-Z0-9.+*-]+$`)

var fieldTypes = map[string]bool{
	FieldText: true, FieldNumber: true, FieldBool: true, FieldDate: true,
	FieldJSON: true, FieldRelation: true, FieldFile: true, FieldSelect: true,
}

// MaxFileSizeMB adalah batas atas ukuran file per field.
const MaxFileSizeMB = 100

// DefaultFileSizeMB dipakai bila field file tidak menentukan batas.
const DefaultFileSizeMB = 5

// NormalizeField merapikan input: trim, buang opsi yang tidak relevan untuk tipenya.
func NormalizeField(f Field) Field {
	f.Name = strings.TrimSpace(f.Name)
	f.System = false // field sistem hanya dibuat oleh KancilBase sendiri
	if f.Type == FieldBool {
		f.Required = false
	}
	if f.Type != FieldRelation {
		f.RelationTo = ""
	}
	if f.Type == FieldSelect {
		f.Options = trimList(f.Options)
	} else {
		f.Options = nil
	}
	if f.Type == FieldFile {
		f.MimeTypes = trimList(f.MimeTypes)
		if f.MaxSizeMB == 0 {
			f.MaxSizeMB = DefaultFileSizeMB
		}
		if f.MaxFiles == 1 {
			f.MaxFiles = 0 // bentuk tersimpan tunggal: tanpa maxFiles
		}
	} else {
		f.MaxFiles = 0
		f.MimeTypes = nil
		f.MaxSizeMB = 0
		f.Public = false
	}
	return f
}

func trimList(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ValidateField memeriksa satu field terhadap field lain di collection yang sama.
// ignoreName diisi saat mengubah field (nama lamanya boleh dipakai lagi).
func ValidateField(f Field, existing []Field, ignoreName string) error {
	switch {
	case f.Name == "":
		return invalid("name", "Nama wajib diisi.")
	case !namePattern.MatchString(f.Name):
		return invalid("name", "Gunakan huruf kecil, angka, dan “_”, diawali huruf.")
	case len(f.Name) > MaxNameLen:
		return invalid("name", "Maksimal %d karakter.", MaxNameLen)
	}
	if f.Name != ignoreName {
		for _, r := range ReservedFieldNames {
			if f.Name == r {
				return invalid("name", "“%s” adalah nama yang dipakai sistem.", f.Name)
			}
		}
		for _, e := range existing {
			if e.Name == f.Name {
				return invalid("name", "Field “%s” sudah ada.", f.Name)
			}
		}
	}
	if !fieldTypes[f.Type] {
		return invalid("type", "Tipe field tidak dikenal.")
	}
	switch f.Type {
	case FieldRelation:
		if f.RelationTo == "" {
			return invalid("relationTo", "Pilih collection tujuan.")
		}
	case FieldSelect:
		if len(f.Options) == 0 {
			return invalid("options", "Isi minimal satu pilihan.")
		}
		seen := map[string]bool{}
		for _, o := range f.Options {
			if seen[o] {
				return invalid("options", "Ada pilihan yang dobel.")
			}
			seen[o] = true
		}
	case FieldFile:
		if f.MaxSizeMB <= 0 || f.MaxSizeMB > MaxFileSizeMB {
			return invalid("maxSizeMB", "Isi angka 0–%d MB.", MaxFileSizeMB)
		}
		for _, m := range f.MimeTypes {
			if !mimePattern.MatchString(m) {
				return invalid("mimeTypes", "Format MIME tidak valid, mis. image/png.")
			}
		}
		if f.MaxFiles < 0 || f.MaxFiles > MaxFilesLimit {
			return invalid("maxFiles", "Isi angka 1–%d.", MaxFilesLimit)
		}
	}
	return nil
}

// AddColumnSQL menambah kolom untuk field baru.
// Field berkas banyak (maxFiles > 1) tidak punya kolom, jadi hasilnya kosong.
func AddColumnSQL(table string, f Field) []string {
	if !f.HasColumn() {
		return nil
	}
	return []string{"ALTER TABLE " + Ident(table) + " ADD COLUMN " + ColumnDef(f)}
}

// DropColumnSQL menghapus kolom (data di kolom itu hilang permanen).
func DropColumnSQL(table, column string) []string {
	return []string{"ALTER TABLE " + Ident(table) + " DROP COLUMN " + Ident(column)}
}

// DropFieldSQL seperti DropColumnSQL untuk sebuah field; kosong bila field tidak punya kolom.
func DropFieldSQL(table string, f Field) []string {
	if !f.HasColumn() {
		return nil
	}
	return DropColumnSQL(table, f.Name)
}

// AlterColumnSQL mengubah field yang sudah ada: nama, tipe (hanya konversi yang lolos
// ValidateTypeChange, lihat AlterTypeSQL), dan NOT NULL. Kosong bila perubahannya cuma di metadata.
func AlterColumnSQL(table string, before, after Field) []string {
	// Perpindahan tunggal ↔ banyak berkas menambah atau membuang kolom (UpdateField menolaknya bila ada data).
	switch {
	case !before.HasColumn() && !after.HasColumn():
		return nil
	case before.HasColumn() && !after.HasColumn():
		return DropColumnSQL(table, before.Name)
	case !before.HasColumn() && after.HasColumn():
		return AddColumnSQL(table, after)
	}
	var stmts []string
	if before.Name != after.Name {
		stmts = append(stmts, "ALTER TABLE "+Ident(table)+" RENAME COLUMN "+Ident(before.Name)+" TO "+Ident(after.Name))
	}
	stmts = append(stmts, AlterTypeSQL(table, after.Name, before.Type, after.Type)...)
	// Kolom bool selalu NOT NULL tanpa flag required; AlterTypeSQL sudah melepasnya saat keluar dari bool.
	wasRequired := before.Required && before.Type != FieldBool
	if wasRequired != after.Required && after.Type != FieldBool {
		action := "DROP"
		if after.Required {
			action = "SET"
		}
		stmts = append(stmts, "ALTER TABLE "+Ident(table)+" ALTER COLUMN "+Ident(after.Name)+" "+action+" NOT NULL")
	}
	return stmts
}

// RulesUsingField mengembalikan operasi yang rule-nya menyebut nama field.
func RulesUsingField(r Rules, field string) []string {
	pattern := regexp.MustCompile(`(^|[^\w.@])` + regexp.QuoteMeta(field) + `(\b|\.)`)
	var ops []string
	for _, item := range []struct {
		op   string
		rule *string
	}{{"list", r.List}, {"view", r.View}, {"create", r.Create}, {"update", r.Update}, {"delete", r.Delete}} {
		if item.rule != nil && pattern.MatchString(*item.rule) {
			ops = append(ops, item.op)
		}
	}
	return ops
}
