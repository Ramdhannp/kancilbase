package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/hooks"
)

func TestAdminHooksEndpoints(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("posts.js", `onRecordBeforeCreate("posts", (e) => e.next())`)
	store, err := hooks.NewStore(hooks.Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{IsSuperuser: func(*http.Request) bool { return true }, Hooks: store}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	get := func() (int, map[string]any) {
		res, err := http.Get(srv.URL + "/api/admin/hooks")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var body map[string]any
		_ = json.NewDecoder(res.Body).Decode(&body)
		return res.StatusCode, body
	}
	code, body := get()
	if code != 200 || body["enabled"] != true {
		t.Fatalf("GET hooks: %d %v", code, body)
	}
	files := body["files"].([]any)
	if len(files) != 1 || files[0].(map[string]any)["status"] != "loaded" {
		t.Fatalf("files: %v", files)
	}

	write("broken.js", `onRecordBeforeCreate("posts", (e) => {`)
	res, err := http.Post(srv.URL+"/api/admin/hooks/reload", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("reload: %d", res.StatusCode)
	}
	_, body = get()
	if n := len(body["files"].([]any)); n != 2 {
		t.Fatalf("setelah reload harus 2 file, dapat %d", n)
	}
	// Riwayat muat ulang: manual (partial karena broken.js) di atas startup.
	reloads := body["reloads"].([]any)
	if len(reloads) != 2 {
		t.Fatalf("reloads: %v", reloads)
	}
	last := reloads[0].(map[string]any)
	if last["trigger"] != "manual" || last["status"] != "partial" || last["failed"].([]any)[0] != "broken.js" {
		t.Fatalf("reload terakhir: %v", last)
	}
	if rt := body["runtime"].(map[string]any); rt["hotReload"] != false || rt["timeoutMs"].(float64) != 5000 {
		t.Fatalf("runtime: %v", rt)
	}

	// Tanpa sesi superuser: 401.
	locked := &Server{Hooks: store}
	srv2 := httptest.NewServer(locked.Handler())
	defer srv2.Close()
	r2, _ := http.Get(srv2.URL + "/api/admin/hooks")
	r2.Body.Close()
	if r2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("tanpa sesi = %d", r2.StatusCode)
	}

	// Hooks tidak aktif: daftar kosong, reload 404.
	off := &Server{IsSuperuser: func(*http.Request) bool { return true }}
	srv3 := httptest.NewServer(off.Handler())
	defer srv3.Close()
	r3, _ := http.Get(srv3.URL + "/api/admin/hooks")
	var b3 map[string]any
	_ = json.NewDecoder(r3.Body).Decode(&b3)
	r3.Body.Close()
	if b3["enabled"] != false {
		t.Fatalf("hooks nonaktif: %v", b3)
	}
}
