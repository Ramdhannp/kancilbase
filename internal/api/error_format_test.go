package api_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestErrorFormat memastikan semua jalur error API membalas JSON baku { code, message, data }
// dengan code = status HTTP, data selalu objek, dan X-Request-Id selalu ada (PRD 2.3).
func TestErrorFormat(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	big := `{"title":"` + strings.Repeat("a", 2<<20) + `"}`
	cases := []struct {
		name, method, path, body, ct string
		superuser                    bool
		status                       int
		allow                        string
	}{
		{"method salah di records", "PUT", "/api/collections/posts/records", "{}", "application/json", false, 405, "GET, POST"},
		{"method salah di record", "POST", "/api/collections/posts/records/abc", "{}", "application/json", false, 405, "GET, PATCH, DELETE"},
		{"method salah di health", "DELETE", "/api/health", "", "", false, 405, "GET"},
		{"endpoint tidak ada", "GET", "/api/tidak-ada", "", "", false, 404, ""},
		{"endpoint admin tidak ada", "GET", "/api/admin/tidak-ada", "", "", true, 404, ""},
		{"method salah di admin", "PUT", "/api/admin/collections", "{}", "application/json", true, 405, "GET, POST"},
		{"admin tanpa sesi", "GET", "/api/admin/tidak-ada", "", "", false, 401, ""},
		{"collection tidak ada", "GET", "/api/collections/nope/records", "", "", false, 404, ""},
		{"id bukan uuid", "GET", "/api/collections/posts/records/bukan-uuid", "", "", false, 404, ""},
		{"json rusak", "POST", "/api/collections/posts/records", "{rusak", "application/json", false, 400, ""},
		{"body kosong", "POST", "/api/collections/posts/records", "", "application/json", false, 400, ""},
		{"body array", "POST", "/api/collections/posts/records", "[1,2]", "application/json", false, 400, ""},
		{"dua objek json", "POST", "/api/collections/posts/records", `{"title":"a"}{"title":"b"}`, "application/json", false, 400, ""},
		{"body terlalu besar", "POST", "/api/collections/posts/records", big, "application/json", false, 413, ""},
		{"page bukan angka", "GET", "/api/collections/posts/records?page=abc", "", "", false, 400, ""},
		{"perPage negatif", "GET", "/api/collections/posts/records?perPage=-1", "", "", false, 400, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req, _ := http.NewRequest(c.method, e.srv.URL+c.path, strings.NewReader(c.body))
			if c.ct != "" {
				req.Header.Set("Content-Type", c.ct)
			}
			if c.superuser {
				req.Header.Set(superuserHeader, "1")
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != c.status {
				t.Fatalf("status %d, want %d: %s", resp.StatusCode, c.status, raw)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Fatalf("content-type %q, want JSON: %s", ct, raw)
			}
			if resp.Header.Get("X-Request-Id") == "" {
				t.Error("X-Request-Id kosong")
			}
			if c.allow != "" && resp.Header.Get("Allow") != c.allow {
				t.Errorf("Allow %q, want %q", resp.Header.Get("Allow"), c.allow)
			}
			var body map[string]json.RawMessage
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatalf("bukan objek JSON: %s", raw)
			}
			if len(body) != 3 {
				t.Errorf("kunci %v, want hanya code/message/data", rawKeys(body))
			}
			var code int
			if err := json.Unmarshal(body["code"], &code); err != nil || code != c.status {
				t.Errorf("code %s, want %d", body["code"], c.status)
			}
			var msg string
			if err := json.Unmarshal(body["message"], &msg); err != nil || msg == "" {
				t.Errorf("message kosong: %s", raw)
			}
			var data map[string]any
			if err := json.Unmarshal(body["data"], &data); err != nil || data == nil {
				t.Errorf("data harus objek: %s", raw)
			}
		})
	}
}

// TestListFormat: respons list selalu { page, perPage, totalItems, totalPages, items }.
func TestListFormat(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	status, out := e.anon("GET", "/api/collections/posts/records", nil)
	if status != 200 {
		t.Fatalf("status %d: %v", status, out)
	}
	for _, k := range []string{"page", "perPage", "totalItems", "totalPages", "items"} {
		if _, ok := out[k]; !ok {
			t.Errorf("kunci %q tidak ada: %v", k, out)
		}
	}
	if len(out) != 5 {
		t.Errorf("kunci tambahan: %v", out)
	}
	if items, ok := out["items"].([]any); !ok || items == nil {
		t.Errorf("items harus array (bukan null): %v", out["items"])
	}
}

func rawKeys(m map[string]json.RawMessage) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
