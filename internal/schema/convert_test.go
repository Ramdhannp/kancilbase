package schema

import (
	"errors"
	"strings"
	"testing"
)

func TestCanConvertType(t *testing.T) {
	cases := []struct {
		from, to string
		ok       bool
	}{
		{FieldText, FieldText, true},
		{FieldText, FieldNumber, true},
		{FieldText, FieldSelect, true},
		{FieldNumber, FieldText, true},
		{FieldBool, FieldNumber, true},
		{FieldNumber, FieldBool, false},
		{FieldDate, FieldNumber, false},
		{FieldRelation, FieldText, false},
		{FieldFile, FieldText, false},
		{FieldText, FieldRelation, false},
	}
	for _, c := range cases {
		if got := CanConvertType(c.from, c.to); got != c.ok {
			t.Errorf("%s → %s = %v, mau %v", c.from, c.to, got, c.ok)
		}
	}
}

func TestValidateTypeChangeMessages(t *testing.T) {
	var ve *ValidationError
	err := ValidateTypeChange(Field{Type: FieldRelation}, Field{Type: FieldText})
	if !errors.As(err, &ve) || ve.Field != "type" || !strings.Contains(ve.Message, "tidak bisa diubah setelah dibuat") {
		t.Fatalf("relation: %v", err)
	}
	err = ValidateTypeChange(Field{Type: FieldDate}, Field{Type: FieldNumber})
	if !errors.As(err, &ve) || !strings.Contains(ve.Message, "pilih: text") {
		t.Fatalf("date→number: %v", err)
	}
	if err := ValidateTypeChange(Field{Type: FieldText}, Field{Type: FieldJSON}); err != nil {
		t.Fatalf("text→json: %v", err)
	}
}

func TestAlterTypeSQL(t *testing.T) {
	cases := []struct {
		from, to string
		want     []string
	}{
		{FieldText, FieldSelect, nil}, // tipe database tetap text
		{FieldNumber, FieldText, []string{`ALTER TABLE "posts" ALTER COLUMN "v" TYPE text USING "v"::text`}},
		{FieldText, FieldNumber, []string{`ALTER TABLE "posts" ALTER COLUMN "v" TYPE double precision USING NULLIF(trim("v"), '')::double precision`}},
		{FieldNumber, FieldJSON, []string{`ALTER TABLE "posts" ALTER COLUMN "v" TYPE jsonb USING to_jsonb("v")`}},
		{FieldText, FieldBool, []string{
			`ALTER TABLE "posts" ALTER COLUMN "v" TYPE boolean USING NULLIF(lower(trim("v")), '')::boolean`,
			`UPDATE "posts" SET "v" = false WHERE "v" IS NULL`,
			`ALTER TABLE "posts" ALTER COLUMN "v" SET DEFAULT false, ALTER COLUMN "v" SET NOT NULL`,
		}},
		{FieldBool, FieldNumber, []string{
			`ALTER TABLE "posts" ALTER COLUMN "v" DROP DEFAULT, ALTER COLUMN "v" DROP NOT NULL`,
			`ALTER TABLE "posts" ALTER COLUMN "v" TYPE double precision USING CASE WHEN "v" THEN 1 ELSE 0 END`,
		}},
	}
	for _, c := range cases {
		got := AlterTypeSQL("posts", "v", c.from, c.to)
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s → %s:\n got %q\nwant %q", c.from, c.to, got, c.want)
		}
	}
}

func TestAlterColumnSQLRenameThenType(t *testing.T) {
	got := AlterColumnSQL("posts", Field{Name: "views", Type: FieldText}, Field{Name: "view_count", Type: FieldNumber, Required: true})
	want := []string{
		`ALTER TABLE "posts" RENAME COLUMN "views" TO "view_count"`,
		`ALTER TABLE "posts" ALTER COLUMN "view_count" TYPE double precision USING NULLIF(trim("view_count"), '')::double precision`,
		`ALTER TABLE "posts" ALTER COLUMN "view_count" SET NOT NULL`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestConversionFailuresSQLAlwaysSafe(t *testing.T) {
	for _, c := range [][2]string{{FieldNumber, FieldText}, {FieldBool, FieldNumber}, {FieldNumber, FieldJSON}, {FieldText, FieldText}} {
		if q := ConversionFailuresSQL("posts", "v", c[0], c[1]); q != "" {
			t.Errorf("%s → %s seharusnya tanpa cek, dapat %q", c[0], c[1], q)
		}
	}
	if q := ConversionFailuresSQL("posts", "v", FieldText, FieldDate); !strings.Contains(q, "_kb_can_cast") {
		t.Errorf("text → date: %q", q)
	}
}
