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

func TestUpdateRulesEndpointAndAudit(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "Halo", "status": "published"})
	const path = "/api/admin/collections/posts/rules"

	// Validasi: 400 dengan posisi; tidak ada yang tersimpan.
	code, body := e.do("PATCH", path, map[string]any{"rules": map[string]any{"list": "@public", "view": "status = "}})
	if code != 400 {
		t.Fatalf("invalid: %d %v", code, body)
	}
	if issue := body["data"].(map[string]any)["rules.view"].(map[string]any); issue["pos"].(float64) != 9 {
		t.Errorf("issue pos: %v", issue)
	}
	if _, b := e.anon("GET", "/api/collections/posts/records", nil); b["totalItems"].(float64) != 0 {
		t.Fatal("invalid save must not open list")
	}
	for _, bad := range []map[string]any{{}, {"rules": map[string]any{}}, {"rules": map[string]any{"read": "@public"}}} {
		if code, _ := e.do("PATCH", path, bad); code != 400 {
			t.Errorf("%v: %d", bad, code)
		}
	}

	// Dry run: perubahan dihitung tapi tidak disimpan.
	code, body = e.do("PATCH", path+"?dryRun=true", map[string]any{"rules": map[string]any{"list": "@public"}})
	if code != 200 || body["dryRun"] != true || len(body["changes"].([]any)) != 1 {
		t.Fatalf("dry run: %d %v", code, body)
	}
	if _, b := e.anon("GET", "/api/collections/posts/records", nil); b["totalItems"].(float64) != 0 {
		t.Fatal("dry run saved")
	}

	// Simpan sebagian (list + view); operasi lain tidak berubah. Langsung berlaku tanpa restart.
	e.svc.AllowSchemaChanges = false // rule tetap boleh diubah di production
	code, body = e.do("PATCH", path, map[string]any{"rules": map[string]any{
		"list": "@public", "view": `status = "published"`, "update": `@request.body.nope != ""`,
	}})
	if code != 200 {
		t.Fatalf("save: %d %v", code, body)
	}
	if n := len(body["changes"].([]any)); n != 3 {
		t.Errorf("changes: %d", n)
	}
	if w := body["warnings"].(map[string]any)["update"]; w == nil {
		t.Errorf("warnings should be returned for update rule: %v", body["warnings"])
	}
	coll := body["collection"].(map[string]any)
	if coll["lock"].(map[string]any)["level"] != "partial" || coll["rules"].(map[string]any)["create"] != nil {
		t.Errorf("collection after save: %v", coll)
	}
	if _, b := e.anon("GET", "/api/collections/posts/records", nil); b["totalItems"].(float64) != 1 {
		t.Fatal("saved rule not applied immediately")
	}
	// Kosongkan update lagi (null) → tercatat.
	e.do("PATCH", path, map[string]any{"rules": map[string]any{"update": nil}})

	// Riwayat (terbaru dulu), mengikuti id walau collection di-rename.
	e.svc.AllowSchemaChanges = true
	e.do("PATCH", "/api/admin/collections/posts", map[string]any{"name": "articles"})
	code, body = e.do("GET", "/api/admin/collections/articles/rules/history", nil)
	if code != 200 {
		t.Fatalf("history: %d %v", code, body)
	}
	items := body["items"].([]any)
	if len(items) != 4 {
		t.Fatalf("history entries: %d %v", len(items), items)
	}
	latest := items[0].(map[string]any)
	if latest["op"] != "update" || latest["after"] != nil || latest["before"] != `@request.body.nope != ""` || latest["actor"] != "superuser" {
		t.Errorf("latest: %v", latest)
	}
	if code, _ := e.do("GET", "/api/admin/collections/articles/rules/history?limit=abc", nil); code != 400 {
		t.Errorf("bad limit: %d", code)
	}
	if code, b := e.do("GET", "/api/admin/collections/articles/rules/history?limit=1", nil); code != 200 || len(b["items"].([]any)) != 1 {
		t.Errorf("limit: %d %v", code, b)
	}
	if code, _ := e.anon("PATCH", "/api/admin/collections/articles/rules", map[string]any{"rules": map[string]any{"list": nil}}); code != 401 {
		t.Errorf("guard: %d", code)
	}
}

func TestMigrationPreviewEndpoint(t *testing.T) {
	e := newEnv(t)
	// Folder belum ada → tidak ada file tertunda.
	code, body := e.do("GET", "/api/admin/migrations/preview", nil)
	if code != 200 || len(body["files"].([]any)) != 0 || body["blocked"] != false {
		t.Fatalf("empty preview: %d %v", code, body)
	}
	if code, _ := e.anon("GET", "/api/admin/migrations/preview", nil); code != 401 {
		t.Errorf("guard: %d", code)
	}
}
