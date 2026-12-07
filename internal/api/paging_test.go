package api_test

import (
	"fmt"
	"testing"
)

func TestPaginationMeta(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	for i := 1; i <= 7; i++ {
		e.do("POST", "/api/collections/posts/records", map[string]any{"title": fmt.Sprintf("p%d", i), "views": i})
	}
	meta := func(q string) (int, []float64, int) {
		code, b := e.do("GET", "/api/collections/posts/records?"+q, nil)
		if code != 200 {
			return code, nil, 0
		}
		return code, []float64{b["page"].(float64), b["perPage"].(float64), b["totalItems"].(float64), b["totalPages"].(float64)}, len(b["items"].([]any))
	}
	cases := []struct {
		q     string
		want  []float64
		items int
	}{
		{"", []float64{1, 30, 7, 1}, 7},                        // default
		{"perPage=3", []float64{1, 3, 7, 3}, 3},                // halaman pertama
		{"perPage=3&page=3", []float64{3, 3, 7, 3}, 1},         // halaman terakhir sebagian
		{"perPage=3&page=9", []float64{9, 3, 7, 3}, 0},         // di luar jangkauan: 200 kosong
		{"perPage=3&filter=views>5", []float64{1, 3, 2, 1}, 2}, // total ikut filter
		{"perPage=3&filter=views>99", []float64{1, 3, 0, 0}, 0},
		{"perPage=3&page=2&skipTotal=true", []float64{2, 3, -1, -1}, 3},
		{"perPage=500", []float64{1, 500, 7, 1}, 7},
	}
	for _, c := range cases {
		code, got, n := meta(c.q)
		if code != 200 || fmt.Sprint(got) != fmt.Sprint(c.want) || n != c.items {
			t.Errorf("%q: %d meta=%v items=%d, want %v items=%d", c.q, code, got, n, c.want, c.items)
		}
	}
	// Halaman berurutan menutup semua record tanpa duplikat.
	seen := map[string]bool{}
	for p := 1; p <= 3; p++ {
		_, b := e.do("GET", fmt.Sprintf("/api/collections/posts/records?perPage=3&page=%d&sort=views", p), nil)
		for _, it := range b["items"].([]any) {
			seen[it.(map[string]any)["title"].(string)] = true
		}
	}
	if len(seen) != 7 {
		t.Errorf("pages cover %d records, want 7", len(seen))
	}
	for _, q := range []string{"perPage=0", "perPage=501", "page=-1", "skipTotal=maybe"} {
		code, body := e.do("GET", "/api/collections/posts/records?"+q, nil)
		if code != 400 {
			t.Errorf("%q: want 400, got %d %v", q, code, body)
		}
	}
}
