package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/storage"
)

var (
	pngBytes  = append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00"), bytes.Repeat([]byte{0x42}, 600)...)
	jpegBytes = append([]byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00"), bytes.Repeat([]byte{0x24}, 600)...)
	gifBytes  = append([]byte("GIF89a\x01\x00\x01\x00\x80\x00\x00"), bytes.Repeat([]byte{0x01}, 300)...)
	htmlBytes = []byte("<!DOCTYPE html><html><body><script>alert(1)</script></body></html>")
)

const (
	userA = "11111111-1111-4111-8111-111111111111"
	userB = "22222222-2222-4222-8222-222222222222"
)

// filesEnv adalah env dengan layanan berkas: driver lokal (bawaan) dan postgres.
type filesEnv struct {
	*testEnv
	root string
	mgr  *storage.Manager
	svc  *files.Service
}

func newFilesEnv(t *testing.T, mod ...func(*files.Service)) *filesEnv {
	t.Helper()
	e := newEnv(t)
	root := t.TempDir()
	local, err := storage.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := storage.NewManager(storage.DriverLocal, local, storage.NewPostgres(e.pool, 0))
	if err != nil {
		t.Fatal(err)
	}
	svc := &files.Service{Pool: e.pool, Storage: mgr}
	for _, m := range mod {
		m(svc)
	}
	e.api.Files = svc
	e.api.Records.Files = svc
	return &filesEnv{testEnv: e, root: root, mgr: mgr, svc: svc}
}

// addCollection membuat collection dengan satu field file dan rule create/update terbuka bagi yang login.
func (e *filesEnv) addCollection(name string, field map[string]any, rule string) {
	e.t.Helper()
	if code, out := e.do("POST", "/api/admin/collections", map[string]any{"name": name}); code != 201 {
		e.t.Fatalf("buat collection: %d %v", code, out)
	}
	if code, out := e.do("POST", "/api/admin/collections/"+name+"/fields", field); code != 201 {
		e.t.Fatalf("buat field: %d %v", code, out)
	}
	if rule != "" {
		e.setRule(name, "create", rule)
		e.setRule(name, "update", rule)
	}
}

type upload struct {
	query    string
	headers  map[string]string
	filename string
	ctype    string // Content-Type part (diabaikan server)
	content  []byte
	// extra part non-berkas sebelum berkas.
	fields map[string]string
}

// multipartBody menyusun body multipart ke buffer dan mengembalikan Content-Type-nya.
func (u upload) body() (*bytes.Buffer, string) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range u.fields {
		_ = mw.WriteField(k, v)
	}
	name := u.filename
	if name == "" {
		name = "berkas.bin"
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="file"; filename="`+name+`"`)
	if u.ctype != "" {
		h.Set("Content-Type", u.ctype)
	}
	pw, _ := mw.CreatePart(h)
	_, _ = pw.Write(u.content)
	_ = mw.Close()
	return &buf, mw.FormDataContentType()
}

func (e *filesEnv) post(u upload, hdr map[string]string) (int, http.Header, map[string]any) {
	e.t.Helper()
	body, ctype := u.body()
	return e.postBody(u.query, body, ctype, hdr)
}

func (e *filesEnv) postBody(query string, body io.Reader, ctype string, hdr map[string]string) (int, http.Header, map[string]any) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/files?"+query, body)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, resp.Header, out
}

func asUser(id string) map[string]string { return map[string]string{userHeader: id} }
func asSuper() map[string]string         { return map[string]string{superuserHeader: "1"} }
func errData(out map[string]any) map[string]any {
	d, _ := out["data"].(map[string]any)
	return d
}

func (e *filesEnv) fileRows() int {
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _files`).Scan(&n)
	return n
}

