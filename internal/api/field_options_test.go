package api_test

import (
	"net/url"
	"strings"
	"testing"
)

func optionValues(body map[string]any) []string {
	var out []string
	items, _ := body["items"].([]any)
	for _, it := range items {
		o := it.(map[string]any)
		out = append(out, o["value"].(string)+"="+o["label"].(string))
	}
	return out
}

func TestFieldOptions(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/api/admin/collections", map[string]any{"name": "teams"})
	e.do("POST", "/api/admin/collections/teams/fields", map[string]any{"name": "name", "type": "text"})
	e.do("POST", "/api/admin/collections", map[string]any{"name": "posts"})
	e.do("POST", "/api/admin/collections/posts/fields", map[string]any{"name": "status", "type": "select", "options": []string{"draft", "published", "archived"}})
	e.do("POST", "/api/admin/collections/posts/fields", map[string]any{"name": "team", "type": "relation", "relationTo": "teams"})
	e.do("POST", "/api/admin/collections/posts/fields", map[string]any{"name": "body", "type": "text"})

	ids := map[string]string{}
	for _, name := range []string{"Kancil", "Kucing 50%", "Badak"} {
		_, rec := e.do("POST", "/api/collections/teams/records", map[string]any{"name": name})
		ids[name] = rec["id"].(string)
	}
	_, noName := e.do("POST", "/api/collections/teams/records", map[string]any{})

	base := "/api/admin/collections/posts/fields/"

	// select: semua pilihan, lalu dicari.
	code, body := e.do("GET", base+"status/options", nil)
	if code != 200 || body["type"] != "select" || strings.Join(optionValues(body), "|") != "draft=draft|published=published|archived=archived" {
		t.Fatalf("select: %d %v", code, body)
	}
	_, body = e.do("GET", base+"status/options?q=PUB", nil)
	if strings.Join(optionValues(body), "|") != "published=published" {
		t.Fatalf("select q: %v", body)
	}

	// relation: label dari field name, urut label, tanpa label → id.
	code, body = e.do("GET", base+"team/options", nil)
	want := "" + ids["Badak"] + "=Badak|" + ids["Kancil"] + "=Kancil|" + ids["Kucing 50%"] + "=Kucing 50%|" + noName["id"].(string) + "=" + noName["id"].(string)
	if code != 200 || body["collection"] != "teams" || body["labelField"] != "name" || strings.Join(optionValues(body), "|") != want {
		t.Fatalf("relation: %d %v", code, body)
	}
	// q mencari label (tanpa beda huruf; % dicari apa adanya) dan limit + hasMore.
	_, body = e.do("GET", base+"team/options?q="+url.QueryEscape("50%"), nil)
	if strings.Join(optionValues(body), "|") != ids["Kucing 50%"]+"=Kucing 50%" {
		t.Fatalf("relation q: %v", body)
	}
	_, body = e.do("GET", base+"team/options?q=k&limit=1", nil)
	if len(optionValues(body)) != 1 || body["hasMore"] != true {
		t.Fatalf("relation limit: %v", body)
	}
	// ids meresolusi nilai terpilih; id tak dikenal / bukan uuid diabaikan.
	_, body = e.do("GET", base+"team/options?ids="+ids["Kancil"]+",bukan-uuid", nil)
	if strings.Join(optionValues(body), "|") != ids["Kancil"]+"=Kancil" {
		t.Fatalf("relation ids: %v", body)
	}

	// Field bukan select/relation, field tak ada, dan akses non-superuser ditolak.
	if code, _ := e.do("GET", base+"body/options", nil); code != 400 {
		t.Errorf("text field: %d", code)
	}
	if code, _ := e.do("GET", base+"nope/options", nil); code != 400 {
		t.Errorf("missing field: %d", code)
	}
	if code, _ := e.anon("GET", base+"status/options", nil); code != 401 {
		t.Errorf("anon: %d", code)
	}
}
