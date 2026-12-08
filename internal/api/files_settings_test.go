package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/storage"
)

// newSettingsEnv: env berkas dengan Runtime (driver dibangun dari _settings) seperti di server sungguhan.
func newSettingsEnv(t *testing.T, s3Creds bool) (*filesEnv, *files.Runtime) {
	t.Helper()
	e := newFilesEnv(t)
	local, err := e.mgr.For(storage.DriverLocal)
	if err != nil {
		t.Fatal(err)
	}
	rt := &files.Runtime{Pool: e.pool, Local: local}
	if s3Creds {
		rt.S3AccessKey, rt.S3SecretKey = "AKIATESTKEY", "rahasia-s3-tes"
	}
	e.svc.Runtime = rt
	return e, rt
}

// fakeBucket meniru S3 minimal: HEAD/GET bucket → 200, bucket lain → NoSuchBucket.
func fakeBucket(t *testing.T, bucket string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.Trim(r.URL.Path, "/")
		if path == bucket {
			w.WriteHeader(200)
			return
		}
		// Objek uji dari S3.Check: tulis dan hapus.
		if strings.HasPrefix(path, bucket+"/") && (r.Method == http.MethodPut || r.Method == http.MethodDelete) {
			_, _ = io.Copy(io.Discard, r.Body)
			if r.Method == http.MethodDelete {
				w.WriteHeader(204)
				return
			}
			w.Header().Set("ETag", `"d41d8cd98f00b204e9800998ecf8427e"`)
			w.WriteHeader(200)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`<?xml version="1.0"?><Error><Code>NoSuchBucket</Code><Message>x</Message></Error>`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (e *filesEnv) storageGet() map[string]any {
	e.t.Helper()
	code, out := e.do("GET", "/api/admin/settings/storage", nil)
	if code != 200 {
		e.t.Fatalf("GET storage: %d %v", code, out)
	}
	return out
}

func warningCodes(out map[string]any) map[string]bool {
	m := map[string]bool{}
	ws, _ := out["warnings"].([]any)
	for _, w := range ws {
		m[w.(map[string]any)["code"].(string)] = true
	}
	return m
}

func TestStorageSettingsDefaultsAndAccess(t *testing.T) {
	e, _ := newSettingsEnv(t, true)
	out := e.storageGet()
	s3, _ := out["s3"].(map[string]any)
	if out["driver"] != "local" || out["maxSizeMB"] != float64(100) || out["postgresMaxSizeMB"] != float64(5) || out["effectiveMB"] != float64(100) ||
		s3["credentialsConfigured"] != true || s3["endpoint"] != "" {
		t.Fatalf("bawaan: %v", out)
	}
	if av, _ := out["available"].([]any); len(av) != 2 || av[0] != "local" || av[1] != "postgres" {
		t.Fatalf("available: %v", out["available"])
	}
	// Kredensial tidak pernah keluar dari API.
	raw, _ := json.Marshal(out)
	if bytes.Contains(raw, []byte("AKIATESTKEY")) || bytes.Contains(raw, []byte("rahasia-s3-tes")) {
		t.Fatalf("kredensial bocor: %s", raw)
	}
	for _, method := range []string{"GET", "PATCH"} {
		if code, _ := e.anon(method, "/api/admin/settings/storage", map[string]any{}); code != 401 {
			t.Fatalf("anonim %s: %d", method, code)
		}
		if code, _ := e.as(userA, method, "/api/admin/settings/storage", map[string]any{}); code != 401 && code != 403 {
			t.Fatalf("pengguna biasa %s: %d", method, code)
		}
	}
}

func TestStorageSettingsValidation(t *testing.T) {
	e, _ := newSettingsEnv(t, true)
	cases := []struct {
		name  string
		body  map[string]any
		field string
	}{
		{"driver tak dikenal", map[string]any{"driver": "ftp"}, "driver"},
		{"batas global nol", map[string]any{"maxSizeMB": 0}, "maxSizeMB"},
		{"batas global di atas 100", map[string]any{"maxSizeMB": 101}, "maxSizeMB"},
		{"batas postgres nol", map[string]any{"postgresMaxSizeMB": 0}, "postgresMaxSizeMB"},
		{"batas postgres di atas 100", map[string]any{"postgresMaxSizeMB": 101}, "postgresMaxSizeMB"},
		{"endpoint dengan path", map[string]any{"s3": map[string]any{"endpoint": "https://host/path"}}, "s3.endpoint"},
		{"bucket huruf besar", map[string]any{"s3": map[string]any{"bucket": "Bucket-Salah"}}, "s3.bucket"},
		{"bucket terlalu pendek", map[string]any{"s3": map[string]any{"bucket": "ab"}}, "s3.bucket"},
		{"prefix naik direktori", map[string]any{"s3": map[string]any{"prefix": "../x"}}, "s3.prefix"},
		{"region berspasi", map[string]any{"s3": map[string]any{"region": "ap southeast"}}, "s3.region"},
		{"driver s3 tanpa konfigurasi", map[string]any{"driver": "s3"}, "s3"},
	}
	for _, c := range cases {
		code, out := e.do("PATCH", "/api/admin/settings/storage", c.body)
		if code != 400 {
			t.Errorf("%s: %d %v", c.name, code, out)
			continue
		}
		if _, ok := errData(out)[c.field]; !ok {
			t.Errorf("%s: field %q tidak ada di %v", c.name, c.field, out)
		}
	}
	// Tidak ada yang tersimpan.
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _settings WHERE key LIKE 'storage.%'`).Scan(&n)
	if n != 0 {
		t.Fatalf("setelan salah tersimpan: %d baris", n)
	}
}

func TestStorageSettingsPartialPatchPersists(t *testing.T) {
	e, _ := newSettingsEnv(t, false)
	if code, out := e.do("PATCH", "/api/admin/settings/storage", map[string]any{"maxSizeMB": 7}); code != 200 || out["maxSizeMB"] != float64(7) {
		t.Fatalf("patch: %d %v", code, out)
	}
	if code, out := e.do("PATCH", "/api/admin/settings/storage", map[string]any{"s3": map[string]any{"endpoint": " http://minio:9000 ", "bucket": "uploads", "pathStyle": true}}); code != 200 {
		t.Fatalf("patch s3: %d %v", code, out)
	}
	out := e.storageGet()
	s3 := out["s3"].(map[string]any)
	if out["maxSizeMB"] != float64(7) || out["postgresMaxSizeMB"] != float64(5) || out["driver"] != "local" ||
		s3["endpoint"] != "http://minio:9000" || s3["bucket"] != "uploads" || s3["pathStyle"] != true {
		t.Fatalf("hasil: %v", out)
	}
	// Setelan lengkap tetapi kredensial tidak ada: peringatan, S3 tidak tersedia, driver lokal tetap jalan.
	if w := warningCodes(out); !w["s3_unavailable"] {
		t.Fatalf("peringatan: %v", out["warnings"])
	}
	if av, _ := out["available"].([]any); len(av) != 2 {
		t.Fatalf("available: %v", av)
	}
	// Kredensial tidak pernah masuk _settings.
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _settings WHERE key LIKE 'storage.%' AND (key ILIKE '%secret%' OR key ILIKE '%access%')`).Scan(&n)
	if n != 0 {
		t.Fatal("kunci kredensial ada di _settings")
	}
}

func TestSelectS3NeedsCredentialsAndReachableBucket(t *testing.T) {
	srv := fakeBucket(t, "uploads")
	s3 := func(bucket string) map[string]any {
		return map[string]any{"endpoint": srv.URL, "bucket": bucket, "pathStyle": true, "region": "us-east-1"}
	}

	// Tanpa kredensial di environment: ditolak.
	e, _ := newSettingsEnv(t, false)
	code, out := e.do("PATCH", "/api/admin/settings/storage", map[string]any{"driver": "s3", "s3": s3("uploads")})
	if code != 400 || !strings.Contains(errData(out)["driver"].(map[string]any)["message"].(string), "kredensial") {
		t.Fatalf("tanpa kredensial: %d %v", code, out)
	}

	// Kredensial ada tetapi bucket tidak ada: ditolak dan tidak tersimpan.
	e, _ = newSettingsEnv(t, true)
	code, out = e.do("PATCH", "/api/admin/settings/storage", map[string]any{"driver": "s3", "s3": s3("tidak-ada")})
	if code != 400 || !strings.Contains(errData(out)["driver"].(map[string]any)["message"].(string), "gagal") {
		t.Fatalf("bucket salah: %d %v", code, out)
	}
	if got := e.storageGet(); got["driver"] != "local" || got["s3"].(map[string]any)["bucket"] != "" {
		t.Fatalf("tersimpan walau gagal: %v", got)
	}

	// Benar: driver s3 aktif dan terdaftar sebagai driver tersedia.
	code, out = e.do("PATCH", "/api/admin/settings/storage", map[string]any{"driver": "s3", "s3": s3("uploads")})
	if code != 200 || out["driver"] != "s3" {
		t.Fatalf("pilih s3: %d %v", code, out)
	}
	if av, _ := out["available"].([]any); len(av) != 3 || av[2] != "s3" {
		t.Fatalf("available: %v", out["available"])
	}
	raw, _ := json.Marshal(out)
	if bytes.Contains(raw, []byte("rahasia-s3-tes")) {
		t.Fatal("secret bocor")
	}
}

func TestPostgresDriverLimitAndWarning(t *testing.T) {
	e, _ := newSettingsEnv(t, false)
	e.addCollection("docs", map[string]any{"name": "lampiran", "type": "file", "maxSizeMB": 50}, "@request.auth.id != \"\"")

	code, out := e.do("PATCH", "/api/admin/settings/storage", map[string]any{"driver": "postgres"})
	if code != 200 || out["effectiveMB"] != float64(5) {
		t.Fatalf("pilih postgres: %d %v", code, out)
	}
	w := warningCodes(out)
	if !w["postgres_driver"] || !w["field_exceeds_limit"] {
		t.Fatalf("peringatan: %v", out["warnings"])
	}
	var over map[string]any
	for _, x := range out["warnings"].([]any) {
		if m := x.(map[string]any); m["code"] == "field_exceeds_limit" {
			over = m
		}
	}
	if over["collection"] != "docs" || over["field"] != "lampiran" {
		t.Fatalf("field melebihi batas: %v", over)
	}

	// Upload kecil masuk ke driver Postgres dan isinya bisa dibuka.
	code, _, up := e.post(upload{query: "collection=docs&field=lampiran", content: pngBytes}, asUser(userA))
	if code != 200 || up["size"] != float64(len(pngBytes)) {
		t.Fatalf("upload kecil: %d %v", code, up)
	}
	id := up["id"].(string)
	var driver string
	_ = e.pool.QueryRow(context.Background(), `SELECT storage_driver FROM _files WHERE id = $1`, id).Scan(&driver)
	if driver != "postgres" || len(e.rootFiles()) != 0 {
		t.Fatalf("driver %q, berkas lokal %v", driver, e.rootFiles())
	}

	// 6 MB > 5 MB: ditolak dengan alasan driver Postgres, walau field mengizinkan 50 MB. Tidak ada sisa.
	before := e.fileRows()
	big := bytes.Repeat([]byte("A"), 6<<20)
	code, _, out = e.post(upload{query: "collection=docs&field=lampiran", content: big}, asUser(userA))
	if code != 413 {
		t.Fatalf("6 MB: %d %v", code, out)
	}
	d := errData(out)
	if d["code"] != "file_too_large" || d["limit"] != "postgres" || d["maxBytes"] != float64(5<<20) ||
		!strings.Contains(out["message"].(string), "Postgres") || !strings.Contains(out["message"].(string), "5 MB") {
		t.Fatalf("alasan 413: %v", out)
	}
	if e.fileRows() != before {
		t.Fatalf("baris _files tersisa: %d → %d", before, e.fileRows())
	}
	var chunks int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _file_chunks WHERE file_id <> $1`, id).Scan(&chunks)
	if chunks != 0 {
		t.Fatalf("potongan sisa: %d", chunks)
	}

	// Mengubah batas Postgres berlaku seketika.
	if code, out := e.do("PATCH", "/api/admin/settings/storage", map[string]any{"postgresMaxSizeMB": 8}); code != 200 || out["effectiveMB"] != float64(8) {
		t.Fatalf("batas postgres: %d %v", code, out)
	}
	if code, _, out := e.post(upload{query: "collection=docs&field=lampiran", content: big}, asUser(userA)); code != 200 {
		t.Fatalf("6 MB dengan batas 8: %d %v", code, out)
	}

	// Pindah ke local: berkas lama tetap dibuka dari Postgres, upload baru ke disk.
	if code, _ := e.do("PATCH", "/api/admin/settings/storage", map[string]any{"driver": "local"}); code != 200 {
		t.Fatal("kembali ke local")
	}
	f, err := e.svc.Lookup(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := e.svc.Open(context.Background(), f)
	if err != nil {
		t.Fatalf("buka berkas lama: %v", err)
	}
	_ = rc.Close()
	code, _, up = e.post(upload{query: "collection=docs&field=lampiran", content: pngBytes}, asUser(userA))
	if code != 200 || len(e.rootFiles()) != 1 {
		t.Fatalf("upload ke local: %d %v root=%v", code, up, e.rootFiles())
	}
}

func TestEffectiveLimitSource(t *testing.T) {
	e, _ := newSettingsEnv(t, false)
	e.addCollection("docs", map[string]any{"name": "kecil", "type": "file", "maxSizeMB": 1}, "@request.auth.id != \"\"")
	e.addCollection("arsip", map[string]any{"name": "besar", "type": "file", "maxSizeMB": 50}, "@request.auth.id != \"\"")
	two := bytes.Repeat([]byte("B"), 2<<20)
	try := func(coll, field string) (int, map[string]any) {
		code, _, out := e.post(upload{query: "collection=" + coll + "&field=" + field, content: two}, asUser(userA))
		return code, out
	}
	check := func(label, coll, field, source string, bytesLimit float64) {
		t.Helper()
		code, out := try(coll, field)
		d := errData(out)
		if code != 413 || d["limit"] != source || d["maxBytes"] != bytesLimit {
			t.Fatalf("%s: %d %v", label, code, out)
		}
	}
	// Global 100 MB: field kecil (1 MB) yang menentukan.
	check("field", "docs", "kecil", "field", float64(1<<20))
	// Global 1 MB lebih kecil dari field 50 MB.
	if code, _ := e.do("PATCH", "/api/admin/settings/storage", map[string]any{"maxSizeMB": 1}); code != 200 {
		t.Fatal("patch global")
	}
	check("global", "arsip", "besar", "global", float64(1<<20))
	// Seri (field 1 MB, global 1 MB): field yang disebut.
	check("seri", "docs", "kecil", "field", float64(1<<20))
	// Global dinaikkan: 2 MB lolos di field besar.
	if code, _ := e.do("PATCH", "/api/admin/settings/storage", map[string]any{"maxSizeMB": 60}); code != 200 {
		t.Fatal("patch global 60")
	}
	if code, out := try("arsip", "besar"); code != 200 {
		t.Fatalf("lolos: %d %v", code, out)
	}
	// Content-Length besar ditolak sebelum body dibaca, dengan alasan yang sama.
	if code, _ := e.do("PATCH", "/api/admin/settings/storage", map[string]any{"maxSizeMB": 1}); code != 200 {
		t.Fatal("patch global 1")
	}
	body := bytes.NewReader(make([]byte, 3<<20))
	code, _, out := e.postBody("collection=arsip&field=besar", body, "multipart/form-data; boundary=x", asUser(userA))
	if code != 413 || errData(out)["limit"] != "global" {
		t.Fatalf("Content-Length: %d %v", code, out)
	}
}

func TestUnavailableDefaultDriverRejectsUpload(t *testing.T) {
	e, rt := newSettingsEnv(t, false)
	e.addCollection("docs", map[string]any{"name": "lampiran", "type": "file"}, "@request.auth.id != \"\"")
	code, _, old := e.post(upload{query: "collection=docs&field=lampiran", content: pngBytes}, asUser(userA))
	if code != 200 {
		t.Fatalf("upload awal: %d %v", code, old)
	}
	// Setelan S3 tersimpan (mis. oleh instance lain atau SQL) tetapi kredensial tidak ada di sini.
	for k, v := range map[string]string{"storage.driver": `"s3"`, "storage.s3.endpoint": `"http://minio:9000"`, "storage.s3.bucket": `"uploads"`} {
		if _, err := e.pool.Exec(context.Background(), `INSERT INTO _settings (key, value) VALUES ($1, $2::jsonb) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, k, v); err != nil {
			t.Fatal(err)
		}
	}
	rt.Invalidate()
	before := e.fileRows()
	code, _, out := e.post(upload{query: "collection=docs&field=lampiran", content: pngBytes}, asUser(userA))
	if code != 503 || errData(out)["code"] != "storage_unavailable" || e.fileRows() != before {
		t.Fatalf("upload: %d %v (baris %d→%d)", code, out, before, e.fileRows())
	}
	got := e.storageGet()
	if w := warningCodes(got); !w["driver_unavailable"] {
		t.Fatal("peringatan driver_unavailable tidak ada")
	}
	for _, x := range got["warnings"].([]any) {
		if m := x.(map[string]any); m["code"] == "driver_unavailable" && !strings.Contains(m["message"].(string), "KANCIL_S3_ACCESS_KEY") {
			t.Fatalf("alasan tidak disebut: %v", m["message"])
		}
	}
	// Berkas lama (driver local) tetap dibuka.
	f, _ := e.svc.Lookup(context.Background(), old["id"].(string))
	rc, err := e.svc.Open(context.Background(), f)
	if err != nil {
		t.Fatalf("berkas lama: %v", err)
	}
	_ = rc.Close()
}

func TestRuntimePicksUpSettingsAfterTTL(t *testing.T) {
	e, rt := newSettingsEnv(t, false)
	rt.TTL = 40 * time.Millisecond
	snap, err := rt.Current(context.Background())
	if err != nil || snap.Settings.Driver != "local" {
		t.Fatalf("awal: %v %v", snap, err)
	}
	// Instance lain mengubah setelan langsung di database.
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO _settings (key, value) VALUES ('storage.driver', '"postgres"')`); err != nil {
		t.Fatal(err)
	}
	if s2, _ := rt.Current(context.Background()); s2.Settings.Driver != "local" {
		t.Fatal("snapshot harus dipakai selama TTL")
	}
	time.Sleep(80 * time.Millisecond)
	if s3, _ := rt.Current(context.Background()); s3.Settings.Driver != "postgres" || s3.Default.Name() != "postgres" {
		t.Fatalf("setelah TTL: %+v", s3.Settings)
	}
}
