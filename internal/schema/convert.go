package schema

import "strings"

// TypeConversions adalah tipe tujuan yang boleh untuk setiap tipe field yang sudah ada.
// Hanya konversi yang bisa dilakukan Postgres lewat ALTER COLUMN ... TYPE ... USING tanpa
// kehilangan arti data. relation dan file tidak bisa diubah. Sama dengan ui/src/lib/fieldType.ts.
var TypeConversions = map[string][]string{
	FieldText:     {FieldNumber, FieldBool, FieldDate, FieldJSON, FieldSelect},
	FieldNumber:   {FieldText, FieldJSON},
	FieldBool:     {FieldText, FieldNumber},
	FieldDate:     {FieldText},
	FieldSelect:   {FieldText},
	FieldJSON:     {FieldText},
	FieldRelation: nil,
	FieldFile:     nil,
}

// CanConvertType melaporkan apakah field bertipe from boleh diubah menjadi to.
func CanConvertType(from, to string) bool {
	if from == to {
		return true
	}
	for _, t := range TypeConversions[from] {
		if t == to {
			return true
		}
	}
	return false
}

// ValidateTypeChange memeriksa perubahan tipe field (tanpa melihat data).
func ValidateTypeChange(before, after Field) error {
	if CanConvertType(before.Type, after.Type) {
		return nil
	}
	if len(TypeConversions[before.Type]) == 0 {
		return invalid("type", "Tipe %s tidak bisa diubah setelah dibuat.", before.Type)
	}
	return invalid("type", "Tipe %s tidak bisa diubah ke %s; pilih: %s.", before.Type, after.Type, strings.Join(TypeConversions[before.Type], ", "))
}

// usingExpr adalah ekspresi USING untuk ALTER COLUMN ... TYPE (col sudah di-quote).
func usingExpr(col, from, to string) string {
	switch {
	case to == FieldText:
		return col + "::text"
	case from == FieldBool && to == FieldNumber:
		return "CASE WHEN " + col + " THEN 1 ELSE 0 END"
	case to == FieldJSON && from == FieldNumber:
		return "to_jsonb(" + col + ")"
	case to == FieldJSON:
		return "NULLIF(" + col + ", '')::jsonb"
	case to == FieldBool:
		return "NULLIF(lower(trim(" + col + ")), '')::boolean"
	default:
		return "NULLIF(trim(" + col + "), '')::" + sqlTypes[to]
	}
}

// AlterTypeSQL menghasilkan statement untuk mengubah tipe kolom; kosong bila tipe database
// tidak berubah (mis. text → select yang hanya mengubah validasi di metadata).
// Panggil ConversionFailuresSQL dulu: nilai yang gagal dikonversi membuat ALTER ini error.
func AlterTypeSQL(table, column, from, to string) []string {
	if from == to {
		return nil
	}
	t, c := Ident(table), Ident(column)
	var stmts []string
	// bool selalu NOT NULL DEFAULT false (lihat ColumnDef); lepas dulu sebelum tipe diganti.
	if from == FieldBool {
		stmts = append(stmts, "ALTER TABLE "+t+" ALTER COLUMN "+c+" DROP DEFAULT, ALTER COLUMN "+c+" DROP NOT NULL")
	}
	if sqlTypes[from] != sqlTypes[to] {
		stmts = append(stmts, "ALTER TABLE "+t+" ALTER COLUMN "+c+" TYPE "+sqlTypes[to]+" USING "+usingExpr(c, from, to))
	}
	if to == FieldBool {
		stmts = append(stmts,
			"UPDATE "+t+" SET "+c+" = false WHERE "+c+" IS NULL",
			"ALTER TABLE "+t+" ALTER COLUMN "+c+" SET DEFAULT false, ALTER COLUMN "+c+" SET NOT NULL",
		)
	}
	return stmts
}

// ConversionFailuresSQL menghasilkan query yang menghitung baris yang nilainya tidak bisa
// dikonversi, beserta sampai 5 contoh nilai: SELECT count, samples (text[]).
// Argumen $1 berisi daftar pilihan (text[]) untuk tujuan select; abaikan untuk tipe lain.
// Untuk select → select (daftar pilihan diubah) query memeriksa nilai yang tidak lagi ada di daftar.
// Kosong bila konversinya selalu berhasil. Butuh fungsi _kb_can_cast dari migrasi sistem 0008.
func ConversionFailuresSQL(table, column, from, to string) string {
	// select → select: daftar pilihan berubah; nilai lama harus tetap ada di daftar baru.
	if from == FieldSelect && to == FieldSelect {
		return failuresQuery(table, column, "NOT ("+Ident(column)+" = ANY($1::text[]))")
	}
	if from == to || to == FieldText || (from == FieldBool && to == FieldNumber) || (from == FieldNumber && to == FieldJSON) {
		return ""
	}
	c := Ident(column)
	var bad string
	switch to {
	case FieldSelect:
		bad = "NOT (" + c + " = ANY($1::text[]))"
	case FieldBool:
		// Lebih ketat dari cast boolean Postgres: hanya bentuk yang juga diterima UI.
		bad = "lower(trim(" + c + ")) NOT IN ('true','false','t','f','1','0','yes','no')"
	default:
		bad = "NOT _kb_can_cast(trim(" + c + "), '" + sqlTypes[to] + "')"
	}
	return failuresQuery(table, column, bad)
}

func failuresQuery(table, column, bad string) string {
	c := Ident(column)
	where := c + " IS NOT NULL AND trim(" + c + ") <> '' AND " + bad
	return "SELECT count(*)::int, COALESCE((SELECT array_agg(v) FROM (SELECT DISTINCT left(" + c + "::text, 60) AS v FROM " + Ident(table) +
		" WHERE " + where + " LIMIT 5) s), '{}') FROM " + Ident(table) + " WHERE " + where
}