func (e *filesEnv) rootFiles() []string {
	var out []string
	_ = filepath.WalkDir(e.root, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func (e *filesEnv) logCount(action string) int {
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _logs WHERE data ->> 'action' = $1`, action).Scan(&n)
	return n
}

func TestUploadSuccessAndStoredMetadata(t *testing.T) {
	e := newFilesEnv(t)
	e.addCollection("products", map[string]any{"name": "foto", "type": "file", "mimeTypes": []string{"image/*"}}, "@request.auth.id != \"\"")

	// Nama .txt dan Content-Type part text/plain tidak dipercaya: jenis dari isi berkas.
	code, _, out := e.post(upload{query: "collection=products&field=foto", filename: "../../etc/Foto Produk.txt", ctype: "text/plain", content: pngBytes}, asUser(userA))
	if code != 200 {
		t.Fatalf("upload: %d %v", code, out)
	}
	if out["mimeType"] != "image/png" || out["status"] != "pending" || out["name"] != "Foto Produk.txt" ||
		out["collection"] != "products" || out["field"] != "foto" || out["size"] != float64(len(pngBytes)) || out["public"] != false {
		t.Fatalf("respons: %v", out)
	}
	id := out["id"].(string)

	var driver, key, stored, name, mime, status, by, sha string
	var size int64
	var byID string
	err := e.pool.QueryRow(context.Background(), `SELECT storage_driver, storage_key, stored_name, original_name, mime_type, status,
		uploaded_by_collection, uploaded_by_id::text, size_bytes, checksum_sha256 FROM _files WHERE id = $1`, id).
		Scan(&driver, &key, &stored, &name, &mime, &status, &by, &byID, &size, &sha)
	if err != nil {
		t.Fatal(err)
	}
	if driver != "local" || status != "pending" || mime != "image/png" || by != "users" || byID != userA || size != int64(len(pngBytes)) {
		t.Fatalf("baris: %s %s %s %s %s %d", driver, status, mime, by, byID, size)
	}
	if len(stored) != 36 || !strings.HasSuffix(stored, ".png") || strings.Contains(stored, "Foto") || key != stored[:2]+"/"+stored {
		t.Fatalf("nama acak: stored=%q key=%q", stored, key)
	}
	if len(sha) != 64 {
		t.Fatalf("checksum: %q", sha)
	}
	disk, err := os.ReadFile(filepath.Join(e.root, filepath.FromSlash(key)))
	if err != nil || !bytes.Equal(disk, pngBytes) {
		t.Fatalf("isi di disk: %v len=%d", err, len(disk))
	}
	if e.logCount("file.upload") != 1 {
		t.Fatalf("log file.upload: %d", e.logCount("file.upload"))
	}
}

func TestUploadAuthAndTargetValidation(t *testing.T) {
	e := newFilesEnv(t)
	e.addCollection("products", map[string]any{"name": "foto", "type": "file"}, "@request.auth.id != \"\"")
	if code, out := e.do("POST", "/api/admin/collections/products/fields", map[string]any{"name": "judul", "type": "text"}); code != 201 {
		t.Fatalf("%d %v", code, out)
	}
	up := upload{query: "collection=products&field=foto", content: pngBytes}

	if code, _, out := e.post(up, nil); code != 401 {
		t.Fatalf("anonim: %d %v", code, out)
	}
	// Anonim ditolak walau rule create/update terbuka untuk publik: berkas selalu milik pengunggah.
	e.setRule("products", "create", "@public")
	e.setRule("products", "update", "@public")
	if code, _, out := e.post(up, nil); code != 401 {
		t.Fatalf("anonim pada rule publik: %d %v", code, out)
	}
	e.setRule("products", "create", "@request.auth.id != \"\"")
	e.setRule("products", "update", "@request.auth.id != \"\"")
	if code, _, out := e.post(up, map[string]string{"Authorization": "Bearer expired"}); code != 401 {
		t.Fatalf("token kedaluwarsa: %d %v", code, out)
	}
	for _, c := range []struct {
		name, query string
		want        int
		field       string
	}{
		{"tanpa collection", "field=foto", 400, "collection"},
		{"tanpa field", "collection=products", 400, "field"},
		{"collection tidak ada", "collection=hantu&field=foto", 404, ""},
		{"collection internal", "collection=_files&field=foto", 404, ""},
		{"field tidak ada", "collection=products&field=hantu", 400, "field"},
		{"field bukan file", "collection=products&field=judul", 400, "field"},
	} {
		up := up
		up.query = c.query
		code, _, out := e.post(up, asUser(userA))
		if code != c.want {
			t.Errorf("%s: %d %v", c.name, code, out)
		}
		if c.field != "" && errData(out)[c.field] == nil {
			t.Errorf("%s: data tanpa %q: %v", c.name, c.field, out)
		}
	}
	if e.fileRows() != 0 || len(e.rootFiles()) != 0 {
		t.Fatalf("sisa setelah penolakan: %d baris, %v", e.fileRows(), e.rootFiles())
	}
}

func TestUploadRulePreCheck(t *testing.T) {
	e := newFilesEnv(t)
	up := upload{query: "collection=docs&field=lampiran", content: pngBytes}

	// Rule kosong (hanya superuser): pengguna biasa 403, superuser lolos.
	e.addCollection("docs", map[string]any{"name": "lampiran", "type": "file"}, "")
	if code, out := e.do("POST", "/api/admin/collections/docs/fields", map[string]any{"name": "owner", "type": "text"}); code != 201 {
		t.Fatalf("field owner: %d %v", code, out)
	}
	e.setRule("docs", "create", "")
	e.setRule("docs", "update", "")
	if code, _, out := e.post(up, asUser(userA)); code != 403 {
		t.Fatalf("rule kosong, pengguna: %d %v", code, out)
	}
	if code, _, out := e.post(up, asSuper()); code != 200 {
		t.Fatalf("rule kosong, superuser: %d %v", code, out)
	}

	// Cukup salah satu dari create/update yang tidak pasti ditolak.
	e.setRule("docs", "update", "@request.auth.id != \"\"")
	if code, _, out := e.post(up, asUser(userA)); code != 200 {
		t.Fatalf("hanya update terbuka: %d %v", code, out)
	}
	e.setRule("docs", "update", "")
	e.setRule("docs", "create", "@request.auth.id != \"\"")
	if code, _, out := e.post(up, asUser(userA)); code != 200 {
		t.Fatalf("hanya create terbuka: %d %v", code, out)
	}

	// Rule bergantung data record tidak bisa dinilai di sini: lolos, ditegakkan saat berkas dipasang.
	e.setRule("docs", "create", "@request.auth.id = owner")
	if code, _, out := e.post(up, asUser(userA)); code != 200 {
		t.Fatalf("rule berbasis data record: %d %v", code, out)
	}
	// Rule yang memakai body juga tidak ditolak di tahap ini.
	e.setRule("docs", "create", "@request.body.status = \"draft\"")
	if code, _, out := e.post(up, asUser(userA)); code != 200 {
		t.Fatalf("rule berbasis body: %d %v", code, out)
	}
	// Rule yang pasti salah bagi pengguna ini: 403.
	e.setRule("docs", "create", "@request.auth.id = \"bukan-saya\"")
	if code, _, out := e.post(up, asUser(userA)); code != 403 {
		t.Fatalf("rule pasti salah: %d %v", code, out)
	}
}

func TestUploadSizeLimits(t *testing.T) {
	e := newFilesEnv(t)
	// 0.01 MB = 10485 byte.
	e.addCollection("products", map[string]any{"name": "foto", "type": "file", "maxSizeMB": 0.01}, "@request.auth.id != \"\"")
	mb := 0.01
	limit := int(mb * (1 << 20))                                                                    // sama dengan perhitungan server: 10485 byte
	small := append(append([]byte{}, pngBytes...), bytes.Repeat([]byte{1}, limit-len(pngBytes))...) // tepat di batas
	over := append(append([]byte{}, small...), 1)

	if code, _, out := e.post(upload{query: "collection=products&field=foto", content: small}, asUser(userA)); code != 200 {
		t.Fatalf("tepat di batas: %d %v", code, out)
	}
	before, beforeFiles := e.fileRows(), len(e.rootFiles())

	code, _, out := e.post(upload{query: "collection=products&field=foto", content: over}, asUser(userA))
	if code != 413 || errData(out)["code"] != "file_too_large" || errData(out)["maxBytes"] != float64(limit) {
		t.Fatalf("satu byte di atas batas: %d %v", code, out)
	}
	// Jauh di atas batas: ditolak dari Content-Length sebelum body dibaca.
	code, _, out = e.post(upload{query: "collection=products&field=foto", content: append(append([]byte{}, pngBytes...), bytes.Repeat([]byte{2}, 300<<10)...)}, asUser(userA))
	if code != 413 {
		t.Fatalf("jauh di atas batas: %d %v", code, out)
	}
	if e.fileRows() != before || len(e.rootFiles()) != beforeFiles {
		t.Fatalf("sisa setelah 413: baris %d→%d, berkas %d→%d", before, e.fileRows(), beforeFiles, len(e.rootFiles()))
	}
	if e.logCount("file.upload_failed") != 1 {
		t.Fatalf("log gagal: %d", e.logCount("file.upload_failed"))
	}
}

func TestUploadMimeDetection(t *testing.T) {
	e := newFilesEnv(t)
	e.addCollection("shots", map[string]any{"name": "gambar", "type": "file", "mimeTypes": []string{"image/png", "image/gif"}}, "@request.auth.id != \"\"")
	q := "collection=shots&field=gambar"

	// Diizinkan oleh isi, apa pun nama dan Content-Type klien.
	if code, _, out := e.post(upload{query: q, filename: "a.jpg", ctype: "image/jpeg", content: pngBytes}, asUser(userA)); code != 200 || out["mimeType"] != "image/png" {
		t.Fatalf("png berlabel jpg: %d %v", code, out)
	}
	if code, _, out := e.post(upload{query: q, filename: "a.gif", content: gifBytes}, asUser(userA)); code != 200 || out["mimeType"] != "image/gif" {
		t.Fatalf("gif: %d %v", code, out)
	}
	// Ditolak oleh isi walau klien mengaku PNG.
	for _, c := range []struct {
		name     string
		content  []byte
		detected string
	}{
		{"jpeg", jpegBytes, "image/jpeg"},
		{"html menyamar png", htmlBytes, "text/html"},
	} {
		code, _, out := e.post(upload{query: q, filename: "gambar.png", ctype: "image/png", content: c.content}, asUser(userA))
		d := errData(out)
		if code != 415 || d["code"] != "mime_not_allowed" || d["detected"] != c.detected {
			t.Errorf("%s: %d %v", c.name, code, out)
		}
		if allowed, _ := d["allowed"].([]any); len(allowed) != 2 {
			t.Errorf("%s: daftar boleh: %v", c.name, d["allowed"])
		}
	}
	rows := e.fileRows()
	if rows != 2 {
		t.Fatalf("hanya dua berkas yang diizinkan seharusnya tercatat: %d", rows)
	}

	// Tanpa whitelist semua jenis diterima (HTML disimpan apa adanya; penyajiannya selalu unduhan).
	e.addCollection("bebas", map[string]any{"name": "isi", "type": "file"}, "@request.auth.id != \"\"")
	if code, _, out := e.post(upload{query: "collection=bebas&field=isi", content: htmlBytes}, asUser(userA)); code != 200 || out["mimeType"] != "text/html" {
		t.Fatalf("tanpa whitelist: %d %v", code, out)
	}
}

func TestUploadBadRequests(t *testing.T) {
	e := newFilesEnv(t)
	e.addCollection("products", map[string]any{"name": "foto", "type": "file"}, "@request.auth.id != \"\"")
	q := "collection=products&field=foto"

	// Bukan multipart.
	if code, _, out := e.postBody(q, bytes.NewReader(pngBytes), "image/png", asUser(userA)); code != 415 || errData(out)["code"] != "multipart_required" {
		t.Fatalf("bukan multipart: %d %v", code, out)
	}
	if code, _, out := e.postBody(q, strings.NewReader("{}"), "application/json", asUser(userA)); code != 415 {
		t.Fatalf("json: %d %v", code, out)
	}
	// Multipart tanpa part "file".
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("catatan", "tidak ada berkas")
	_ = mw.Close()
	if code, _, out := e.postBody(q, &buf, mw.FormDataContentType(), asUser(userA)); code != 400 || errData(out)["file"] == nil {
		t.Fatalf("tanpa file: %d %v", code, out)
	}
	// Part bernama "file" tanpa nama berkas dianggap bukan berkas.
	buf.Reset()
	mw = multipart.NewWriter(&buf)
	_ = mw.WriteField("file", "teks biasa")
	_ = mw.Close()
	if code, _, out := e.postBody(q, &buf, mw.FormDataContentType(), asUser(userA)); code != 400 {
		t.Fatalf("part file tanpa nama: %d %v", code, out)
	}
	// Berkas kosong.
	if code, _, out := e.post(upload{query: q, content: nil}, asUser(userA)); code != 400 {
		t.Fatalf("kosong: %d %v", code, out)
	}
	// Part lain sebelum berkas dilewati.
	if code, _, out := e.post(upload{query: q, fields: map[string]string{"x": "y"}, content: pngBytes}, asUser(userA)); code != 200 {
		t.Fatalf("part tambahan: %d %v", code, out)
	}
	// Body multipart rusak.
	if code, _, out := e.postBody(q, strings.NewReader("--x\r\nbukan multipart"), "multipart/form-data; boundary=x", asUser(userA)); code != 400 {
		t.Fatalf("multipart rusak: %d %v", code, out)
	}
	if e.fileRows() != 1 {
		t.Fatalf("hanya satu berkas valid: %d", e.fileRows())
	}
	// Method lain.
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/files", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 405 || resp.Header.Get("Allow") != "POST" {
		t.Fatalf("GET /api/files: %d allow=%q", resp.StatusCode, resp.Header.Get("Allow"))
	}
}

func TestUploadFilesNotConfigured(t *testing.T) {
	e := newEnv(t)
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/files?collection=a&field=b", strings.NewReader(""))
	req.Header.Set(userHeader, userA)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 503 {
		t.Fatalf("tanpa layanan berkas: %d", resp.StatusCode)
	}
}

func TestUploadPendingQuota(t *testing.T) {
	e := newFilesEnv(t, func(s *files.Service) { s.PendingQuota = 3 })
	e.addCollection("products", map[string]any{"name": "foto", "type": "file"}, "@request.auth.id != \"\"")
	up := upload{query: "collection=products&field=foto", content: pngBytes}

	for i := range 3 {
		if code, _, out := e.post(up, asUser(userA)); code != 200 {
			t.Fatalf("upload %d: %d %v", i, code, out)
		}
	}
	code, hdr, out := e.post(up, asUser(userA))
	d := errData(out)
	if code != 429 || d["code"] != "pending_quota" || d["limit"] != float64(3) || d["pending"] != float64(3) || hdr.Get("Retry-After") == "" {
		t.Fatalf("melewati kuota: %d %v", code, out)
	}
	// Pengguna lain punya kuotanya sendiri; superuser tidak terkena kuota.
	if code, _, out := e.post(up, asUser(userB)); code != 200 {
		t.Fatalf("pengguna lain: %d %v", code, out)
	}
	for i := range 5 {
		if code, _, out := e.post(up, asSuper()); code != 200 {
			t.Fatalf("superuser %d: %d %v", i, code, out)
		}
	}
	// Berkas yang sudah dipasang tidak lagi dihitung: bebaskan satu slot.
	if _, err := e.pool.Exec(context.Background(), `UPDATE _files SET status = 'attached', attached_at = now()
		WHERE id = (SELECT id FROM _files WHERE uploaded_by_id = $1 ORDER BY created_at LIMIT 1)`, userA); err != nil {
		t.Fatal(err)
	}
	if code, _, out := e.post(up, asUser(userA)); code != 200 {
		t.Fatalf("setelah satu terpasang: %d %v", code, out)
	}
	// Berkas pending yang sudah lewat TTL tidak menahan kuota (menunggu job pembersihan).
	if _, err := e.pool.Exec(context.Background(), `UPDATE _files SET created_at = now() - interval '25 hours' WHERE uploaded_by_id = $1 AND status = 'pending'`, userA); err != nil {
		t.Fatal(err)
	}
	if code, _, out := e.post(up, asUser(userA)); code != 200 {
		t.Fatalf("pending kedaluwarsa tidak dihitung: %d %v", code, out)
	}
}

// Upload serentak dari satu pengguna tidak boleh melewati kuota (hitung + sisip atomik).
func TestUploadQuotaIsAtomic(t *testing.T) {
	e := newFilesEnv(t, func(s *files.Service) { s.PendingQuota = 3 })
	e.addCollection("products", map[string]any{"name": "foto", "type": "file"}, "@request.auth.id != \"\"")
	// Longgarkan pembatas laju: yang diuji adalah kuota.
	e.api.UploadLimiter = &auth.LoginLimiter{Max: 1000, Window: time.Minute}
	up := upload{query: "collection=products&field=foto", content: pngBytes}

	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, _, _ := e.post(up, asUser(userA))
			mu.Lock()
			codes[code]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if codes[200] != 3 || codes[200]+codes[429] != 12 {
		t.Fatalf("hasil: %v", codes)
	}
	if e.fileRows() != 3 || len(e.rootFiles()) != 3 {
		t.Fatalf("baris %d, berkas %d", e.fileRows(), len(e.rootFiles()))
	}
}

func TestUploadRateLimit(t *testing.T) {
	e := newFilesEnv(t)
	e.addCollection("products", map[string]any{"name": "foto", "type": "file"}, "@request.auth.id != \"\"")
	e.api.UploadLimiter = &auth.LoginLimiter{Max: 2, Window: time.Minute}
	up := upload{query: "collection=products&field=foto", content: pngBytes}

	for i := range 2 {
		if code, _, out := e.post(up, asUser(userA)); code != 200 {
			t.Fatalf("upload %d: %d %v", i, code, out)
		}
	}
	code, hdr, out := e.post(up, asUser(userA))
	if code != 429 || errData(out)["code"] != "rate_limited" || hdr.Get("Retry-After") == "" {
		t.Fatalf("melewati laju: %d %v", code, out)
	}
	if code, _, _ := e.post(up, asUser(userB)); code != 200 {
		t.Fatalf("pengguna lain: %d", code)
	}
	// Percobaan yang ditolak validasi tetap dihitung (mencegah menembak endpoint tanpa batas).
	bad := up
	bad.query = "collection=hantu&field=x"
	e.api.UploadLimiter = &auth.LoginLimiter{Max: 2, Window: time.Minute}
	e.post(bad, asUser(userA))
	e.post(bad, asUser(userA))
	if code, _, _ := e.post(up, asUser(userA)); code != 429 {
		t.Fatalf("percobaan gagal tidak dihitung: %d", code)
	}
}

func TestUploadToPostgresDriver(t *testing.T) {
	e := newFilesEnv(t)
	pg, err := e.mgr.For(storage.DriverPostgres)
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := storage.NewManager(storage.DriverPostgres, pg)
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Storage = mgr
	e.addCollection("products", map[string]any{"name": "foto", "type": "file", "maxSizeMB": 10}, "@request.auth.id != \"\"")
	q := "collection=products&field=foto"

	content := append(append([]byte{}, pngBytes...), bytes.Repeat([]byte{7}, 3*storage.ChunkSize)...)
	code, _, out := e.post(upload{query: q, content: content}, asUser(userA))
	if code != 200 {
		t.Fatalf("upload: %d %v", code, out)
	}
	var driver string
	var key *string
	var chunks int
	if err := e.pool.QueryRow(context.Background(), `SELECT storage_driver, storage_key, (SELECT count(*) FROM _file_chunks WHERE file_id = f.id)
		FROM _files f WHERE id = $1`, out["id"]).Scan(&driver, &key, &chunks); err != nil {
		t.Fatal(err)
	}
	if driver != "postgres" || key != nil || chunks != 4 {
		t.Fatalf("driver=%s key=%v potongan=%d", driver, key, chunks)
	}
	if len(e.rootFiles()) != 0 {
		t.Fatal("driver postgres tidak boleh menulis ke disk")
	}

	// Batas driver Postgres (5 MB) berlaku walau field mengizinkan 10 MB; tidak ada sisa.
	huge := append(append([]byte{}, pngBytes...), bytes.Repeat([]byte{9}, 5<<20)...)
	code, _, out = e.post(upload{query: q, content: huge}, asUser(userB))
	if code != 413 || errData(out)["maxBytes"] != float64(5<<20) {
		t.Fatalf("melewati batas driver: %d %v", code, out)
	}
	var rows, allChunks int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*), (SELECT count(*) FROM _file_chunks) FROM _files`).Scan(&rows, &allChunks)
	if rows != 1 || allChunks != 4 {
		t.Fatalf("sisa setelah gagal: baris %d, potongan %d", rows, allChunks)
	}
}

// Klien memutus koneksi di tengah upload: baris dan isi yang sempat tertulis dihapus.
func TestUploadClientDisconnectCleansUp(t *testing.T) {
	e := newFilesEnv(t)
	e.addCollection("products", map[string]any{"name": "foto", "type": "file", "maxSizeMB": 20}, "@request.auth.id != \"\"")

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", `form-data; name="file"; filename="putus.png"`)
		part, _ := mw.CreatePart(h)
		_, _ = part.Write(pngBytes)
		_, _ = part.Write(bytes.Repeat([]byte{3}, 2<<20))
		pw.CloseWithError(errors.New("koneksi putus")) // tanpa penutup multipart
	}()
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/files?collection=products&field=foto", pr)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set(userHeader, userA)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && (e.fileRows() != 0 || len(e.rootFiles()) != 0) {
		time.Sleep(20 * time.Millisecond)
	}
	if e.fileRows() != 0 || len(e.rootFiles()) != 0 {
		t.Fatalf("sisa setelah putus: %d baris, %v", e.fileRows(), e.rootFiles())
	}
	// Tidak ada file sementara tertinggal di folder penyimpanan.
	_ = filepath.WalkDir(e.root, func(p string, d os.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(d.Name(), ".tmp-") {
			t.Errorf("berkas sementara tertinggal: %s", p)
		}
		return nil
	})
}

