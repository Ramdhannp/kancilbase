package api_test

import "testing"

func TestValidateRulesEndpoint(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	code, body := e.do("POST", "/api/admin/collections/posts/rules/validate", map[string]any{"rules": map[string]any{
		"list":   "@public",
		"view":   "owner = @request.auth.id",
		"create": "title = ",
		"update": `@request.body.judul != ""`,
		"delete": nil,
	}})
	if code != 200 {
		t.Fatalf("validate: %d %v", code, body)
	}
	op := func(name string) map[string]any { return body[name].(map[string]any) }
	if op("list")["valid"] != true || op("view")["valid"] != true || op("delete")["valid"] != true {
		t.Errorf("valid ops: %v", body)
	}
	cr := op("create")
	if cr["valid"] != false || cr["error"].(map[string]any)["pos"].(float64) != 8 {
		t.Errorf("create error: %v", cr)
	}
	if w := op("update")["warnings"].([]any); len(w) == 0 || w[0].(map[string]any)["pos"].(float64) != 0 {
		t.Errorf("update warnings: %v", w)
	}
	if code, _ := e.do("POST", "/api/admin/collections/posts/rules/validate", map[string]any{"rules": map[string]any{"read": "x"}}); code != 400 {
		t.Errorf("unknown op: %d", code)
	}
	if code, _ := e.do("POST", "/api/admin/collections/nope/rules/validate", map[string]any{"rules": map[string]any{}}); code != 404 {
		t.Errorf("unknown collection: %d", code)
	}
	if code, _ := e.anon("POST", "/api/admin/collections/posts/rules/validate", map[string]any{"rules": map[string]any{}}); code != 401 {
		t.Errorf("admin guard: %d", code)
	}
}
