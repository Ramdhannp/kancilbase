package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/storage"
)

var svgBytes = []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"><script>alert(1)</script></svg>`)

type resp struct {
	code int
	hdr  http.Header
	body []byte
}

func (e *filesEnv) get(method, path string, hdr map[string]string) resp {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	// Jangan ikuti pengalihan: yang diuji adalah isi respons pertama.
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return resp{r.StatusCode, r.Header, b}
}

// attachedFile mengunggah berkas sebagai pengguna `who`, memasangnya ke record products
// (title = title), dan mengembalikan id berkas dan id record.
func (e *filesEnv) attachedFile(who, title string, content []byte, filename string) (fileID, recordID string) {
	e.t.Helper()
	code, _, out := e.post(upload{query: "collection=products&field=foto", filename: filename, content: content}, asUser(who))
	if code != 200 {
		e.t.Fatalf("upload: %d %v", code, out)
	}
	fileID = out["id"].(string)
	code, rec := e.as(who, "POST", "/api/collections/products/records", map[string]any{"title": title, "foto": fileID})
	if code != 200 {
		e.t.Fatalf("buat record: %d %v", code, rec)
	}
	return fileID, rec["id"].(string)
}

func newServeEnv(t *testing.T) *filesEnv {
	t.Helper()
	e := newAttachEnv(t)
	e.setRule("products", "view", `@request.auth.id != ""`)
	return e
}

func TestServeFileHeadersAndContent(t *testing.T) {
	e := newServeEnv(t)
	id, _ := e.attachedFile(userA, "x", pngBytes, "Foto Produk.png")
	r := e.get("GET", "/api/files/"+id, asUser(userA))
	if r.code != 200 || !bytes.Equal(r.body, pngBytes) {
		t.Fatalf("sajikan: %d len=%d", r.code, len(r.body))
	}
	want := map[string]string{
		"Content-Type":           "image/png",
		"X-Content-Type-Options": "nosniff",
		"Cache-Control":          "private, no-cache",
		"Accept-Ranges":          "bytes",
	}
	for k, v := range want {
		if r.hdr.Get(k) != v {
			t.Errorf("%s = %q, mau %q", k, r.hdr.Get(k), v)
		}
	}
	if d := r.hdr.Get("Content-Disposition"); !strings.HasPrefix(d, "inline") || !strings.Contains(d, "Foto Produk.png") {
		t.Errorf("Content-Disposition = %q", d)
	}
	if !strings.Contains(r.hdr.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("CSP = %q", r.hdr.Get("Content-Security-Policy"))
	}
	etag := r.hdr.Get("ETag")
	if len(etag) != 66 { // "<64 heks>"
		t.Fatalf("ETag = %q", etag)
	}

	// Validasi ulang: If-None-Match dengan ETag yang sama = 304 tanpa body, tetap lewat pemeriksaan akses.
	r = e.get("GET", "/api/files/"+id, map[string]string{userHeader: userA, "If-None-Match": etag})
	if r.code != 304 || len(r.body) != 0 {
		t.Fatalf("304: %d len=%d", r.code, len(r.body))
	}
	if r = e.get("GET", "/api/files/"+id, map[string]string{"If-None-Match": etag}); r.code != 401 {
		t.Fatalf("304 tidak boleh melewati pemeriksaan akses: %d", r.code)
	}

	// Range (video/gambar besar) dan HEAD.
	r = e.get("GET", "/api/files/"+id, map[string]string{userHeader: userA, "Range": "bytes=2-9"})
	if r.code != 206 || !bytes.Equal(r.body, pngBytes[2:10]) || r.hdr.Get("Content-Range") != "bytes 2-9/"+strconv.Itoa(len(pngBytes)) {
		t.Fatalf("range: %d %q %q", r.code, r.body, r.hdr.Get("Content-Range"))
	}
	r = e.get("HEAD", "/api/files/"+id, asUser(userA))
	if r.code != 200 || len(r.body) != 0 || r.hdr.Get("Content-Length") != strconv.Itoa(len(pngBytes)) {
		t.Fatalf("HEAD: %d len=%d cl=%s", r.code, len(r.body), r.hdr.Get("Content-Length"))
	}
	// ?download=1 memaksa unduhan walau jenisnya aman.
	r = e.get("GET", "/api/files/"+id+"?download=1", asUser(userA))
	if !strings.HasPrefix(r.hdr.Get("Content-Disposition"), "attachment") {
		t.Fatalf("download: %q", r.hdr.Get("Content-Disposition"))
	}
}

