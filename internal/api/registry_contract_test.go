package api_test

import (
	"encoding/json"
	"net/url"
	"testing"
)

type regField struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Hidden     bool   `json:"hidden"`
	Filterable bool   `json:"filterable"`
	Sortable   bool   `json:"sortable"`
	Expandable bool   `json:"expandable"`
}

type regCollection struct {
	Name     string     `json:"name"`
	Routable bool       `json:"routable"`
	Fields   []regField `json:"fields"`
	Incoming []struct {
		Collection string `json:"collection"`
		Field      string `json:"field"`
		Expand     string `json:"expand"`
	} `json:"incoming"`
}

type regSnapshot struct {
	Generation  uint64          `json:"generation"`
	Collections []regCollection `json:"collections"`
}

func (e *testEnv) registry() regSnapshot {
	e.t.Helper()
	code, _, raw := e.rawReq("GET", "/api/admin/registry", nil, map[string]string{superuserHeader: "1"})
	if code != 200 {
		e.t.Fatalf("registry: %d %s", code, raw)
	}
	var snap regSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		e.t.Fatal(err)
	}
	return snap
}

func (s regSnapshot) find(name string) *regCollection {
	for i := range s.Collections {
		if s.Collections[i].Name == name {
			return &s.Collections[i]
		}
	}
	return nil
}

