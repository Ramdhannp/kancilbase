package schema

import "testing"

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