func TestServeAccessFollowsViewRule(t *testing.T) {
	e := newServeEnv(t)
	id, rid := e.attachedFile(userA, "rahasia", pngBytes, "a.png")
	const ghost = "99999999-9999-4999-8999-999999999999"

	// Anonim tanpa token = 401 (bukan 404): klien tahu harus login.
	if r := e.get("GET", "/api/files/"+id, nil); r.code != 401 {
		t.Fatalf("anonim: %d", r.code)
	}
	// Rule view terbuka bagi yang login: pengguna lain boleh.
	if r := e.get("GET", "/api/files/"+id, asUser(userB)); r.code != 200 {
		t.Fatalf("rule terbuka: %d", r.code)
	}
	// Rule menyempit ke data record: berkas dari record yang tidak lolos tidak terlihat, dan jawabannya
	// persis sama dengan berkas yang tidak ada.
	e.setRule("products", "view", `title = "terbuka"`)
	denied, missing := e.get("GET", "/api/files/"+id, asUser(userB)), e.get("GET", "/api/files/"+ghost, asUser(userB))
	if denied.code != 404 || missing.code != 404 || !bytes.Equal(denied.body, missing.body) {
		t.Fatalf("ditolak rule %d %s | tidak ada %d %s", denied.code, denied.body, missing.code, missing.body)
	}
	if r := e.get("GET", "/api/files/"+id, asSuper()); r.code != 200 {
		t.Fatalf("superuser: %d", r.code)
	}
	// Mengubah record sehingga lolos rule langsung berlaku (rule dinilai setiap request).
	if _, err := e.pool.Exec(context.Background(), `UPDATE products SET title = 'terbuka' WHERE id = $1`, rid); err != nil {
		t.Fatal(err)
	}
	if r := e.get("GET", "/api/files/"+id, asUser(userB)); r.code != 200 {
		t.Fatalf("setelah record lolos rule: %d", r.code)
	}
	// Rule kosong = hanya superuser; pengguna (termasuk pengunggah) tidak.
	e.setRule("products", "view", "")
	if r := e.get("GET", "/api/files/"+id, asUser(userA)); r.code != 404 {
		t.Fatalf("rule kosong: %d", r.code)
	}
	// Bukan UUID.
	if r := e.get("GET", "/api/files/foto.png", asUser(userA)); r.code != 404 {
		t.Fatalf("bukan uuid: %d", r.code)
	}
}

func TestServeHiddenFieldNeverServed(t *testing.T) {
	e := newServeEnv(t)
	id, _ := e.attachedFile(userA, "x", pngBytes, "a.png")
	if code, out := e.do("PATCH", "/api/admin/collections/products/fields/foto", map[string]any{"name": "foto", "type": "file", "hidden": true}); code != 200 {
		t.Fatalf("hidden: %d %v", code, out)
	}
	if r := e.get("GET", "/api/files/"+id, asUser(userA)); r.code != 404 {
		t.Fatalf("field hidden: %d", r.code)
	}
	if r := e.get("GET", "/api/files/"+id, asSuper()); r.code != 200 {
		t.Fatalf("superuser: %d", r.code)
	}
}

