package api_test

import (
	"net/url"
	"sort"
	"strings"
	"testing"
)

// seedRead membuat dua pengguna dan beberapa post milik mereka.
func seedRead(e *testEnv) (alice, bob string) {
	e.t.Helper()
	setupPosts(e)
	mk := func(email, name string) string {
		code, u := e.do("POST", "/api/collections/users/records", map[string]any{
			"email": email, "password": "rahasia123", "passwordConfirm": "rahasia123", "name": name,
		})
		if code != 200 {
			e.t.Fatalf("user: %d %v", code, u)
		}
		return u["id"].(string)
	}
	alice, bob = mk("alice@contoh.id", "Alice"), mk("bob@contoh.id", "Bob")
	for _, p := range []map[string]any{
		{"title": "Halo Go", "status": "published", "views": 50, "owner": alice, "secret": "s1"},
		{"title": "Draft Alice", "status": "draft", "views": 3, "owner": alice},
		{"title": "Bob 100%", "status": "published", "views": 7, "owner": bob},
	} {
		if code, b := e.do("POST", "/api/collections/posts/records", p); code != 200 {
			e.t.Fatalf("post: %d %v", code, b)
		}
	}
	return alice, bob
}

func titles(body map[string]any) []string {
	out := []string{}
	items, _ := body["items"].([]any)
	for _, it := range items {
		out = append(out, it.(map[string]any)["title"].(string))
	}
	sort.Strings(out)
	return out
}

func listPath(filter string) string {
	return "/api/collections/posts/records?perPage=50&filter=" + url.QueryEscape(filter)
}

func TestListFilter(t *testing.T) {
	e := newEnv(t)
	seedRead(e)
	cases := map[string]string{
		"status = 'published'":                    "Bob 100%|Halo Go",
		"views >= 7 && status = 'published'":      "Bob 100%|Halo Go",
		"title ~ '100%'":                          "Bob 100%",
		"owner.name = 'Alice'":                    "Draft Alice|Halo Go",
		"(views < 5 || owner.email ~ 'bob')":      "Bob 100%|Draft Alice",
		"published_at = null && featured = false": "Bob 100%|Draft Alice|Halo Go",
	}
	for f, want := range cases {
		code, body := e.do("GET", listPath(f), nil)
		if code != 200 {
			t.Errorf("%q: %d %v", f, code, body)
			continue
		}
		if got := strings.Join(titles(body), "|"); got != want {
			t.Errorf("%q: got %s want %s", f, got, want)
		}
		if f == "owner.name = 'Alice'" && body["totalItems"].(float64) != 2 {
			t.Errorf("totalItems should follow filter: %v", body["totalItems"])
		}
	}
	// Filter salah → 400 dengan data.filter.
	for _, f := range []string{"views >", "nope = 1", "secret = 's1'", "views = 'abc'"} {
		code, body := e.do("GET", listPath(f), nil)
		data, _ := body["data"].(map[string]any)
		if code != 400 || data["filter"] == nil {
			t.Errorf("%q: want 400 with data.filter, got %d %v", f, code, body)
		}
	}
}

