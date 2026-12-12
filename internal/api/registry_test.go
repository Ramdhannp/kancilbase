package api_test

import "testing"

func TestRegistryEndpoint(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	code, body := e.do("GET", "/api/admin/registry", nil)
	if code != 200 {
		t.Fatalf("registry: %d %v", code, body)
	}
	gen := body["generation"].(float64)
	var posts, users map[string]any
	for _, c := range body["collections"].([]any) {
		m := c.(map[string]any)
		switch m["name"] {
		case "posts":
			posts = m
		case "users":
			users = m
		}
	}
	if posts == nil || users == nil {
		t.Fatalf("collections: %v", body["collections"])
	}
	if posts["labelField"] != "title" || posts["routable"] != true {
		t.Fatalf("posts: %v", posts)
	}
	fields := map[string]map[string]any{}
	for _, f := range posts["fields"].([]any) {
		m := f.(map[string]any)
		fields[m["name"].(string)] = m
	}
	if fields["owner"]["expandable"] != true || fields["secret"]["filterable"] != false || fields["meta"]["sortable"] != true {
		t.Fatalf("fields: %v", fields)
	}
	inc := users["incoming"].([]any)
	if len(inc) != 1 || inc[0].(map[string]any)["collection"] != "posts" {
		t.Fatalf("incoming: %v", inc)
	}
	// refresh=1 membangun ulang registri.
	_, body2 := e.do("GET", "/api/admin/registry?refresh=1", nil)
	if body2["generation"].(float64) <= gen {
		t.Fatalf("refresh tidak menaikkan generasi: %v → %v", gen, body2["generation"])
	}
	// Tanpa sesi admin ditolak.
	if code, _ := e.anon("GET", "/api/admin/registry", nil); code != 401 {
		t.Fatalf("tanpa sesi: %d", code)
	}
}
