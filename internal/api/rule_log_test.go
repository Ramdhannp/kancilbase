package api_test

import (
	"fmt"
	"net/url"
	"testing"
)

// TestRuleLogFiltersAndPaging: riwayat rule bisa disaring (collection, op, pelaku, waktu, teks,
// mode, belum-tercatat), dihitung total-nya, dan dibaca per halaman dengan cursor stabil.
func TestRuleLogFiltersAndPaging(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	e.do("POST", "/api/admin/collections", map[string]any{"name": "notes"})
	patch := func(coll, op string, rule any, reason string) {
		t.Helper()
		code, b := e.do("PATCH", "/api/admin/collections/"+coll+"/rules", map[string]any{"rules": map[string]any{op: rule}, "reason": reason})
		if code != 200 {
			t.Fatalf("patch %s.%s: %d %v", coll, op, code, b)
		}
	}
	patch("posts", "list", "@public", "buka list")
	patch("posts", "view", `status = "published"`, "")
	patch("posts", "list", nil, "tutup 50% lagi")
	patch("notes", "list", "@public", "")
	patch("notes", "delete", `@request.auth.id != ""`, "")

	get := func(path string, args ...string) (int, map[string]any) {
		q := url.Values{}
		for i := 0; i+1 < len(args); i += 2 {
			q.Set(args[i], args[i+1])
		}
		return e.do("GET", path+"?"+q.Encode(), nil)
	}
	count := func(path string, args ...string) int {
		t.Helper()
		code, b := get(path, args...)
		if code != 200 {
			t.Fatalf("%s %v: %d %v", path, args, code, b)
		}
		if n := len(b["items"].([]any)); n != int(b["total"].(float64)) && b["nextCursor"] == nil {
			t.Fatalf("total %v != items %d", b["total"], n)
		}
		return int(b["total"].(float64))
	}
	const all = "/api/admin/rules/history"
	for _, c := range []struct {
		name string
		args []string
		want int
	}{
		{"semua", nil, 5},
		{"collection nama", []string{"collection", "notes"}, 2},
		{"op tunggal", []string{"op", "list"}, 3},
		{"op ganda", []string{"op", "view,delete"}, 2},
		{"pelaku", []string{"actor", "superuser"}, 5},
		{"pelaku lain", []string{"actor", "orang lain"}, 0},
		{"teks di alasan", []string{"q", "buka"}, 1},
		{"teks literal persen", []string{"q", "50%"}, 1},
		{"teks tidak menjadi wildcard", []string{"q", "%"}, 1},
		{"teks di rule", []string{"q", "published"}, 1},
		{"teks nama collection", []string{"q", "NOTES"}, 2},
		{"since masa depan", []string{"since", "2999-01-01"}, 0},
		{"until masa depan", []string{"until", "2999-01-01"}, 5},
		{"since lampau", []string{"since", "2000-01-01T00:00:00Z"}, 5},
		{"env dev", []string{"env", "dev"}, 5},
		{"env production", []string{"env", "production"}, 0},
		{"belum tercatat", []string{"unrecorded", "true"}, 5},
		{"gabungan", []string{"collection", "posts", "op", "list"}, 2},
	} {
		if got := count(all, c.args...); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	// Per collection memakai saringan yang sama dan tidak bocor ke collection lain.
	if got := count("/api/admin/collections/posts/rules/history", "op", "list"); got != 2 {
		t.Errorf("per collection: %d", got)
	}

	// Halaman cursor: 5 entri dibaca 2-2-1 tanpa duplikat dan tetap berurutan.
	seen := map[string]bool{}
	cursor, pages := "", 0
	for {
		args := []string{"limit", "2"}
		if cursor != "" {
			args = append(args, "cursor", cursor)
		}
		code, b := get(all, args...)
		if code != 200 {
			t.Fatalf("page: %d %v", code, b)
		}
		pages++
		if b["total"].(float64) != 5 {
			t.Errorf("total per halaman: %v", b["total"])
		}
		for _, it := range b["items"].([]any) {
			id := it.(map[string]any)["id"].(string)
			if seen[id] {
				t.Errorf("duplikat %s", id)
			}
			seen[id] = true
		}
		next, _ := b["nextCursor"].(string)
		if next == "" {
			break
		}
		cursor = next
		if pages > 5 {
			t.Fatal("cursor tidak berhenti")
		}
	}
	if len(seen) != 5 || pages != 3 {
		t.Errorf("entri %d, halaman %d", len(seen), pages)
	}
	// Entri baru di tengah paging tidak menggeser halaman berikutnya.
	_, first := get(all, "limit", "2")
	patch("notes", "view", "@public", "")
	_, second := get(all, "limit", "2", "cursor", first["nextCursor"].(string))
	if fmt.Sprint(second["items"].([]any)[0].(map[string]any)["collection"]) != "posts" {
		t.Errorf("halaman kedua bergeser: %v", second["items"])
	}

	// Validasi parameter dan akses.
	for _, bad := range [][]string{
		{"op", "read"}, {"since", "kemarin"}, {"until", "2020-13-45"}, {"env", "staging"},
		{"unrecorded", "mungkin"}, {"limit", "0"}, {"cursor", "abc"}, {"cursor", "999999"},
		{"since", "2024-02-01", "until", "2024-01-01"},
	} {
		if code, b := get(all, bad...); code != 400 {
			t.Errorf("%v: %d %v", bad, code, b)
		}
	}
	if code, _ := get("/api/admin/collections/tidak_ada/rules/history"); code != 404 {
		t.Errorf("collection tak ada: %d", code)
	}
	if code, _ := e.anon("GET", all, nil); code != 401 {
		t.Errorf("anon: %d", code)
	}
	// Collection yang sudah dihapus tetap bisa dicari lewat namanya.
	e.do("DELETE", "/api/admin/collections/notes?confirm=notes", nil)
	if got := count(all, "collection", "notes"); got != 3 {
		t.Errorf("collection terhapus: %d", got)
	}
}
