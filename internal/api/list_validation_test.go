package api_test

import (
	"net/url"
	"strings"
	"testing"
)

// TestListFilterSortValidation: filter/sort yang salah dibalas 400 dengan pesan jelas dan detail
// terstruktur (data.filter.pos / data.sort.item) supaya klien bisa menandai bagian yang salah.
func TestListFilterSortValidation(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	list := func(query string) (int, map[string]any) {
		t.Helper()
		return e.do("GET", "/api/collections/posts/records?"+query, nil)
	}

	filters := []struct {
		filter, msg string
		pos         int // -1 = tidak dicek
	}{
		{`nope = 1`, `Field “nope” tidak ada di posts`, 0},
		{`title = "a" && nope = 1`, `Field “nope” tidak ada`, 15},
		{`secret = "x"`, `tidak bisa dipakai di filter`, 0},
		{`owner.password_hash = "x"`, `tidak bisa dipakai di filter`, -1},
		{`views ~ "x"`, `hanya untuk teks`, 0},
		{`views > "abc"`, `harus berupa angka`, 0},
		{`published_at > "kemarin"`, `bukan tanggal yang valid`, 0},
		{`featured > true`, `tidak berlaku untuk boolean`, 0},
		{`title =`, `nilai pembanding belum ada`, 7},
		{`(title = "a"`, `Kurung tutup`, 12},
		{`title == "a"`, `ditemukan "="`, 7},
		{`title`, `Diharapkan operator pembanding`, 5},
	}
	for _, c := range filters {
		t.Run("filter "+c.filter, func(t *testing.T) {
			code, out := list("filter=" + url.QueryEscape(c.filter))
			if code != 400 {
				t.Fatalf("status %d, want 400: %v", code, out)
			}
			d, _ := out["data"].(map[string]any)["filter"].(map[string]any)
			if d == nil || d["code"] != "invalid_filter" {
				t.Fatalf("data.filter %v", out["data"])
			}
			if msg, _ := d["message"].(string); !strings.Contains(msg, c.msg) || msg != out["message"] {
				t.Errorf("message %q, want mengandung %q", msg, c.msg)
			}
			if c.pos >= 0 {
				if pos, ok := d["pos"].(float64); !ok || int(pos) != c.pos {
					t.Errorf("pos %v, want %d", d["pos"], c.pos)
				}
			}
		})
	}

	sorts := []struct{ sort, item, msg string }{
		{"nope", "nope", "Tidak bisa mengurutkan berdasarkan “nope”"},
		{"-secret", "-secret", "Tidak bisa mengurutkan berdasarkan “secret”"},
		{"title,-title", "-title", "lebih dari sekali"},
		{"-", "-", "Tanda “-” harus diikuti nama field"},
		{"title,+", "+", "Tanda “+” harus diikuti nama field"},
		{"--title", "--title", "hanya boleh satu"},
		{"owner.name", "owner.name", "lewat relasi"},
		{"@random,@random", "@random", "hanya boleh sekali"},
		{"id,title,views,featured,status,owner,created_at,updated_at,meta", "", "Maksimal 8"},
	}
	for _, c := range sorts {
		t.Run("sort "+c.sort, func(t *testing.T) {
			code, out := list("sort=" + url.QueryEscape(c.sort))
			if code != 400 {
				t.Fatalf("status %d, want 400: %v", code, out)
			}
			d, _ := out["data"].(map[string]any)["sort"].(map[string]any)
			if d == nil || d["code"] != "invalid_sort" {
				t.Fatalf("data.sort %v", out["data"])
			}
			if !strings.Contains(d["message"].(string), c.msg) {
				t.Errorf("message %q, want mengandung %q", d["message"], c.msg)
			}
			got, _ := d["item"].(string)
			if got != c.item {
				t.Errorf("item %q, want %q", got, c.item)
			}
		})
	}

	for _, ok := range []string{
		"filter=" + url.QueryEscape(`status = "arsip"`), // bukan pilihan: sah, hasilnya kosong
		"filter=" + url.QueryEscape(`created_at > @now-7d && views >= 0`),
		"sort=" + url.QueryEscape(" -views , title ,"),
		"sort=" + url.QueryEscape("@random,-title"),
		"sort=,,",
	} {
		if code, out := list(ok); code != 200 {
			t.Errorf("%s: status %d: %v", ok, code, out)
		}
	}

	// Pemanggil yang ditolak rule list selalu mendapat 200 kosong, apa pun filter/sort-nya:
	// pesan validasi tidak boleh membocorkan nama field ke pemanggil tanpa akses.
	t.Run("ditolak rule tidak membocorkan skema", func(t *testing.T) {
		for _, q := range []string{"filter=" + url.QueryEscape("nope = 1"), "sort=nope", "sort=secret", "fields=nope"} {
			code, out := e.anon("GET", "/api/collections/posts/records?"+q, nil)
			if code != 200 || len(out["items"].([]any)) != 0 {
				t.Errorf("%s: %d %v", q, code, out)
			}
		}
	})
}