func TestListViewRules(t *testing.T) {
	e := newEnv(t)
	alice, bob := seedRead(e)
	e.setRule("posts", "list", `status = "published" || owner = @request.auth.id`)
	e.setRule("posts", "view", `owner = @request.auth.id`)

	// Anonim: hanya published; 200, bukan error.
	code, body := e.anon("GET", listPath(""), nil)
	if code != 200 || strings.Join(titles(body), "|") != "Bob 100%|Halo Go" {
		t.Fatalf("anon list: %d %v", code, titles(body))
	}
	// Alice melihat draft miliknya juga; filter client digabung AND dengan rule.
	code, body = e.as(alice, "GET", listPath(""), nil)
	if code != 200 || strings.Join(titles(body), "|") != "Bob 100%|Draft Alice|Halo Go" {
		t.Fatalf("alice list: %d %v", code, titles(body))
	}
	code, body = e.as(bob, "GET", listPath("status = 'draft'"), nil)
	if code != 200 || len(titles(body)) != 0 || body["totalItems"].(float64) != 0 {
		t.Fatalf("bob draft filter must be empty: %d %v", code, body)
	}
	// Filter client tidak bisa memakai field hidden walau rule boleh.
	if code, _ := e.as(alice, "GET", listPath("secret != ''"), nil); code != 400 {
		t.Fatalf("hidden in filter: %d", code)
	}

	// View: milik sendiri 200, milik orang lain 404, anonim 401 (rule bergantung login).
	_, all := e.do("GET", listPath("owner = '"+bob+"'"), nil)
	bobPost := all["items"].([]any)[0].(map[string]any)["id"].(string)
	if code, _ := e.as(bob, "GET", "/api/collections/posts/records/"+bobPost, nil); code != 200 {
		t.Fatalf("bob view own: %d", code)
	}
	if code, _ := e.as(alice, "GET", "/api/collections/posts/records/"+bobPost, nil); code != 404 {
		t.Fatalf("alice view bob's: %d", code)
	}
	if code, _ := e.anon("GET", "/api/collections/posts/records/"+bobPost, nil); code != 401 {
		t.Fatalf("anon view: %d", code)
	}

	// Expand ikut rule view collection target.
	e.setRule("users", "view", `id = @request.auth.id`)
	_, body = e.as(alice, "GET", listPath("")+"&expand=owner", nil)
	for _, it := range body["items"].([]any) {
		rec := it.(map[string]any)
		exp, _ := rec["expand"].(map[string]any)
		if rec["owner"] == alice && exp == nil {
			t.Errorf("alice's own user should expand: %v", rec)
		}
		if rec["owner"] == bob && exp != nil {
			t.Errorf("bob's user must not expand for alice: %v", rec)
		}
	}

	// Rule yang merujuk field tidak ada → tolak (bukan buka).
	e.setRule("posts", "list", `missing = 1`)
	if code, body := e.anon("GET", listPath(""), nil); code != 200 || len(titles(body)) != 0 {
		t.Fatalf("invalid rule must deny: %d %v", code, body)
	}
}

