package api_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/mailer"
)

func TestOverviewShapeAndNoSecrets(t *testing.T) {
	e, _ := newSettingsEnv(t, false)
	e.api.Version = "v9.9.9-test"
	e.api.StartedAt = time.Now().Add(-90 * time.Second)
	e.api.SMTPCredentials = mailer.Credentials{Username: "smtp-user-rahasia", Password: "smtp-pass-rahasia"}
	if code, out := e.do("PATCH", "/api/admin/settings/oauth2", map[string]any{"github": map[string]any{"enabled": true, "clientId": "cid-123", "clientSecret": "oauth-secret-rahasia"}}); code != 200 {
		t.Fatalf("oauth: %d %v", code, out)
	}

	code, body := e.do("GET", "/api/admin/overview", nil)
	if code != 200 {
		t.Fatalf("overview: %d %v", code, body)
	}
	if body["version"] != "v9.9.9-test" || body["env"] != "dev" || body["uptimeSeconds"].(float64) < 89 || body["startedAt"] == "" {
		t.Errorf("identitas: %v", body)
	}
	pg := body["postgres"].(map[string]any)
	if pg["major"].(float64) < 14 || pg["version"] == "" {
		t.Errorf("postgres: %v", pg)
	}
	counts := body["counts"].(map[string]any)
	for _, k := range []string{"collections", "systemCollections", "records", "recordsApproximate", "users", "files"} {
		if _, ok := counts[k]; !ok {
			t.Errorf("counts.%s hilang: %v", k, counts)
		}
	}
	if counts["collections"] != float64(1) || counts["files"] != float64(0) {
		t.Errorf("instance kosong: %v", counts)
	}
	smtp := body["smtp"].(map[string]any)
	if smtp["configured"] != false || smtp["credentialsConfigured"] != true {
		t.Errorf("smtp: %v", smtp)
	}
	if st := body["storage"].(map[string]any); st["driver"] != "local" || len(st["available"].([]any)) < 2 {
		t.Errorf("storage: %v", st)
	}
	if o := body["oauth"].(map[string]any)["enabled"].([]any); len(o) != 1 || o[0] != "github" {
		t.Errorf("oauth: %v", o)
	}
	for _, k := range []string{"plugins", "hooks", "realtime", "warnings", "quickstart"} {
		if body[k] == nil {
			t.Errorf("%s hilang", k)
		}
	}
	steps := stepMap(body)
	if steps["superuser"] != true || steps["collection"] || steps["rules"] || steps["record"] || steps["email"] || steps["file"] {
		t.Errorf("quickstart awal: %v", steps)
	}

	// Tidak ada rahasia di mana pun di respons.
	raw, _ := json.Marshal(body)
	for _, secret := range []string{"smtp-user-rahasia", "smtp-pass-rahasia", "oauth-secret-rahasia", "cid-123", "postgres://", "password", "secret"} {
		if strings.Contains(strings.ToLower(string(raw)), strings.ToLower(secret)) {
			t.Errorf("respons memuat %q: %s", secret, raw)
		}
	}

	// Langkah quickstart ikut berubah.
	e.addCollection("products", map[string]any{"name": "foto", "type": "file"}, "@request.auth.id != \"\"")
	id := e.uploadAs(asUser(userA))
	if code, out := e.as(userA, "POST", "/api/collections/products/records", map[string]any{"foto": id}); code != 200 {
		t.Fatalf("record: %d %v", code, out)
	}
	_, body = e.do("GET", "/api/admin/overview", nil)
	steps = stepMap(body)
	if !steps["collection"] || !steps["rules"] || !steps["record"] || !steps["file"] || steps["email"] {
		t.Errorf("quickstart sesudah: %v", steps)
	}
	counts = body["counts"].(map[string]any)
	if counts["collections"] != float64(2) || counts["records"] != float64(1) || counts["files"] != float64(1) {
		t.Errorf("counts sesudah: %v", counts)
	}
	if code, _ := e.anon("GET", "/api/admin/overview", nil); code != 401 {
		t.Errorf("anon: %d", code)
	}
}

func stepMap(body map[string]any) map[string]bool {
	out := map[string]bool{}
	for _, s := range body["quickstart"].(map[string]any)["steps"].([]any) {
		m := s.(map[string]any)
		out[m["id"].(string)] = m["done"].(bool)
	}
	return out
}

func TestOverviewWarnings(t *testing.T) {
	e := newEnv(t)
	e.api.MigrationsDir = t.TempDir()
	if err := os.WriteFile(e.api.MigrationsDir+"/0001_x.sql", []byte("CREATE TABLE x1 (id int);"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, body := e.do("GET", "/api/admin/overview", nil)
	ws := body["warnings"].([]any)
	if len(ws) != 1 || ws[0].(map[string]any)["code"] != "migrations_pending" || ws[0].(map[string]any)["items"].([]any)[0] != "0001_x.sql" {
		t.Errorf("warnings: %v", ws)
	}
}
