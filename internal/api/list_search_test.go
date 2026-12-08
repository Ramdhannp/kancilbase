package api_test

import (
	"net/url"
	"testing"
)

// TestListSearchContract mengunci kontrak pencarian cepat UI: kata kunci dicari dengan `~`
// (tanpa beda huruf besar/kecil) di semua field teks & select yang terlihat, digabung OR,
// lalu di-AND dengan filter builder. Rule list tetap berlaku dan tidak bisa ditembus `||`.
func TestListSearchContract(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	e.setRule("posts", "list", `status = "published"`)
	seed := []map[string]any{
		{"title": "Belajar Go", "status": "published", "views": 10},
		{"title": "belajar postgres", "status": "published", "views": 50},
		{"title": "Diskon 50% hari ini", "status": "published", "views": 5},
		{"title": "snake_case vs camelCase", "status": "published", "views": 1},
		{"title": `Kutip "ganda" & 'tunggal'`, "status": "published", "views": 2},
		{"title": "Belajar rahasia", "status": "draft", "views": 99},
		{"title": "Lain", "status": "published", "views": 3, "secret": "belajar"},
		// Umpan: cocok bila % dan _ diperlakukan sebagai wildcard LIKE.
		{"title": "Hemat 50 ribu", "status": "published", "views": 4},
		{"title": "tree cat", "status": "published", "views": 6},
	}
	for _, r := range seed {
		if code, out := e.do("POST", "/api/collections/posts/records", r); code != 200 {
			t.Fatalf("seed: %d %v", code, out)
		}
	}
	search := func(filter string, extra string) (int, map[string]any) {
		t.Helper()
		return e.anon("GET", "/api/collections/posts/records?sort=title&filter="+url.QueryEscape(filter)+extra, nil)
	}
	titles := func(out map[string]any) []string {
		var ts []string
		for _, it := range out["items"].([]any) {
			ts = append(ts, it.(map[string]any)["title"].(string))
		}
		return ts
	}
	cases := []struct {
		name, filter string
		want         []string
	}{
		// Bentuk persis keluaran searchFilter() di UI.
		{"tanpa beda huruf", `(title ~ "BELAJAR" || status ~ "BELAJAR")`, []string{"Belajar Go", "belajar postgres"}},
		{"persen literal", `(title ~ "50%" || status ~ "50%")`, []string{"Diskon 50% hari ini"}},
		{"underscore literal", `(title ~ "e_c" || status ~ "e_c")`, []string{"snake_case vs camelCase"}},
		{"kutip ganda di-escape", `(title ~ "\"ganda\"" || status ~ "\"ganda\"")`, []string{`Kutip "ganda" & 'tunggal'`}},
		{"kedua kutip", `(title ~ "\"ganda\" & 'tunggal'" || status ~ "\"ganda\" & 'tunggal'")`, []string{`Kutip "ganda" & 'tunggal'`}},
		{"cocok di select", `(title ~ "publish" || status ~ "publish")`, nil}, // diisi di bawah: semua published
		{"gabung builder", `((title ~ "belajar" || status ~ "belajar")) && (views >= 20)`, []string{"belajar postgres"}},
		{"rule tidak tembus OR", `(title ~ "rahasia" || status ~ "rahasia") || id != ""`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, out := search(c.filter, "")
			if code != 200 {
				t.Fatalf("status %d: %v", code, out)
			}
			got := titles(out)
			switch c.name {
			case "cocok di select":
				if len(got) != 8 {
					t.Fatalf("want 8 published, got %v", got)
				}
				return
			case "rule tidak tembus OR":
				for _, g := range got {
					if g == "Belajar rahasia" {
						t.Fatalf("record draft bocor lewat ||: %v", got)
					}
				}
				if len(got) != 8 {
					t.Fatalf("want 8 published, got %v", got)
				}
				return
			}
			if len(got) != len(c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("got %v, want %v", got, c.want)
				}
			}
			if int(out["totalItems"].(float64)) != len(c.want) {
				t.Errorf("totalItems %v, want %d", out["totalItems"], len(c.want))
			}
		})
	}

	t.Run("field hidden tidak bisa dicari", func(t *testing.T) {
		if code, out := search(`secret ~ "belajar"`, ""); code != 400 {
			t.Fatalf("status %d, want 400: %v", code, out)
		}
	})
	t.Run("paging hasil pencarian", func(t *testing.T) {
		f := `(title ~ "a" || status ~ "a")`
		code, out := search(f, "&perPage=2&page=2")
		if code != 200 {
			t.Fatalf("status %d: %v", code, out)
		}
		if out["page"].(float64) != 2 || out["perPage"].(float64) != 2 || out["totalItems"].(float64) != 8 || out["totalPages"].(float64) != 4 {
			t.Fatalf("metadata salah: %v", out)
		}
		if len(out["items"].([]any)) != 2 {
			t.Fatalf("items %v", out["items"])
		}
		code, out = search(f, "&perPage=2&page=9")
		if code != 200 || len(out["items"].([]any)) != 0 || out["totalItems"].(float64) != 8 {
			t.Fatalf("halaman di luar jangkauan: %d %v", code, out)
		}
		code, out = search(f, "&perPage=2&skipTotal=true")
		if code != 200 || out["totalItems"].(float64) != -1 || len(out["items"].([]any)) != 2 {
			t.Fatalf("skipTotal: %d %v", code, out)
		}
	})
	t.Run("kata kunci tidak ditemukan", func(t *testing.T) {
		code, out := search(`(title ~ "zzz" || status ~ "zzz")`, "")
		if code != 200 || out["totalItems"].(float64) != 0 || out["totalPages"].(float64) != 0 {
			t.Fatalf("%d %v", code, out)
		}
		if items, ok := out["items"].([]any); !ok || len(items) != 0 {
			t.Fatalf("items harus [] : %v", out["items"])
		}
	})
}
