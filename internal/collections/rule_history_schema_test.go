package collections_test

import (
	"strings"
	"testing"
)

// TestRuleHistorySchema: baris _logs jenis rule_change wajib berbentuk sah (0009), baris log lain
// bebas, dan riwayat lintas collection punya index sendiri (di _rule_changes sejak 0010).
func TestRuleHistorySchema(t *testing.T) {
	svc, ctx, _ := newFieldTypeSvc(t)
	const id = "00000000-0000-4000-8000-000000000001"
	ok := `{"kind":"rule_change","collectionId":"` + id + `","collection":"posts","op":"list","before":null,"after":"@public","actor":"admin@contoh.id","reason":"","recordedIn":""}`
	insert := func(data string) error {
		_, err := svc.Pool.Exec(ctx, `INSERT INTO _logs (message, data) VALUES ('uji', $1::jsonb)`, data)
		return err
	}
	if err := insert(ok); err != nil {
		t.Fatalf("baris sah ditolak: %v", err)
	}
	for _, other := range []string{`{"kind":"lain","op":"apa saja"}`, `{"apa":"saja"}`} {
		if err := insert(other); err != nil {
			t.Errorf("log jenis lain ditolak: %v", err)
		}
	}
	if _, err := svc.Pool.Exec(ctx, `INSERT INTO _logs (message) VALUES ('tanpa data')`); err != nil {
		t.Errorf("log tanpa data ditolak: %v", err)
	}
	bad := map[string]string{
		"collectionId bukan uuid": strings.Replace(ok, id, "posts", 1),
		"tanpa collection":        strings.Replace(ok, `"collection":"posts",`, "", 1),
		"op tak dikenal":          strings.Replace(ok, `"op":"list"`, `"op":"read"`, 1),
		"after angka":             strings.Replace(ok, `"after":"@public"`, `"after":1`, 1),
		"before objek":            strings.Replace(ok, `"before":null`, `"before":{}`, 1),
		"tidak berubah":           strings.Replace(ok, `"before":null`, `"before":"@public"`, 1),
		"tanpa actor":             strings.Replace(ok, `"actor":"admin@contoh.id",`, "", 1),
		"reason angka":            strings.Replace(ok, `"reason":""`, `"reason":5`, 1),
	}
	for name, data := range bad {
		if err := insert(data); err == nil || !strings.Contains(err.Error(), "_logs_rule_change_shape") {
			t.Errorf("%s: diterima (%v)", name, err)
		}
	}
	var n int
	if err := svc.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_indexes WHERE tablename = '_rule_changes' AND indexname = '_rule_changes_recent_idx'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("index riwayat lintas collection: %d %v", n, err)
	}
}