// TestAutoEndpointRegistryContract: metadata registri (GET /api/admin/registry) dan perilaku
// endpoint data otomatis harus selalu cocok. Untuk SETIAP collection routable dan SETIAP field:
// filterable/sortable/expandable = true → REST menerima; false → REST menolak (400). Relasi masuk
// dengan nama expand bisa disematkan; yang tanpa nama ditolak. Perubahan skema saat berjalan
// langsung terlihat di keduanya tanpa restart.
func TestAutoEndpointRegistryContract(t *testing.T) {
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
	mk("audits", map[string]any{"name": "post", "type": "relation", "relationTo": "posts", "hidden": true})

	_, user := e.do("POST", "/api/collections/users/records", map[string]any{
		"email": "rani@contoh.id", "password": "rahasia123", "passwordConfirm": "rahasia123", "name": "Rani"})
	seed := map[string]any{
		"title": "Halo kancil", "status": "published", "views": 42, "featured": true,
		"meta": map[string]any{"a": 1}, "published_at": "2026-12-01T09:00:00Z", "owner": user["id"], "secret": "s",
	}
	code, post := e.do("POST", "/api/collections/posts/records", seed)
	if code != 200 {
		t.Fatalf("seed post: %d %v", code, post)
	}
	e.do("POST", "/api/collections/comments/records", map[string]any{"body": "mantap", "post": post["id"], "author": user["id"]})

	get := func(coll, query string) int {
		t.Helper()
		code, _ := e.do("GET", "/api/collections/"+coll+"/records?"+query, nil)
		return code
	}
	expect := func(ok bool) int {
		if ok {
			return 200
		}
		return 400
	}

	snap := e.registry()
	checked := 0
	for _, c := range snap.Collections {
		if !c.Routable {
			continue
		}
		for _, f := range c.Fields {
			cases := map[string]bool{
				"filter=" + url.QueryEscape(f.Name+" != null"): f.Filterable,
				"sort=-" + f.Name:  f.Sortable,
				"expand=" + f.Name: f.Expandable,
				"fields=" + f.Name: !f.Hidden,
			}
			for q, ok := range cases {
				if got := get(c.Name, q); got != expect(ok) {
					t.Errorf("%s.%s (%s): REST %d, registri bilang %v", c.Name, f.Name, q, got, ok)
				}
				checked++
			}
		}
		for _, in := range c.Incoming {
			name := in.Expand
			if name == "" {
				name = in.Collection + "_via_" + in.Field
			}
			if got := get(c.Name, "expand="+name); got != expect(in.Expand != "") {
				t.Errorf("%s ← %s.%s (expand=%s): REST %d, registri expand=%q", c.Name, in.Collection, in.Field, name, got, in.Expand)
			}
			checked++
		}
	}
	if checked < 60 {
		t.Fatalf("terlalu sedikit kasus diperiksa (%d): registri kosong?", checked)
	}
	posts := snap.find("posts")
	wantIncoming := map[string]string{"comments.post": "comments_via_post", "audits.post": ""}
	for _, in := range posts.Incoming {
		key := in.Collection + "." + in.Field
		if want, ok := wantIncoming[key]; ok {
			if in.Expand != want {
				t.Errorf("incoming %s expand=%q, want %q", key, in.Expand, want)
			}
			delete(wantIncoming, key)
		}
	}
	if len(wantIncoming) > 0 {
		t.Errorf("incoming posts kurang: %v", wantIncoming)
	}

	// Setiap tipe field bisa dicari dengan nilainya sendiri dan kembali utuh.
	t.Run("round-trip per tipe", func(t *testing.T) {
		lits := map[string]string{
			"title": `"Halo kancil"`, "status": `"published"`, "views": `42`, "featured": `true`,
			"published_at": `"2026-12-01T09:00:00Z"`, "owner": `"` + user["id"].(string) + `"`,
		}
		for field, lit := range lits {
			code, out := e.do("GET", "/api/collections/posts/records?filter="+url.QueryEscape(field+" = "+lit), nil)
			if code != 200 || out["totalItems"].(float64) != 1 {
				t.Errorf("filter %s = %s: %d %v", field, lit, code, out)
			}
		}
		_, got := e.do("GET", "/api/collections/posts/records/"+post["id"].(string), nil)
		for _, k := range []string{"title", "status", "views", "featured", "owner"} {
			if want, _ := json.Marshal(seed[k]); string(mustJSON(got[k])) != string(want) {
				t.Errorf("%s: %v, want %v", k, got[k], seed[k])
			}
		}
		if _, leaked := got["secret"]; leaked {
			t.Error("secret ikut dikirim")
		}
	})

	t.Run("perubahan skema langsung berlaku", func(t *testing.T) {
		gen := e.registry().Generation
		if code, b := e.do("POST", "/api/admin/collections/posts/fields", map[string]any{"name": "subtitle", "type": "text"}); code != 201 {
			t.Fatalf("add field: %d %v", code, b)
		}
		snap := e.registry()
		if snap.Generation <= gen {
			t.Errorf("generation tidak naik: %d → %d", gen, snap.Generation)
		}
		if f := fieldOf(snap.find("posts"), "subtitle"); f == nil || !f.Filterable || !f.Sortable {
			t.Fatalf("subtitle di registri: %+v", f)
		}
		if got := get("posts", "filter="+url.QueryEscape(`subtitle = "x"`)+"&sort=subtitle"); got != 200 {
			t.Errorf("REST belum mengenal subtitle: %d", got)
		}

		if code, b := e.do("PATCH", "/api/admin/collections/posts/fields/subtitle", map[string]any{"name": "subtitle", "type": "text", "hidden": true}); code != 200 {
			t.Fatalf("hide field: %d %v", code, b)
		}
		if f := fieldOf(e.registry().find("posts"), "subtitle"); f == nil || f.Filterable || f.Sortable {
			t.Fatalf("subtitle hidden di registri: %+v", f)
		}
		if got := get("posts", "filter="+url.QueryEscape(`subtitle = "x"`)); got != 400 {
			t.Errorf("filter field yang baru di-hidden: %d", got)
		}

		if code, b := e.do("DELETE", "/api/admin/collections/comments?confirm=comments", nil); code != 200 && code != 204 {
			t.Fatalf("hapus comments: %d %v", code, b)
		}
		for _, in := range e.registry().find("posts").Incoming {
			if in.Collection == "comments" {
				t.Errorf("incoming comments masih ada setelah dihapus: %+v", in)
			}
		}
		if got := get("posts", "expand=comments_via_post"); got != 400 {
			t.Errorf("expand ke collection terhapus: %d", got)
		}
		if got := get("comments", ""); got != 404 {
			t.Errorf("list collection terhapus: %d", got)
		}
	})
}

func fieldOf(c *regCollection, name string) *regField {
	if c == nil {
		return nil
	}
	for i := range c.Fields {
		if c.Fields[i].Name == name {
			return &c.Fields[i]
		}
	}
	return nil
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
