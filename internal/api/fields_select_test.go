package api_test

import (
	"net/url"
	"sort"
	"strings"
	"testing"
)

func keys(m map[string]any) string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

func TestFieldsSelection(t *testing.T) {
	e := newEnv(t)
	alice, _ := seedRead(e)
	e.setRule("users", "view", "@public")
	_, all := e.do("GET", listPath("owner = '"+alice+"'")+"&sort=title", nil)
	postID := all["items"].([]any)[0].(map[string]any)["id"].(string)

	first := func(q string) (int, map[string]any) {
		code, b := e.do("GET", "/api/collections/posts/records?sort=title&perPage=1&filter="+url.QueryEscape("owner = '"+alice+"'")+"&"+q, nil)
		if code != 200 {
			return code, b
		}
		return code, b["items"].([]any)[0].(map[string]any)
	}
	cases := map[string]string{
		"fields=title,views":                          "title,views",
		"fields=title&expand=owner":                   "expand,title",
		"fields=" + url.QueryEscape("*"):              "created_at,featured,id,meta,owner,published_at,status,title,updated_at,views",
		"fields=title,expand.owner.name&expand=owner": "expand,title",
	}
	for q, want := range cases {
		code, rec := first(q)
		if code != 200 || keys(rec) != want {
			t.Errorf("%s: %d keys=%s want %s (%v)", q, code, keys(rec), want, rec)
		}
	}
	// expand.owner.name memangkas record relasi; expand utuh bila tidak disebut di fields.
	_, rec := first("fields=title,expand.owner.name&expand=owner")
	if got := keys(rec["expand"].(map[string]any)["owner"].(map[string]any)); got != "name" {
		t.Errorf("expand.owner.name: %s", got)
	}
	_, rec = first("fields=title&expand=owner")
	if got := keys(rec["expand"].(map[string]any)["owner"].(map[string]any)); !strings.Contains(got, "email") {
		t.Errorf("whole expand expected: %s", got)
	}
	// fields=* + expand.owner: semua field + owner utuh.
	_, rec = first("fields=" + url.QueryEscape("*,expand.owner") + "&expand=owner")
	if rec["views"] == nil || rec["expand"] == nil {
		t.Errorf("*,expand.owner: %v", rec)
	}

	// View juga mendukung fields.
	code, one := e.do("GET", "/api/collections/posts/records/"+postID+"?fields=id,title", nil)
	if code != 200 || keys(one) != "id,title" {
		t.Errorf("view fields: %d %v", code, one)
	}
	// Create juga.
	code, created := e.do("POST", "/api/collections/posts/records?fields=id", map[string]any{"title": "baru"})
	if code != 200 || keys(created) != "id" {
		t.Errorf("create fields: %d %v", code, created)
	}

	for _, q := range []string{
		"fields=secret",            // hidden
		"fields=nope",              // tidak ada
		"fields=expand.owner.name", // tanpa expand=owner
		"fields=expand.owner.password_hash&expand=owner", // hidden di relasi
		"fields=expand.owner.nope&expand=owner",
		"fields=expand.owner.a.b&expand=owner",
	} {
		code, body := first(q)
		data, _ := body["data"].(map[string]any)
		if code != 400 || data["fields"] == nil {
			t.Errorf("%s: want 400 data.fields, got %d %v", q, code, body)
		}
	}
	if code, _ := e.do("GET", "/api/collections/posts/records/"+postID+"?fields=secret", nil); code != 400 {
		t.Errorf("view hidden field: %d", code)
	}
}
