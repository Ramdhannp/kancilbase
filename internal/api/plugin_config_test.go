package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/plugins/midtrans"
)

func (e *testEnv) dbConfig(name string) map[string]any {
	e.t.Helper()
	var raw []byte
	if err := e.pool.QueryRow(context.Background(), `SELECT config FROM _plugins WHERE name=$1`, name).Scan(&raw); err != nil {
		e.t.Fatal(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(raw, &m); err != nil {
		e.t.Fatal(err)
	}
	return m
}

func settingByKey(t *testing.T, item map[string]any, key string) map[string]any {
	t.Helper()
	for _, s := range item["settings"].([]any) {
		if m := s.(map[string]any); m["key"] == key {
			return m
		}
	}
	t.Fatalf("setting %s tidak ada: %v", key, item["settings"])
	return nil
}

func TestAdminPluginConfigPatch(t *testing.T) {
	e, reg := newPluginEnv(t)
	if err := reg.Load(midtrans.New(midtrans.Options{})); err != nil {
		t.Fatal(err)
	}
	e.installPlugin("midtrans", "1.0.0", `{}`, false)
	const path = "/api/admin/plugins/midtrans/config"

	// Non-rahasia: tersimpan, respons memuat plugin + kunci yang berubah.
	st, body := e.do("PATCH", path, map[string]any{"config": map[string]any{"production": true, "client_key": "SB-Mid-client-abc123"}})
	if st != 200 {
		t.Fatalf("patch = %d %v", st, body)
	}
	if got := body["changed"].([]any); len(got) != 2 {
		t.Fatalf("changed = %v", got)
	}
	cfg := e.dbConfig("midtrans")
	if cfg["production"] != true || cfg["client_key"] != "SB-Mid-client-abc123" {
		t.Fatalf("config db = %v", cfg)
	}
	item := body["plugin"].(map[string]any)
	if s := settingByKey(t, item, "production"); s["setInDb"] != true || s["value"] != true || s["secret"] != false {
		t.Fatalf("production = %v", s)
	}
	if s := settingByKey(t, item, "server_key"); s["secret"] != true || s["setInDb"] != false || s["setInEnv"] != false || s["envName"] != plugins.EnvName("midtrans", "server_key") {
		t.Fatalf("server_key = %v", s)
	}

	// Tanpa perubahan: changed kosong, tidak ada log kedua.
	st, body = e.do("PATCH", path, map[string]any{"config": map[string]any{"production": true}})
	if st != 200 || len(body["changed"].([]any)) != 0 {
		t.Fatalf("noop = %d %v", st, body)
	}

	// Rahasia ditolak 400 secret_must_be_env; tidak ada yang tersimpan (atomik, juga kunci sah lain).
	before := e.dbConfig("midtrans")
	st, body = e.do("PATCH", path, map[string]any{"config": map[string]any{"server_key": "SB-Mid-server-RAHASIA1", "production": false}})
	if st != 400 {
		t.Fatalf("secret = %d %v", st, body)
	}
	data := body["data"].(map[string]any)
	if data["code"] != "secret_must_be_env" {
		t.Fatalf("data = %v", data)
	}
	f := data["server_key"].(map[string]any)
	if f["code"] != "secret_must_be_env" || f["env"] != plugins.EnvName("midtrans", "server_key") || !strings.Contains(f["message"].(string), plugins.EnvName("midtrans", "server_key")) {
		t.Fatalf("field = %v", f)
	}
	if strings.Contains(body["message"].(string), "RAHASIA1") || strings.Contains(e.mustJSON(body), "RAHASIA1") {
		t.Fatal("nilai rahasia dipantulkan di respons")
	}
	after := e.dbConfig("midtrans")
	if after["production"] != before["production"] || after["server_key"] != nil {
		t.Fatalf("config berubah: %v -> %v", before, after)
	}

	// Validasi per field: semua galat sekaligus; kunci tak dikenal ditolak.
	st, body = e.do("PATCH", path, map[string]any{"config": map[string]any{"client_key": "salah", "production": "mungkin", "bogus": 1}})
	if st != 400 {
		t.Fatalf("validasi = %d %v", st, body)
	}
	data = body["data"].(map[string]any)
	for _, k := range []string{"client_key", "production", "bogus"} {
		if _, ok := data[k].(map[string]any); !ok {
			t.Fatalf("galat %s hilang: %v", k, data)
		}
	}
	if data["code"] != "validation" {
		t.Fatalf("code = %v", data["code"])
	}

	// null menghapus.
	st, _ = e.do("PATCH", path, map[string]any{"config": map[string]any{"client_key": nil}})
	if st != 200 {
		t.Fatalf("hapus = %d", st)
	}
	if _, ok := e.dbConfig("midtrans")["client_key"]; ok {
		t.Fatal("client_key tidak terhapus")
	}

	// Body salah bentuk, plugin tak ada.
	if st, _ = e.do("PATCH", path, map[string]any{}); st != 400 {
		t.Fatalf("tanpa config = %d", st)
	}
	if st, _ = e.do("PATCH", "/api/admin/plugins/tidak-ada/config", map[string]any{"config": map[string]any{}}); st != 404 {
		t.Fatalf("plugin tak ada = %d", st)
	}

	// Audit: kunci saja, tanpa nilai.
	var n int
	var data2 string
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*), coalesce(max(data::text),'') FROM _logs WHERE message='plugin.config'`).Scan(&n, &data2); err != nil {
		t.Fatal(err)
	}
	if n != 2 || strings.Contains(data2, "SB-Mid") {
		t.Fatalf("audit n=%d data=%s", n, data2)
	}
}

func TestAdminPluginConfigSecretStatusFromEnv(t *testing.T) {
	e, reg := newPluginEnv(t)
	if err := reg.Load(midtrans.New(midtrans.Options{})); err != nil {
		t.Fatal(err)
	}
	// Instalasi lama menyimpan rahasia di DB: tidak dipakai dan tidak pernah bocor lewat API.
	e.installPlugin("midtrans", "1.0.0", `{"server_key":"SB-Mid-server-LAMADB1"}`, false)
	t.Setenv(plugins.EnvName("midtrans", "client_key"), "SB-Mid-client-envval")
	raw := e.rawBody("GET", "/api/admin/plugins")
	if strings.Contains(raw, "LAMADB1") || strings.Contains(raw, "envval") {
		t.Fatalf("nilai bocor: %s", raw)
	}
	st, body := e.do("GET", "/api/admin/plugins", nil)
	if st != 200 {
		t.Fatal(st)
	}
	item := body["items"].([]any)[0].(map[string]any)
	if s := settingByKey(t, item, "client_key"); s["setInEnv"] != true || s["setInDb"] != false {
		t.Fatalf("client_key = %v", s)
	}
}

func TestAdminPluginConfigIsSuperuserOnly(t *testing.T) {
	e, reg := newPluginEnv(t)
	if err := reg.Load(midtrans.New(midtrans.Options{})); err != nil {
		t.Fatal(err)
	}
	e.installPlugin("midtrans", "1.0.0", `{}`, false)
	body := map[string]any{"config": map[string]any{"production": true}}
	if st, _ := e.anon("PATCH", "/api/admin/plugins/midtrans/config", body); st != 401 {
		t.Fatalf("anon = %d", st)
	}
	if st, _ := e.as("u1", "PATCH", "/api/admin/plugins/midtrans/config", body); st != 401 && st != 403 {
		t.Fatalf("user = %d", st)
	}
	if len(e.dbConfig("midtrans")) != 0 {
		t.Fatal("non-superuser mengubah config")
	}
}

func (e *testEnv) mustJSON(v any) string {
	e.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}