// Memori server tidak boleh tumbuh mengikuti ukuran berkas (RAM idle < 50 MB, PRD 2.2).
func TestUploadMemoryIsBounded(t *testing.T) {
	e := newFilesEnv(t)
	e.addCollection("videos", map[string]any{"name": "klip", "type": "file", "maxSizeMB": 100}, "@request.auth.id != \"\"")
	const size = 64 << 20

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", `form-data; name="file"; filename="klip.bin"`)
		part, _ := mw.CreatePart(h)
		chunk := make([]byte, 64<<10)
		for n := 0; n < size; n += len(chunk) {
			_, _ = part.Write(chunk)
		}
		_ = mw.Close()
		_ = pw.Close()
	}()

	var ms runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&ms)
	base := ms.HeapAlloc
	var peak atomic.Uint64
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			runtime.GC()
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			for {
				cur := peak.Load()
				if m.HeapAlloc <= cur || peak.CompareAndSwap(cur, m.HeapAlloc) {
					break
				}
			}
			time.Sleep(time.Millisecond)
		}
	}()
	code, _, out := e.postBody("collection=videos&field=klip", pr, mw.FormDataContentType(), asUser(userA))
	close(stop)
	<-done
	if code != 200 || out["size"] != float64(size) {
		t.Fatalf("upload: %d %v", code, out)
	}
	if grew := int64(peak.Load()) - int64(base); grew > 16<<20 {
		t.Fatalf("heap naik %d MiB untuk berkas %d MiB", grew>>20, size>>20)
	}
}
