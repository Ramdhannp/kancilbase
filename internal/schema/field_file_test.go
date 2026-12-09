package schema

import (
	"strings"
	"testing"
)

func TestNormalizeFieldPublicOnlyForFile(t *testing.T) {
	if f := NormalizeField(Field{Name: "cover", Type: FieldFile, Public: true}); !f.Public || f.MaxSizeMB != DefaultFileSizeMB {
		t.Errorf("file: %+v", f)
	}
	for _, typ := range []string{FieldText, FieldNumber, FieldBool, FieldDate, FieldJSON, FieldSelect, FieldRelation} {
		if f := NormalizeField(Field{Name: "x", Type: typ, Public: true}); f.Public {
			t.Errorf("%s menyimpan public", typ)
		}
	}
}

func TestFileFieldMaxFiles(t *testing.T) {
	cases := []struct {
		in        int
		wantStore int
		multi     bool
		limit     int
		valid     bool
	}{
		{0, 0, false, 1, true},
		{1, 0, false, 1, true}, // bentuk tersimpan tunggal
		{2, 2, true, 2, true},
		{MaxFilesLimit, MaxFilesLimit, true, MaxFilesLimit, true},
		{MaxFilesLimit + 1, MaxFilesLimit + 1, true, MaxFilesLimit + 1, false},
		{-3, -3, false, 1, false},
	}
	for _, tc := range cases {
		f := NormalizeField(Field{Name: "fotos", Type: FieldFile, MaxFiles: tc.in})
		if f.MaxFiles != tc.wantStore || f.Multi() != tc.multi || f.FileLimit() != tc.limit || f.HasColumn() == tc.multi {
			t.Errorf("maxFiles %d: %+v multi=%v limit=%d", tc.in, f, f.Multi(), f.FileLimit())
		}
		if err := ValidateField(f, nil, ""); (err == nil) != tc.valid {
			t.Errorf("maxFiles %d: valid=%v, err=%v", tc.in, tc.valid, err)
		}
	}
	// Tipe lain tidak pernah multi.
	if f := NormalizeField(Field{Name: "x", Type: FieldText, MaxFiles: 5}); f.MaxFiles != 0 || f.Multi() || !f.HasColumn() {
		t.Errorf("text: %+v", f)
	}
}

func TestMultiFileFieldHasNoColumnInDDL(t *testing.T) {
	fields := []Field{
		{Name: "id", Type: FieldText},
		{Name: "fotos", Type: FieldFile, MaxFiles: 3},
		{Name: "cover", Type: FieldFile},
	}
	sql := CreateTableSQL("album", fields)[0]
	if strings.Contains(sql, `"fotos"`) || !strings.Contains(sql, `"cover" text`) {
		t.Errorf("CREATE TABLE:\n%s", sql)
	}
	if got := AddColumnSQL("album", fields[1]); len(got) != 0 {
		t.Errorf("AddColumnSQL multi = %v", got)
	}
	if got := DropFieldSQL("album", fields[1]); len(got) != 0 {
		t.Errorf("DropFieldSQL multi = %v", got)
	}
	if got := DropFieldSQL("album", fields[2]); len(got) != 1 {
		t.Errorf("DropFieldSQL single = %v", got)
	}
	multi2 := Field{Name: "fotos", Type: FieldFile, MaxFiles: 9}
	if got := AlterColumnSQL("album", fields[1], multi2); len(got) != 0 {
		t.Errorf("AlterColumnSQL multi→multi = %v", got)
	}
}
