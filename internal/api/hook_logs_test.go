package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestHookExecutionLogs(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	e.setRule("posts", "create", `@request.auth.id != ""`)
	withHooks(e, map[string]string{"posts.js": `
onRecordBeforeCreate("posts", (e) => {
  console.log("cek", e.record.get("title"));
  if (e.record.get("title") === "x") throw new Error("judul jelek");
  e.next();
});
routerAdd("GET", "/api/lambat", (e) => { for (;;) {} });
`})

	// Request dengan X-Request-Id dari klien: id yang sama muncul di log eksekusi.
	b, _ := json.Marshal(map[string]any{"title": "x"})
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/collections/posts/records", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(userHeader, "u1")
	req.Header.Set("X-Request-Id", "klien-123")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 500 || resp.Header.Get("X-Request-Id") != "klien-123" {
		t.Fatalf("create: %d %q", resp.StatusCode, resp.Header.Get("X-Request-Id"))
	}
	// Route yang berputar terus dihentikan oleh timeout (1 detik di test) → 500.
	if code, _ := e.anon("GET", "/api/lambat", nil); code != 500 {
		t.Fatalf("lambat: %d", code)
	}

	// Endpoint log hanya untuk superuser.
	if code, _ := e.anon("GET", "/api/admin/hooks/logs", nil); code != 401 {
		t.Fatalf("logs anon: %d", code)
	}
	_, body := e.do("GET", "/api/admin/hooks/logs?status=error", nil)
	items := body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("error items: %v", items)
	}
	ex := items[0].(map[string]any)
	if ex["requestId"] != "klien-123" || ex["actor"] != "users:u1" || ex["target"] != "onRecordBeforeCreate posts" ||
		ex["rolledBack"] != true || ex["message"] != "Error: judul jelek" || ex["output"].([]any)[0] != "cek x" {
		t.Fatalf("execution: %v", ex)
	}
	_, body = e.do("GET", "/api/admin/hooks/logs?status=timeout", nil)
	if items := body["items"].([]any); len(items) != 1 || items[0].(map[string]any)["target"] != "GET /api/lambat" || items[0].(map[string]any)["actor"] != "anon" {
		t.Fatalf("timeout items: %v", items)
	}

	// Error & timeout tetap tercatat di _logs walau operasinya di-ROLLBACK.
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _logs WHERE data->>'kind' = 'hook_exec' AND level = 'error'`).Scan(&n)
	if n != 2 {
		t.Fatalf("_logs: %d", n)
	}
}
