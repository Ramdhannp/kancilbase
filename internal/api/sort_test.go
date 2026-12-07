package api_test

import (
	"net/url"
	"strings"
	"testing"
)

func TestSortMultiColumn(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	for _, p := range []map[string]any{
		{"title": "b", "status": "published", "views": 5},
		{"title": "a", "status": "published", "views": 5},
		{"title": "c", "status": "draft", "views": 9},
		{"title": "d", "status": "draft"}, // views null
		{"title": "e", "status": "published", "views": 1},
	} {
		if code, b := e.do("POST", "/api/collections/posts/records", p); code != 200 {
			t.Fatalf("seed: %d %v", code, b)
		}
	}
	order := func(sort string) (int, string, map[string]any) {
		code, body := e.do("GET", "/api/collections/posts/records?fields=title&sort="+url.QueryEscape(sort), nil)
		var got []string
		items, _ := body["items"].([]any)
		for _, it := range items {
			got = append(got, it.(map[string]any)["title"].(string))
		}
		return code, strings.Join(got, ""), body
	}
	cases := map[string]string{
		"views,title":          "eabcd", // naik, null di akhir
		"-views,-title":        "cbaed", // turun, null tetap di akhir
		"-views,title":         "cabed",
		"+status,-views,title": "cdabe",
		"status, -title":       "dceba",
		"title":                "abcde",
		"-title":               "edcba",
	}
	for s, want := range cases {
		code, got, body := order(s)
		if code != 200 || got != want {
			t.Errorf("sort=%q: %d got %q want %q %v", s, code, got, want, body)
		}
	}
	// Seri dipecah oleh id: pagination tetap stabil (tanpa baris ganda/hilang).
	_, p1 := e.do("GET", "/api/collections/posts/records?fields=id&sort=status&perPage=2&page=1", nil)
	_, p2 := e.do("GET", "/api/collections/posts/records?fields=id&sort=status&perPage=2&page=2", nil)
	_, p3 := e.do("GET", "/api/collections/posts/records?fields=id&sort=status&perPage=2&page=3", nil)
	seen := map[any]bool{}
	for _, p := range []map[string]any{p1, p2, p3} {
		for _, it := range p["items"].([]any) {
			id := it.(map[string]any)["id"]
			if seen[id] {
				t.Fatalf("pagination with ties repeated %v", id)
			}
			seen[id] = true
		}
	}
	if len(seen) != 5 {
		t.Fatalf("pagination lost rows: %d", len(seen))
	}
	if code, got, _ := order("@random"); code != 200 || len(got) != 5 {
		t.Errorf("@random: %d %q", code, got)
	}
	for _, bad := range []string{"secret", "title,-title", "nope", "@random,@random", "id,created_at,updated_at,title,status,views,featured,meta,published_at"} {
		code, body := e.do("GET", "/api/collections/posts/records?sort="+url.QueryEscape(bad), nil)
		data, _ := body["data"].(map[string]any)
		if code != 400 || data["sort"] == nil {
			t.Errorf("sort=%q: want 400 data.sort, got %d %v", bad, code, body)
		}
	}
}
