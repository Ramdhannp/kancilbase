package api_test

import (
	"testing"
)

// TestSimulateMatchesReality: hasil uji akses harus sama dengan status request sungguhan.
func TestSimulateMatchesReality(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	mk := func(email string) string {
		_, u := e.do("POST", "/api/collections/users/records", map[string]any{"email": email, "password": "rahasia123"})
		return u["id"].(string)
	}
	owner, other := mk("owner@x.id"), mk("other@x.id")
	const authed, ownerOnly = `@request.auth.id != ""`, `@request.auth.id != "" && owner = @request.auth.id`
	configs := [][5]string{
		{"", "", "", "", ""},
		{"@public", "@public", "@public", "@public", "@public"},
		{authed, authed, authed, authed, authed},
		{ownerOnly, ownerOnly, `@request.auth.id != "" && owner = @request.auth.id`, ownerOnly, ownerOnly},
		{"@public", `status = "published"`, authed, ownerOnly, ownerOnly + ` && status = "draft"`},
	}
	ops := []string{"list", "view", "create", "update", "delete"}
	for ci, cf := range configs {
		for i, op := range ops {
			e.setRule("posts", op, cf[i])
		}
		for _, caller := range []string{"anon", "owner", "other", "superuser"} {
			for _, status := range []string{"draft", "published"} {
				for _, op := range ops {
					_, rec := e.do("POST", "/api/collections/posts/records", map[string]any{"title": "x", "status": status, "owner": owner})
					id := rec["id"].(string)
					body := map[string]any{"title": "baru"}
					simCaller := map[string]any{"kind": caller}
					if caller == "owner" || caller == "other" {
						uid := map[string]string{"owner": owner, "other": other}[caller]
						simCaller = map[string]any{"kind": "user", "id": uid}
						body["owner"] = owner // mencoba membuat atas nama owner
					}
					code, sim := e.do("POST", "/api/admin/collections/posts/rules/simulate", map[string]any{
						"op": op, "caller": simCaller, "recordId": id, "body": body,
					})
					if code != 200 {
						t.Fatalf("simulate: %d %v", code, sim)
					}
					// Request sungguhan.
					var real int
					path := "/api/collections/posts/records"
					method := map[string]string{"list": "GET", "view": "GET", "create": "POST", "update": "PATCH", "delete": "DELETE"}[op]
					if op != "list" && op != "create" {
						path += "/" + id
					}
					var reqBody any
					if op == "create" || op == "update" {
						reqBody = body
					}
					switch caller {
					case "anon":
						real, _ = e.anon(method, path, reqBody)
					case "superuser":
						real, _ = e.do(method, path, reqBody)
					default:
						real, _ = e.as(map[string]string{"owner": owner, "other": other}[caller], method, path, reqBody)
					}
					if int(sim["status"].(float64)) != real {
						t.Errorf("config %d %s %s(%s): simulate %v, real %d — %v", ci, caller, op, status, sim["status"], real, sim["steps"])
					}
				}
			}
		}
	}

	// Simulasi create tidak menyimpan apa pun; rule draf bisa diuji sebelum disimpan.
	_, before := e.do("GET", "/api/collections/posts/records?perPage=1", nil)
	code, sim := e.do("POST", "/api/admin/collections/posts/rules/simulate", map[string]any{
		"op": "create", "caller": map[string]any{"kind": "anon"}, "body": map[string]any{"title": "draf"},
		"rules": map[string]any{"create": "@public"},
	})
	if code != 200 || sim["status"].(float64) != 200 || sim["record"] == nil {
		t.Fatalf("draft create sim: %d %v", code, sim)
	}
	_, after := e.do("GET", "/api/collections/posts/records?perPage=1", nil)
	if before["totalItems"] != after["totalItems"] {
		t.Fatal("simulated create persisted")
	}
	// List melaporkan jumlah terlihat.
	_, sim = e.do("POST", "/api/admin/collections/posts/rules/simulate", map[string]any{
		"op": "list", "caller": map[string]any{"kind": "anon"}, "rules": map[string]any{"list": `status = "draft"`},
	})
	if sim["visible"] == nil || sim["total"] == nil || sim["visible"].(float64) >= sim["total"].(float64) {
		t.Errorf("list counts: %v", sim)
	}
	// Rule draf tidak valid → 400 di hasil simulasi.
	_, sim = e.do("POST", "/api/admin/collections/posts/rules/simulate", map[string]any{
		"op": "list", "caller": map[string]any{"kind": "anon"}, "rules": map[string]any{"list": `nope = 1`},
	})
	if sim["status"].(float64) != 400 {
		t.Errorf("invalid draft: %v", sim)
	}
	for _, bad := range []map[string]any{
		{"op": "read"},
		{"op": "list", "caller": map[string]any{"kind": "robot"}},
		{"op": "list", "caller": map[string]any{"kind": "user", "id": "00000000-0000-0000-0000-000000000000"}},
	} {
		if code, _ := e.do("POST", "/api/admin/collections/posts/rules/simulate", bad); code != 400 {
			t.Errorf("%v: %d", bad, code)
		}
	}
}
