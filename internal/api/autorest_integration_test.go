package api_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// TestAutoRESTIntegration menjalankan skenario ujung-ke-ujung auto REST API lewat HTTP:
// collection dibuat superuser lalu langsung bisa dipakai, rule per operasi, filter, sort,
// pagination, fields, expand bertingkat, ubah parsial, hapus, dan format error baku.
func TestAutoRESTIntegration(t *testing.T) {
	e := newEnv(t)

	// 1. Skema: categories ← articles.category, articles.author → users.
	mustCreated := func(code int, body map[string]any, what string) {
		t.Helper()
		if code != 200 && code != 201 {
			t.Fatalf("%s: %d %v", what, code, body)
		}
	}
	code, b := e.do("POST", "/api/admin/collections", map[string]any{"name": "categories"})
	mustCreated(code, b, "categories")
	code, b = e.do("POST", "/api/admin/collections/categories/fields", map[string]any{"name": "name", "type": "text", "required": true})
	mustCreated(code, b, "categories.name")
	code, b = e.do("POST", "/api/admin/collections", map[string]any{"name": "articles"})
	mustCreated(code, b, "articles")
	for _, f := range []map[string]any{
		{"name": "title", "type": "text", "required": true},
		{"name": "body", "type": "text"},
		{"name": "published", "type": "bool"},
		{"name": "score", "type": "number"},
		{"name": "tags", "type": "json"},
		{"name": "author", "type": "relation", "relationTo": "users"},
		{"name": "category", "type": "relation", "relationTo": "categories"},
		{"name": "internal_note", "type": "text", "hidden": true},
	} {
		code, b := e.do("POST", "/api/admin/collections/articles/fields", f)
		mustCreated(code, b, "articles."+f["name"].(string))
	}

	// Collection baru langsung punya endpoint; rule kosong = hanya superuser.
	if code, b := e.anon("GET", "/api/collections/articles/records", nil); code != 200 || b["totalItems"].(float64) != 0 {
		t.Fatalf("new collection routable & locked: %d %v", code, b)
	}

	// 2. Data awal.
	user := func(email string) string {
		code, u := e.do("POST", "/api/collections/users/records", map[string]any{"email": email, "password": "rahasia123", "name": strings.Split(email, "@")[0]})
		mustCreated(code, u, email)
		return u["id"].(string)
	}
	rani, marco := user("rani@contoh.id"), user("marco@contoh.id")
	_, tech := e.do("POST", "/api/collections/categories/records", map[string]any{"name": "Teknologi"})

	// 3. Rule.
	e.setRule("categories", "list", "@public")
	e.setRule("categories", "view", "@public")
	e.setRule("users", "view", `@request.auth.id != ""`)
	e.setRule("articles", "list", `published = true || author = @request.auth.id`)
	e.setRule("articles", "view", `published = true || author = @request.auth.id`)
	e.setRule("articles", "create", `@request.auth.id != "" && author = @request.auth.id && @request.body.title != ""`)
	e.setRule("articles", "update", `@request.auth.id != "" && author = @request.auth.id`)
	e.setRule("articles", "delete", `@request.auth.id != "" && author = @request.auth.id && published = false`)

	// 4. Create sebagai pengguna.
	newArticle := func(as string, body map[string]any) (int, map[string]any) {
		return e.as(as, "POST", "/api/collections/articles/records", body)
	}
	var raniIDs []string
	for i := 1; i <= 12; i++ {
		code, a := newArticle(rani, map[string]any{
			"title": fmt.Sprintf("Rani %02d", i), "published": i%3 != 0, "score": i,
			"tags": []string{"go", fmt.Sprintf("t%d", i%2)}, "author": rani, "category": tech["id"],
		})
		if code != 200 {
			t.Fatalf("rani create %d: %d %v", i, code, a)
		}
		if _, leaked := a["internal_note"]; leaked {
			t.Fatal("hidden field returned on create")
		}
		raniIDs = append(raniIDs, a["id"].(string))
	}
	// Field hidden hanya bisa diisi superuser; bagi pengguna biasa sama dengan field tak dikenal.
	if code, a := newArticle(rani, map[string]any{"title": "Palsu", "author": rani, "internal_note": "x"}); code != 400 {
		t.Fatalf("pengguna mengisi field hidden: %d %v", code, a)
	}
	if code, a := e.do("PATCH", "/api/collections/articles/records/"+raniIDs[0], map[string]any{"internal_note": "rahasia"}); code != 200 {
		t.Fatalf("superuser mengisi field hidden: %d %v", code, a)
	} else if _, leaked := a["internal_note"]; leaked {
		t.Fatal("hidden field returned on update")
	}
	if code, _ := newArticle(marco, map[string]any{"title": "Draft Marco", "author": marco}); code != 200 {
		t.Fatalf("marco create: %d", code)
	}
	if code, _ := newArticle(marco, map[string]any{"title": "Palsu", "author": rani}); code != 403 {
		t.Fatalf("create for someone else: %d", code)
	}
	if code, _ := e.anon("POST", "/api/collections/articles/records", map[string]any{"title": "x"}); code != 401 {
		t.Fatalf("anon create: %d", code)
	}

	// 5. List: anonim hanya published (8 dari 12 milik rani); rani melihat semua miliknya.
	list := func(as, q string) map[string]any {
		t.Helper()
		var code int
		var b map[string]any
		if as == "" {
			code, b = e.anon("GET", "/api/collections/articles/records?"+q, nil)
		} else {
			code, b = e.as(as, "GET", "/api/collections/articles/records?"+q, nil)
		}
		if code != 200 {
			t.Fatalf("list %q: %d %v", q, code, b)
		}
		return b
	}
	if n := list("", "")["totalItems"].(float64); n != 8 {
		t.Errorf("anon sees %v, want 8", n)
	}
	if n := list(rani, "")["totalItems"].(float64); n != 12 {
		t.Errorf("rani sees %v, want 12", n)
	}
	if n := list(marco, "")["totalItems"].(float64); n != 9 {
		t.Errorf("marco sees %v, want 9 (8 published + own draft)", n)
	}

	// Filter + sort + pagination + fields + expand bertingkat sekaligus.
	q := url.Values{}
	q.Set("filter", `score >= 4 && tags ?= "t0" && category.name = "Teknologi"`)
	q.Set("sort", "-score")
	q.Set("perPage", "2")
	q.Set("page", "2")
	q.Set("fields", "title,score,expand.category.name")
	q.Set("expand", "category")
	page := list("", q.Encode())
	// published & score>=4 & genap: 4,8,10 (6 dan 12 tidak published) → -score: 10,8,4 → halaman 2 = [4]
	if page["totalItems"].(float64) != 3 || page["totalPages"].(float64) != 2 {
		t.Errorf("paging meta: %v", page)
	}
	items := page["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("page 2 items: %v", items)
	}
	it := items[0].(map[string]any)
	if it["title"] != "Rani 04" || len(it) != 3 {
		t.Errorf("item shape: %v", it)
	}
	if cat := it["expand"].(map[string]any)["category"].(map[string]any); cat["name"] != "Teknologi" || len(cat) != 1 {
		t.Errorf("expand.category.name: %v", cat)
	}
	// Expand ke users butuh login (rule view users): anonim tidak dapat, rani dapat.
	if got := list("", "perPage=1&expand=author")["items"].([]any)[0].(map[string]any); got["expand"] != nil {
		t.Errorf("anon must not expand users: %v", got)
	}
	if got := list(rani, "perPage=1&expand=author")["items"].([]any)[0].(map[string]any); got["expand"] == nil {
		t.Errorf("rani should expand author")
	}

	// 6. View.
	draft := "/api/collections/articles/records/" + raniIDs[2] // Rani 03: tidak published
	if code, _ := e.anon("GET", draft, nil); code != 404 {
		t.Errorf("anon view draft: %d", code)
	}
	if code, _ := e.as(rani, "GET", draft+"?fields=id,title", nil); code != 200 {
		t.Errorf("owner view draft: %d", code)
	}

	// 7. Update parsial.
	pub := "/api/collections/articles/records/" + raniIDs[0]
	if code, a := e.as(rani, "PATCH", pub, map[string]any{"score": 100}); code != 200 || a["score"].(float64) != 100 || a["title"] != "Rani 01" {
		t.Errorf("owner patch: %d %v", code, a)
	}
	if code, _ := e.as(marco, "PATCH", pub, map[string]any{"score": 0}); code != 403 {
		t.Errorf("non-owner patch visible: %d", code)
	}
	if code, _ := e.as(marco, "PATCH", draft, map[string]any{"score": 0}); code != 404 {
		t.Errorf("non-owner patch invisible: %d", code)
	}
	if code, _ := e.as(rani, "PATCH", pub, map[string]any{"score": "seratus"}); code != 400 {
		t.Errorf("invalid patch: %d", code)
	}

	// 8. Delete: hanya draft milik sendiri.
	if code, _ := e.as(rani, "DELETE", pub, nil); code != 403 {
		t.Errorf("delete published: %d", code)
	}
	if code, _ := e.as(marco, "DELETE", draft, nil); code != 404 {
		t.Errorf("delete invisible: %d", code)
	}
	if code, _ := e.as(rani, "DELETE", draft, nil); code != 204 {
		t.Errorf("delete own draft: %d", code)
	}
	if n := list(rani, "")["totalItems"].(float64); n != 11 {
		t.Errorf("after delete rani sees %v", n)
	}
	// Kategori masih dirujuk → 409.
	if code, _ := e.do("DELETE", "/api/collections/categories/records/"+tech["id"].(string), nil); code != 409 {
		t.Errorf("delete referenced category: %d", code)
	}

	// 9. Endpoint & error baku.
	for _, c := range []struct {
		method, path string
		want         int
	}{
		{"PUT", "/api/collections/articles/records", 405},
		{"GET", "/api/collections/tidak_ada/records", 404},
		{"GET", "/api/collections/_collections/records", 404},
		{"GET", "/api/collections/articles/records?filter=" + url.QueryEscape("internal_note = 'rahasia'"), 400},
		{"GET", "/api/collections/articles/records?sort=internal_note", 400},
	} {
		req, _ := http.NewRequest(c.method, e.srv.URL+c.path, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != c.want || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
			t.Errorf("%s %s: %d %s, want %d JSON", c.method, c.path, resp.StatusCode, resp.Header.Get("Content-Type"), c.want)
		}
	}
	if code, _ := e.as("expired", "GET", "/api/collections/categories/records", nil); code != 401 {
		t.Errorf("expired token on public endpoint: %d", code)
	}
}
