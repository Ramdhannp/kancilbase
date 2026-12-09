package api_test

import (
	"context"
	"testing"
)

const logSettingsPath = "/api/admin/settings/logs"

func TestLogSettings(t *testing.T) {
	e := newJWTEnv(t)
	adminID := seedSuperuser(e, "admin@contoh.id", "kancil12345")
	seedUser(e, "rani@contoh.id", "rani-kancil-99")
	tok := login(e, "admin@contoh.id", "kancil12345")["token"].(string)
	userTok := loginUser(e, "rani@contoh.id", "rani-kancil-99")["token"].(string)

	// 401 tanpa sesi, 403 untuk pengguna biasa; keduanya untuk GET dan PATCH.
	for _, method := range []string{"GET", "PATCH"} {
		body := map[string]any(nil)
		if method == "PATCH" {
			body = map[string]any{"retentionDays": 7}
		}
		if code, _ := e.send(method, logSettingsPath, body, nil); code != 401 {
			t.Errorf("%s anonim: %d", method, code)
		}
		if code, out := e.send(method, logSettingsPath, body, bearer(userTok)); code != 403 {
			t.Errorf("%s pengguna biasa: %d %v", method, code, out)
		}
	}

	// Bawaan: 30 hari.
	code, out := e.send("GET", logSettingsPath, nil, bearer(tok))
	if code != 200 || out["retentionDays"] != float64(30) || out["default"] != float64(30) || out["min"] != float64(1) {
		t.Fatalf("bawaan: %d %v", code, out)
	}

	// Validasi.
	bad := map[string]any{
		"kosong":          map[string]any{},
		"null":            map[string]any{"retentionDays": nil},
		"negatif":         map[string]any{"retentionDays": -1},
		"pecahan":         map[string]any{"retentionDays": 1.5},
		"terlalu besar":   map[string]any{"retentionDays": 3651},
		"bukan angka":     map[string]any{"retentionDays": "7"},
		"huruf":           map[string]any{"retentionDays": "tujuh"},
		"setelan salah":   map[string]any{"retention": 7},
		"array":           []any{7},
		"terlalu raksasa": map[string]any{"retentionDays": 1e300},
	}
	for name, body := range bad {
		code, out := e.send("PATCH", logSettingsPath, body, bearer(tok))
		if code != 400 {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	if e.logs("settings.logs.update") != 0 {
		t.Fatal("permintaan ditolak tidak boleh dicatat sebagai perubahan")
	}
	if _, out := e.send("GET", logSettingsPath, nil, bearer(tok)); out["retentionDays"] != float64(30) {
		t.Fatalf("setelan berubah oleh permintaan ditolak: %v", out)
	}

	// Simpan: nilai baru, 0 (selamanya), dan batas 1 dan 3650.
	for _, days := range []float64{7, 0, 1, 3650} {
		code, out := e.send("PATCH", logSettingsPath, map[string]any{"retentionDays": days}, bearer(tok))
		if code != 200 || out["retentionDays"] != days {
			t.Fatalf("simpan %v: %d %v", days, code, out)
		}
		if _, got := e.send("GET", logSettingsPath, nil, bearer(tok)); got["retentionDays"] != days {
			t.Fatalf("GET setelah simpan %v: %v", days, got)
		}
	}

	// Perubahan tercatat di _logs beserta aktornya, dengan nilai sebelum dan sesudah.
	if n := e.logs("settings.logs.update"); n != 4 {
		t.Fatalf("log perubahan = %d, want 4", n)
	}
	var actorCol, actorID, before, after string
	if err := e.pool.QueryRow(context.Background(), `SELECT actor_collection, actor_id::text, data->>'before', data->>'after'
		FROM _logs WHERE message = 'settings.logs.update' ORDER BY id LIMIT 1`).Scan(&actorCol, &actorID, &before, &after); err != nil {
		t.Fatal(err)
	}
	if actorCol != "_superusers" || actorID != adminID || before != "30" || after != "7" {
		t.Errorf("log: aktor %s/%s before=%s after=%s", actorCol, actorID, before, after)
	}
}