func TestServePendingFileOnlyForUploader(t *testing.T) {
	e := newServeEnv(t)
	id := e.uploadAs(asUser(userA))
	if r := e.get("GET", "/api/files/"+id, asUser(userA)); r.code != 200 {
		t.Fatalf("pengunggah: %d", r.code)
	}
	if r := e.get("GET", "/api/files/"+id, asUser(userB)); r.code != 404 {
		t.Fatalf("pengguna lain: %d", r.code)
	}
	if r := e.get("GET", "/api/files/"+id, nil); r.code != 401 {
		t.Fatalf("anonim: %d", r.code)
	}
	if r := e.get("GET", "/api/files/"+id, asSuper()); r.code != 200 {
		t.Fatalf("superuser: %d", r.code)
	}
	// Berkas pending tidak pernah publik, walau barisnya bertanda public.
	if _, err := e.pool.Exec(context.Background(), `UPDATE _files SET is_public = true WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if r := e.get("GET", "/api/files/"+id, nil); r.code != 401 {
		t.Fatalf("pending publik: %d", r.code)
	}
}

func TestServeReleasedFileIsGone(t *testing.T) {
	e := newServeEnv(t)
	id, rid := e.attachedFile(userA, "x", pngBytes, "a.png")
	tok := e.signedURL(id, asUser(userA))
	if code, out := e.as(userA, "DELETE", "/api/collections/products/records/"+rid, nil); code != 204 {
		t.Fatalf("hapus record: %d %v", code, out)
	}
	// Berkas pending_delete tidak bisa diakses lagi, juga lewat token yang masih berlaku dan oleh superuser.
	for name, r := range map[string]resp{
		"header":    e.get("GET", "/api/files/"+id, asUser(userA)),
		"superuser": e.get("GET", "/api/files/"+id, asSuper()),
		"token":     e.get("GET", tok, nil),
	} {
		if r.code != 404 {
			t.Errorf("%s: %d", name, r.code)
		}
	}
}

// signedURL meminta URL bertanda tangan dan mengembalikan path+query-nya (tanpa host).
func (e *filesEnv) signedURL(id string, hdr map[string]string) string {
	e.t.Helper()
	r := e.get("GET", "/api/files/"+id+"/url", hdr)
	if r.code != 200 {
		e.t.Fatalf("minta url: %d %s", r.code, r.body)
	}
	var out map[string]any
	if err := json.Unmarshal(r.body, &out); err != nil {
		e.t.Fatal(err)
	}
	u, _ := out["url"].(string)
	if !strings.HasPrefix(u, e.srv.URL+"/api/files/"+id+"?token=") {
		e.t.Fatalf("bentuk url: %q", u)
	}
	return strings.TrimPrefix(u, e.srv.URL)
}

func TestSignedURLFlow(t *testing.T) {
	e := newServeEnv(t)
	signer, _ := files.NewSigner(bytes.Repeat([]byte("k"), 32))
	e.svc.Signer = signer
	e.svc.SignedTTL = 2 * time.Minute
	id, _ := e.attachedFile(userA, "x", pngBytes, "a.png")
	other, _ := e.attachedFile(userA, "y", pngBytes, "b.png")

	// Anonim tidak bisa meminta URL; pengguna yang lolos rule view bisa.
	if r := e.get("GET", "/api/files/"+id+"/url", nil); r.code != 401 {
		t.Fatalf("url anonim: %d", r.code)
	}
	r := e.get("GET", "/api/files/"+id+"/url", asUser(userA))
	if r.code != 200 || r.hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("url: %d %q", r.code, r.hdr.Get("Cache-Control"))
	}
	var out map[string]any
	if err := json.Unmarshal(r.body, &out); err != nil {
		t.Fatal(err)
	}
	if out["expiresIn"] != float64(120) || out["public"] != false || out["token"] == "" {
		t.Fatalf("isi: %v", out)
	}
	exp, err := time.Parse(time.RFC3339, out["expiresAt"].(string))
	if err != nil || time.Until(exp) < 100*time.Second || time.Until(exp) > 121*time.Second {
		t.Fatalf("expiresAt: %v %v", out["expiresAt"], err)
	}

	// Tanpa header auth, token cukup (untuk <img src> dan unduhan).
	url := e.signedURL(id, asUser(userA))
	got := e.get("GET", url, nil)
	if got.code != 200 || !bytes.Equal(got.body, pngBytes) || got.hdr.Get("Cache-Control") != "private, max-age=60" {
		t.Fatalf("pakai token: %d %q", got.code, got.hdr.Get("Cache-Control"))
	}
	tok := strings.SplitN(url, "token=", 2)[1]

	// Token terikat ke satu berkas.
	if r := e.get("GET", "/api/files/"+other+"?token="+tok, nil); r.code != 401 || errData(decode(r.body))["code"] != "invalid_token" {
		t.Fatalf("berkas lain: %d %s", r.code, r.body)
	}
	// Token rusak / dipalsukan.
	for _, bad := range []string{tok + "x", "abc", strings.Replace(tok, tok[:3], "999", 1)} {
		if r := e.get("GET", "/api/files/"+id+"?token="+bad, nil); r.code != 401 {
			t.Errorf("token palsu %q: %d", bad, r.code)
		}
	}
	// Kedaluwarsa dibedakan dari tidak valid.
	expired := signer.Sign(id, time.Now().Add(-time.Minute))
	if r := e.get("GET", "/api/files/"+id+"?token="+expired, nil); r.code != 401 || errData(decode(r.body))["code"] != "token_expired" {
		t.Fatalf("kedaluwarsa: %d %s", r.code, r.body)
	}
	// Token tidak bisa dipakai untuk meminta token baru (tidak bisa diperpanjang sendiri).
	if r := e.get("GET", "/api/files/"+id+"/url?token="+tok, nil); r.code != 401 {
		t.Fatalf("token meminta token: %d", r.code)
	}
	// Pengguna yang tidak lolos rule view tidak mendapat URL.
	e.setRule("products", "view", `title = "tidak ada"`)
	if r := e.get("GET", "/api/files/"+id+"/url", asUser(userB)); r.code != 404 {
		t.Fatalf("url tanpa akses: %d", r.code)
	}
	// Berkas yang tidak ada.
	if r := e.get("GET", "/api/files/99999999-9999-4999-8999-999999999999/url", asUser(userA)); r.code != 404 {
		t.Fatalf("url berkas tidak ada: %d", r.code)
	}
}

// Tanpa Signer eksplisit, kunci diturunkan dari secret JWT bersama: token dari satu server
// diterima server lain yang memakai database yang sama.
func TestSignedURLDerivedKeyIsShared(t *testing.T) {
	e := newServeEnv(t)
	id, _ := e.attachedFile(userA, "x", pngBytes, "a.png")
	url := e.signedURL(id, asUser(userA))
	peer := e.peer()
	peer.api.Files = e.svc
	if r := peerGet(peer, url); r != 200 {
		t.Fatalf("server lain: %d", r)
	}
}

func peerGet(p *testEnv, path string) int {
	resp, err := http.Get(p.srv.URL + path)
	if err != nil {
		p.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestServePublicFile(t *testing.T) {
	e := newServeEnv(t)
	id, _ := e.attachedFile(userA, "x", pngBytes, "a.png")
	e.setRule("products", "view", "")
	if r := e.get("GET", "/api/files/"+id, nil); r.code != 401 {
		t.Fatalf("privat: %d", r.code)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE _files SET is_public = true WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	r := e.get("GET", "/api/files/"+id, nil)
	if r.code != 200 || !bytes.Equal(r.body, pngBytes) || r.hdr.Get("Cache-Control") != "public, max-age=3600" {
		t.Fatalf("publik: %d %q", r.code, r.hdr.Get("Cache-Control"))
	}
	// Berkas publik tidak butuh token: URL-nya langsung, tanpa kedaluwarsa.
	u := e.get("GET", "/api/files/"+id+"/url", nil)
	var out map[string]any
	_ = json.Unmarshal(u.body, &out)
	if u.code != 200 || out["public"] != true || out["url"] != e.srv.URL+"/api/files/"+id || out["expiresAt"] != nil {
		t.Fatalf("url publik: %d %v", u.code, out)
	}
	// Publik tidak berlaku setelah berkas dilepas.
	if _, err := e.pool.Exec(context.Background(), `UPDATE _files SET status = 'pending_delete', delete_requested_at = now() WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if r := e.get("GET", "/api/files/"+id, nil); r.code != 404 {
		t.Fatalf("publik tapi dilepas: %d", r.code)
	}
}

// Berkas aktif (HTML, SVG, jenis tak dikenal) selalu diunduh, tidak ditampilkan browser.
func TestServeDangerousTypesAreDownloads(t *testing.T) {
	e := newServeEnv(t)
	// Field tanpa whitelist supaya HTML/SVG bisa diunggah.
	e.addCollection("docs", map[string]any{"name": "berkas", "type": "file"}, `@request.auth.id != ""`)
	e.setRule("docs", "view", `@request.auth.id != ""`)
	cases := []struct {
		name    string
		content []byte
		mime    string
		inline  bool
	}{
		{"x.html", htmlBytes, "text/html", false},
		{"x.svg", svgBytes, "image/svg+xml", false},
		{"x.png", pngBytes, "image/png", true},
		{"x.gif", gifBytes, "image/gif", true},
		{"x.bin", append([]byte{0, 1, 2, 3}, bytes.Repeat([]byte{9}, 64)...), "application/octet-stream", false},
	}
	for _, tc := range cases {
		code, _, out := e.post(upload{query: "collection=docs&field=berkas", filename: tc.name, content: tc.content}, asUser(userA))
		if code != 200 {
			t.Fatalf("%s upload: %d %v", tc.name, code, out)
		}
		id := out["id"].(string)
		if code, rec := e.as(userA, "POST", "/api/collections/docs/records", map[string]any{"berkas": id}); code != 200 {
			t.Fatalf("%s record: %d %v", tc.name, code, rec)
		}
		r := e.get("GET", "/api/files/"+id, asUser(userA))
		d := r.hdr.Get("Content-Disposition")
		if r.code != 200 || r.hdr.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(r.hdr.Get("Content-Type"), tc.mime) {
			t.Errorf("%s: %d ct=%q", tc.name, r.code, r.hdr.Get("Content-Type"))
		}
		if tc.inline != strings.HasPrefix(d, "inline") || (!tc.inline && !strings.HasPrefix(d, "attachment")) {
			t.Errorf("%s: Content-Disposition = %q", tc.name, d)
		}
	}
}

func TestServeNonASCIIFilename(t *testing.T) {
	e := newServeEnv(t)
	id, _ := e.attachedFile(userA, "x", pngBytes, "Fóto ünik “1”.png")
	d := e.get("GET", "/api/files/"+id+"?download=1", asUser(userA)).hdr.Get("Content-Disposition")
	if !strings.HasPrefix(d, "attachment") || !strings.Contains(d, "filename*=utf-8''F%C3%B3to") || strings.ContainsAny(d, "\r\n") {
		t.Fatalf("Content-Disposition = %q", d)
	}
}

func TestServeFromPostgresDriver(t *testing.T) {
	e := newServeEnv(t)
	pg, _ := e.mgr.For(storage.DriverPostgres)
	mgr, err := storage.NewManager(storage.DriverPostgres, pg)
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Storage = mgr
	content := append(append([]byte{}, pngBytes...), bytes.Repeat([]byte{7}, 2*storage.ChunkSize+5)...)
	id, _ := e.attachedFile(userA, "x", content, "besar.png")
	r := e.get("GET", "/api/files/"+id, asUser(userA))
	if r.code != 200 || !bytes.Equal(r.body, content) {
		t.Fatalf("postgres: %d len=%d", r.code, len(r.body))
	}
	// Range melintasi batas potongan.
	from, to := storage.ChunkSize-3, storage.ChunkSize+10
	r = e.get("GET", "/api/files/"+id, map[string]string{userHeader: userA, "Range": "bytes=" + strconv.Itoa(from) + "-" + strconv.Itoa(to)})
	if r.code != 206 || !bytes.Equal(r.body, content[from:to+1]) {
		t.Fatalf("range postgres: %d len=%d", r.code, len(r.body))
	}
}

// Metadata ada tetapi isi di disk hilang: 404 dan tidak mengalir apa pun.
func TestServeMissingContent(t *testing.T) {
	e := newServeEnv(t)
	id, _ := e.attachedFile(userA, "x", pngBytes, "a.png")
	for _, p := range e.rootFiles() {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	if r := e.get("GET", "/api/files/"+id, asUser(userA)); r.code != 404 {
		t.Fatalf("isi hilang: %d %s", r.code, r.body)
	}
}

// presignStub meniru driver S3: isi ada di disk (untuk Put), tetapi pembacaan diserahkan ke URL bertanda tangan.
type presignStub struct {
	storage.Driver
	last storage.PresignOptions
	obj  storage.Object
}

func (p *presignStub) Name() string { return storage.DriverS3 }
func (p *presignStub) PresignGet(_ context.Context, obj storage.Object, o storage.PresignOptions) (string, error) {
	p.last, p.obj = o, obj
	return "https://bucket.example.test/" + obj.Key + "?X-Amz-Signature=abc", nil
}

func TestServeRedirectsToPresignedS3URL(t *testing.T) {
	e := newServeEnv(t)
	stub := &presignStub{Driver: mustLocal(t, e.root)}
	mgr, err := storage.NewManager(storage.DriverS3, stub)
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Storage = mgr
	e.addCollection("docs", map[string]any{"name": "berkas", "type": "file"}, `@request.auth.id != ""`)
	e.setRule("docs", "view", `@request.auth.id != ""`)
	code, _, out := e.post(upload{query: "collection=docs&field=berkas", filename: "Laporan.html", content: htmlBytes}, asUser(userA))
	if code != 200 {
		t.Fatalf("upload: %d %v", code, out)
	}
	id := out["id"].(string)
	if code, rec := e.as(userA, "POST", "/api/collections/docs/records", map[string]any{"berkas": id}); code != 200 {
		t.Fatalf("record: %d %v", code, rec)
	}

	r := e.get("GET", "/api/files/"+id, asUser(userA))
	if r.code != http.StatusFound || !strings.HasPrefix(r.hdr.Get("Location"), "https://bucket.example.test/") || r.hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("pengalihan: %d %q %q", r.code, r.hdr.Get("Location"), r.hdr.Get("Cache-Control"))
	}
	o := stub.last
	if o.TTL != time.Minute || o.Filename != "Laporan.html" || !o.Attachment || o.ContentType != "text/html" {
		t.Fatalf("opsi presign: %+v", o)
	}
	if stub.obj.ID != id || stub.obj.Key == "" {
		t.Fatalf("objek: %+v", stub.obj)
	}
	// Akses tetap dinilai server sebelum URL dibuat: tanpa login atau tanpa akses, tidak ada pengalihan.
	if r := e.get("GET", "/api/files/"+id, nil); r.code != 401 || r.hdr.Get("Location") != "" {
		t.Fatalf("anonim: %d", r.code)
	}
	e.setRule("docs", "view", "")
	if r := e.get("GET", "/api/files/"+id, asUser(userB)); r.code != 404 || r.hdr.Get("Location") != "" {
		t.Fatalf("tanpa akses: %d", r.code)
	}
	// Token bertanda tangan juga berujung pada pengalihan.
	if r := e.get("GET", e.signedURL(id, asSuper()), nil); r.code != http.StatusFound {
		t.Fatalf("token: %d", r.code)
	}
}

func TestServeFilesNotConfiguredAndMethods(t *testing.T) {
	e := newEnv(t)
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/files/99999999-9999-4999-8999-999999999999", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 503 {
		t.Fatalf("tanpa layanan berkas: %d", resp.StatusCode)
	}
	fe := newServeEnv(t)
	req, _ = http.NewRequest("PUT", fe.srv.URL+"/api/files/99999999-9999-4999-8999-999999999999", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 405 || resp.Header.Get("Allow") != "GET, HEAD, DELETE" {
		t.Fatalf("method: %d %q", resp.StatusCode, resp.Header.Get("Allow"))
	}
}

func decode(b []byte) map[string]any {
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func mustLocal(t *testing.T, root string) storage.Driver {
	t.Helper()
	d, err := storage.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
