package api_test

import (
	"context"
	"strings"
	"testing"
)

// TestBackRelationExpand: expand relasi balik (PRD 2.3 contoh `expand=owner,comments`).
// <collection>_via_<field> atau <collection> saja (bila tidak ambigu) → array record yang
// menunjuk ke record ini, lolos rule view collection asalnya, bisa bertingkat & dipangkas fields.
func TestBackRelationExpand(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	mk := func(name string, fields ...map[string]any) {
		t.Helper()
		e.do("POST", "/api/admin/collections", map[string]any{"name": name})
		for _, f := range fields {
			if code, b := e.do("POST", "/api/admin/collections/"+name+"/fields", f); code != 201 {
				t.Fatalf("%s.%v: %d %v", name, f["name"], code, b)
			}
		}
	}
	mk("comments",
		map[string]any{"name": "body", "type": "text"},
		map[string]any{"name": "post", "type": "relation", "relationTo": "posts"},
		map[string]any{"name": "author", "type": "relation", "relationTo": "users"})
	// Dua relasi ke posts: nama pendek "links" ambigu.
	mk("links",
		map[string]any{"name": "note", "type": "text"},
		map[string]any{"name": "src", "type": "relation", "relationTo": "posts"},
		map[string]any{"name": "dst", "type": "relation", "relationTo": "posts"})

	_, u := e.do("POST", "/api/collections/users/records", map[string]any{
		"email": "rani@contoh.id", "password": "rahasia123", "passwordConfirm": "rahasia123", "name": "Rani"})
	post := func(title string) string {
		t.Helper()
		_, p := e.do("POST", "/api/collections/posts/records", map[string]any{"title": title})
		return p["id"].(string)
	}
	p1, p2, p3 := post("Satu"), post("Dua"), post("Tiga")
	for _, c := range []struct{ post, body string }{{p1, "pertama"}, {p1, "rahasia"}, {p1, "ketiga"}, {p2, "di dua"}} {
		if code, b := e.do("POST", "/api/collections/comments/records", map[string]any{"post": c.post, "body": c.body, "author": u["id"]}); code != 200 {
			t.Fatalf("comment: %d %v", code, b)
		}
	}
	e.do("POST", "/api/collections/links/records", map[string]any{"note": "1→2", "src": p1, "dst": p2})

	byTitle := func(out map[string]any) map[string]map[string]any {
		m := map[string]map[string]any{}
		for _, it := range out["items"].([]any) {
			r := it.(map[string]any)
			m[r["title"].(string)] = r
		}
		return m
	}
	bodies := func(rec map[string]any, key string) []string {
		exp, _ := rec["expand"].(map[string]any)
		list, _ := exp[key].([]any)
		var out []string
		for _, c := range list {
			out = append(out, c.(map[string]any)["body"].(string))
		}
		return out
	}

	for _, key := range []string{"comments", "comments_via_post"} {
		t.Run("array "+key, func(t *testing.T) {
			code, out := e.do("GET", "/api/collections/posts/records?expand="+key, nil)
			if code != 200 {
				t.Fatalf("%d %v", code, out)
			}
			m := byTitle(out)
			if got := strings.Join(bodies(m["Satu"], key), ","); got != "pertama,rahasia,ketiga" {
				t.Errorf("Satu: %q (urut created_at)", got)
			}
			if got := strings.Join(bodies(m["Dua"], key), ","); got != "di dua" {
				t.Errorf("Dua: %q", got)
			}
			if _, has := m["Tiga"]["expand"]; has {
				t.Errorf("Tiga tanpa komentar tidak boleh punya expand: %v", m["Tiga"])
			}
		})
	}

	t.Run("bertingkat dan fields", func(t *testing.T) {
		code, out := e.do("GET", "/api/collections/posts/records/"+p1+"?expand=comments.author,owner&fields=title,expand.comments.body", nil)
		if code != 200 {
			t.Fatalf("%d %v", code, out)
		}
		if _, has := out["id"]; has {
			t.Errorf("id tidak diminta di fields: %v", out)
		}
		list := out["expand"].(map[string]any)["comments"].([]any)
		if len(list) != 3 {
			t.Fatalf("comments %v", list)
		}
		for _, c := range list {
			if keys := len(c.(map[string]any)); keys != 1 {
				t.Errorf("comment harus dipangkas ke body saja: %v", c)
			}
		}
		code, out = e.do("GET", "/api/collections/posts/records/"+p1+"?expand=comments.author", nil)
		if code != 200 {
			t.Fatalf("%d %v", code, out)
		}
		first := out["expand"].(map[string]any)["comments"].([]any)[0].(map[string]any)
		if a, _ := first["expand"].(map[string]any)["author"].(map[string]any); a == nil || a["name"] != "Rani" {
			t.Errorf("author bertingkat tidak disematkan: %v", first)
		}
	})

	t.Run("rule view collection asal", func(t *testing.T) {
		e.setRule("posts", "list", "@public")
		e.setRule("posts", "view", "@public")
		// comments: rule view null (hanya superuser) → anonim tidak mendapat expand, tanpa error.
		code, out := e.anon("GET", "/api/collections/posts/records?expand=comments", nil)
		if code != 200 {
			t.Fatalf("%d %v", code, out)
		}
		for _, r := range byTitle(out) {
			if _, has := r["expand"]; has {
				t.Errorf("comments tidak boleh terlihat anonim: %v", r)
			}
		}
		e.setRule("comments", "view", `body != "rahasia"`)
		_, out = e.anon("GET", "/api/collections/posts/records?expand=comments", nil)
		if got := strings.Join(bodies(byTitle(out)["Satu"], "comments"), ","); got != "pertama,ketiga" {
			t.Errorf("baris yang ditolak rule view harus tersaring: %q", got)
		}
	})

	t.Run("nama ambigu dan salah", func(t *testing.T) {
		cases := map[string]string{
			"links":             "ambigu",
			"comments_via_nope": "tidak punya field relation “nope”",
			"comments_via_body": "tidak punya field relation “body”",
			"users":             "bukan relasi balik",
			"nope":              "bukan field relation",
			"_superusers":       "bukan field relation",
			"comments.nope":     "bukan field relation di comments",
			"owner.posts_via_x": "tidak punya field relation “x”",
		}
		for exp, want := range cases {
			// filter yang tidak cocok apa pun: validasi tetap jalan walau hasilnya kosong.
			code, out := e.do("GET", "/api/collections/posts/records?filter=title%3D%22zzz%22&expand="+exp, nil)
			if code != 400 || !strings.Contains(out["message"].(string), want) {
				t.Errorf("expand=%s: %d %v, want 400 mengandung %q", exp, code, out["message"], want)
			}
		}
		code, out := e.do("GET", "/api/collections/posts/records?expand=links_via_dst", nil)
		if code != 200 {
			t.Fatalf("%d %v", code, out)
		}
		exp, _ := byTitle(out)["Dua"]["expand"].(map[string]any)
		if list, _ := exp["links_via_dst"].([]any); len(list) != 1 {
			t.Errorf("links_via_dst di Dua: %v", byTitle(out)["Dua"])
		}
	})

	t.Run("batas per induk", func(t *testing.T) {
		if _, err := e.pool.Exec(context.Background(),
			`INSERT INTO comments (post, body) SELECT $1::uuid, 'banyak ' || g FROM generate_series(1, 130) g`, p3); err != nil {
			t.Fatal(err)
		}
		code, out := e.do("GET", "/api/collections/posts/records?expand=comments", nil)
		if code != 200 {
			t.Fatalf("%d %v", code, out)
		}
		m := byTitle(out)
		if n := len(bodies(m["Tiga"], "comments")); n != 100 {
			t.Errorf("Tiga: %d komentar, want batas 100", n)
		}
		if n := len(bodies(m["Satu"], "comments")); n != 3 {
			t.Errorf("batas satu induk tidak boleh memotong induk lain: Satu %d", n)
		}
	})
}