func TestCreateRule(t *testing.T) {
	e := newEnv(t)
	alice, bob := seedRead(e)
	count := func() int {
		_, b := e.do("GET", listPath(""), nil)
		return int(b["totalItems"].(float64))
	}
	before := count()

	// Rule kosong: hanya superuser.
	if code, _ := e.as(alice, "POST", "/api/collections/posts/records", map[string]any{"title": "x"}); code != 403 {
		t.Fatalf("empty rule: %d", code)
	}
	// Pemilik harus diri sendiri dan judul tidak boleh kosong (@request.body.*).
	e.setRule("users", "view", `id = @request.auth.id`)
	e.setRule("posts", "create", `@request.auth.id != "" && owner = @request.auth.id && @request.body.title ~ "go"`)
	code, rec := e.as(alice, "POST", "/api/collections/posts/records?expand=owner&fields=id,title,owner",
		map[string]any{"title": "Belajar Go", "owner": alice})
	if code != 200 || rec["title"] != "Belajar Go" || rec["id"] == nil {
		t.Fatalf("allowed create: %d %v", code, rec)
	}
	if _, ok := rec["views"]; ok {
		t.Errorf("fields= not applied: %v", rec)
	}
	if exp, _ := rec["expand"].(map[string]any); exp == nil || exp["owner"] == nil {
		t.Errorf("expand= not applied: %v", rec)
	}
	// Baris baru melanggar rule → 403 dan tidak ada yang tersimpan (rollback). bob harus terlihat
	// dulu: relasi ke user yang tidak boleh dilihat sudah ditolak 400 sebelum rule create.
	e.setRule("users", "view", `@request.auth.id != ""`)
	if code, body := e.as(alice, "POST", "/api/collections/posts/records", map[string]any{"title": "Go Bob", "owner": bob}); code != 403 {
		t.Fatalf("owner mismatch: %d %v", code, body)
	}
	if code, _ := e.as(alice, "POST", "/api/collections/posts/records", map[string]any{"title": "Rust", "owner": alice}); code != 403 {
		t.Fatalf("body rule: %d", code)
	}
	if code, _ := e.anon("POST", "/api/collections/posts/records", map[string]any{"title": "go anon"}); code != 401 {
		t.Fatalf("anon: %d", code)
	}
	if got := count(); got != before+1 {
		t.Fatalf("rows after denied creates: %d, want %d", got, before+1)
	}
	// Validasi tetap 400 dan expand salah ditolak sebelum menyimpan.
	// Pre-check rule (@request.body.title kosong) menolak sebelum validasi data.
	if code, _ := e.as(alice, "POST", "/api/collections/posts/records", map[string]any{"owner": alice}); code != 403 {
		t.Fatalf("pre-check before validation: %d", code)
	}
	if code, _ := e.do("POST", "/api/collections/posts/records", map[string]any{"owner": alice}); code != 400 {
		t.Fatalf("missing title: %d", code)
	}
	if code, _ := e.as(alice, "POST", "/api/collections/posts/records?expand=title", map[string]any{"title": "go", "owner": alice}); code != 400 {
		t.Fatalf("bad expand: %d", code)
	}
	if got := count(); got != before+1 {
		t.Fatalf("bad expand must not save: %d", got)
	}
}

// TestFilterTraversalRespectsTargetView: filter client tidak bisa menebak isi collection
// relasi yang tidak boleh dilihat; record yang tidak lolos tetap tersaring diam-diam.
func TestFilterTraversalRespectsTargetView(t *testing.T) {
	e := newEnv(t)
	alice, _ := seedRead(e)
	e.setRule("posts", "list", "@public")
	// users tertutup: filter lewat owner.email tidak boleh cocok apa pun.
	probe := listPath("owner.email ~ 'alice'")
	if code, b := e.anon("GET", probe, nil); code != 200 || len(titles(b)) != 0 {
		t.Fatalf("locked users probe: %d %v", code, titles(b))
	}
	// Negasi juga tidak membocorkan: relasi dianggap kosong untuk semua baris.
	if _, b := e.anon("GET", listPath("owner.email !~ 'alice'"), nil); len(titles(b)) != 3 {
		t.Fatalf("negated probe should treat relation as empty: %v", titles(b))
	}
	// Superuser tidak dibatasi.
	if _, b := e.do("GET", probe, nil); strings.Join(titles(b), "|") != "Draft Alice|Halo Go" {
		t.Fatalf("superuser: %v", titles(b))
	}
	// users hanya bisa melihat dirinya sendiri: alice bisa memfilter lewat datanya sendiri saja.
	e.setRule("users", "view", `id = @request.auth.id`)
	if _, b := e.as(alice, "GET", probe, nil); strings.Join(titles(b), "|") != "Draft Alice|Halo Go" {
		t.Fatalf("alice own relation: %v", titles(b))
	}
	if _, b := e.as(alice, "GET", listPath("owner.email ~ 'bob'"), nil); len(titles(b)) != 0 {
		t.Fatalf("alice probing bob: %v", titles(b))
	}
	// Rule akses (ditulis superuser) tetap boleh menelusuri relasi tanpa batasan ini.
	e.setRule("users", "view", "")
	e.setRule("posts", "list", `owner.email ~ "alice"`)
	if _, b := e.anon("GET", listPath(""), nil); strings.Join(titles(b), "|") != "Draft Alice|Halo Go" {
		t.Fatalf("rule traversal: %v", titles(b))
	}
}
