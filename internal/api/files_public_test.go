package api_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// publicEnv: products.foto (privat) + collection "galeri" dengan field "gambar" bertanda public.
func newPublicEnv(t *testing.T) *filesEnv {
	t.Helper()
	e := newServeEnv(t)
	e.addCollection("galeri", map[string]any{"name": "gambar", "type": "file", "public": true}, `@request.auth.id != ""`)
	return e
}

func (e *filesEnv) uploadGaleri(who string, content []byte, filename string) (fileID string) {
	e.t.Helper()
	code, _, out := e.post(upload{query: "collection=galeri&field=gambar", filename: filename, content: content}, asUser(who))
	if code != 200 {
		e.t.Fatalf("upload galeri: %d %v", code, out)
	}
	return out["id"].(string)
}

func (e *filesEnv) attachGaleri(who, fileID string) string {
	e.t.Helper()
	code, rec := e.as(who, "POST", "/api/collections/galeri/records", map[string]any{"gambar": fileID})
	if code != 200 {
		e.t.Fatalf("buat record galeri: %d %v", code, rec)
	}
	return rec["id"].(string)
}

func (e *filesEnv) isPublic(id string) bool {
	e.t.Helper()
	var p bool
	if err := e.pool.QueryRow(context.Background(), `SELECT is_public FROM _files WHERE id = $1`, id).Scan(&p); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func TestPublicFieldUploadsArePublic(t *testing.T) {
	e := newPublicEnv(t)
	pub := e.uploadGaleri(userA, pngBytes, "a.png")
	priv := e.uploadAs(asUser(userA)) // products.foto: privat
	if !e.isPublic(pub) || e.isPublic(priv) {
		t.Fatalf("is_public: publik=%v privat=%v", e.isPublic(pub), e.isPublic(priv))
	}
	// Respons upload memuat bendera, supaya klien tahu berkasnya publik.
	_, _, out := e.post(upload{query: "collection=galeri&field=gambar", content: pngBytes}, asUser(userA))
	if out["public"] != true {
		t.Fatalf("respons upload: %v", out)
	}
}

// Akses anonim: berkas publik yang sudah attached boleh tanpa token (dengan ETag, Cache-Control publik,
// 304); berkas privat tetap 401 dan tidak boleh di-cache bersama. Berkas publik yang belum dipasang
// (pending) tetap tertutup.
func TestPublicFileAnonymousAccess(t *testing.T) {
	e := newPublicEnv(t)
	id := e.uploadGaleri(userA, pngBytes, "Logo.png")

	if r := e.get("GET", "/api/files/"+id, nil); r.code != 401 {
		t.Fatalf("publik tapi pending, anonim: %d", r.code)
	}
	e.attachGaleri(userA, id)

	r := e.get("GET", "/api/files/"+id, nil)
	if r.code != 200 || !bytes.Equal(r.body, pngBytes) {
		t.Fatalf("anonim publik: %d len=%d", r.code, len(r.body))
	}
	if cc := r.hdr.Get("Cache-Control"); !strings.HasPrefix(cc, "public, max-age=") {
		t.Errorf("Cache-Control = %q", cc)
	}
	etag := r.hdr.Get("ETag")
	if len(etag) != 66 {
		t.Fatalf("ETag = %q", etag)
	}
	for k, v := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Content-Type":           "image/png",
		"Accept-Ranges":          "bytes",
	} {
		if r.hdr.Get(k) != v {
			t.Errorf("%s = %q, mau %q", k, r.hdr.Get(k), v)
		}
	}
	if !strings.Contains(r.hdr.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("CSP = %q", r.hdr.Get("Content-Security-Policy"))
	}
	if r.hdr.Get("Referrer-Policy") == "" {
		t.Error("Referrer-Policy kosong")
	}

	// Validasi ulang tanpa token: 304 tanpa body, ETag tetap; ETag lain = 200.
	r = e.get("GET", "/api/files/"+id, map[string]string{"If-None-Match": etag})
	if r.code != 304 || len(r.body) != 0 || r.hdr.Get("ETag") != etag {
		t.Fatalf("304: %d len=%d etag=%q", r.code, len(r.body), r.hdr.Get("ETag"))
	}
	if r = e.get("GET", "/api/files/"+id, map[string]string{"If-None-Match": `"lain"`}); r.code != 200 {
		t.Fatalf("ETag beda: %d", r.code)
	}
	// Range dan HEAD tanpa token juga jalan.
	if r = e.get("GET", "/api/files/"+id, map[string]string{"Range": "bytes=0-3"}); r.code != 206 || !bytes.Equal(r.body, pngBytes[:4]) {
		t.Fatalf("range: %d %q", r.code, r.body)
	}
	if r = e.get("HEAD", "/api/files/"+id, nil); r.code != 200 || len(r.body) != 0 {
		t.Fatalf("HEAD: %d", r.code)
	}
	// /url mengembalikan URL polos tanpa token untuk berkas publik.
	if r = e.get("GET", "/api/files/"+id+"/url", nil); r.code != 200 || strings.Contains(string(r.body), "token=") || !strings.Contains(string(r.body), `"public":true`) {
		t.Fatalf("url publik: %d %s", r.code, r.body)
	}

	// Berkas privat: anonim 401, pengguna login mendapat Cache-Control private (tidak pernah public).
	priv, _ := e.attachedFile(userA, "x", pngBytes, "p.png")
	if r = e.get("GET", "/api/files/"+priv, nil); r.code != 401 {
		t.Fatalf("privat anonim: %d", r.code)
	}
	r = e.get("GET", "/api/files/"+priv, asUser(userA))
	if r.code != 200 || !strings.HasPrefix(r.hdr.Get("Cache-Control"), "private") || strings.Contains(r.hdr.Get("Cache-Control"), "public") {
		t.Fatalf("privat login: %d Cache-Control=%q", r.code, r.hdr.Get("Cache-Control"))
	}
	// Token palsu pada berkas privat tidak membuka akses.
	if r = e.get("GET", "/api/files/"+priv+"?token=palsu", nil); r.code != 401 {
		t.Fatalf("token palsu: %d", r.code)
	}

	// Berkas publik yang sudah dilepas dari record (pending_delete) tidak lagi bisa diakses siapa pun.
	e.wantState(id, "attached")
	if _, err := e.pool.Exec(context.Background(), `UPDATE _files SET status = 'pending_delete', delete_requested_at = now() WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if r = e.get("GET", "/api/files/"+id, nil); r.code != 404 {
		t.Fatalf("publik tapi dihapus: %d", r.code)
	}
}

// SVG/HTML tetap dipaksa diunduh walau publik, dengan CSP sandbox dan nosniff.
func TestPublicFileActiveContentStillDownloads(t *testing.T) {
	e := newPublicEnv(t)
	id := e.uploadGaleri(userA, svgBytes, "x.svg")
	e.attachGaleri(userA, id)
	r := e.get("GET", "/api/files/"+id, nil)
	if r.code != 200 {
		t.Fatalf("svg publik: %d", r.code)
	}
	if d := r.hdr.Get("Content-Disposition"); !strings.HasPrefix(d, "attachment") {
		t.Errorf("Content-Disposition = %q, SVG publik harus attachment", d)
	}
	if r.hdr.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(r.hdr.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("header keamanan: %v", r.hdr)
	}

	html := []byte("<!doctype html><html><body><script>alert(1)</script></body></html>")
	hid := e.uploadGaleri(userA, html, "x.html")
	e.attachGaleri(userA, hid)
	r = e.get("GET", "/api/files/"+hid, nil)
	if r.code != 200 || !strings.HasPrefix(r.hdr.Get("Content-Disposition"), "attachment") {
		t.Fatalf("html publik: %d %q", r.code, r.hdr.Get("Content-Disposition"))
	}
}

// Mengubah opsi public di field memperbarui berkas yang sudah ada (pending maupun attached) di
// transaksi yang sama, dua arah; berkas field lain tidak tersentuh.
func TestChangingPublicOptionUpdatesExistingFiles(t *testing.T) {
	e := newServeEnv(t)
	attached, _ := e.attachedFile(userA, "x", pngBytes, "a.png")
	pending := e.uploadAs(asUser(userA))
	e.addCollection("galeri", map[string]any{"name": "gambar", "type": "file"}, `@request.auth.id != ""`)
	other := e.uploadGaleri(userA, pngBytes, "o.png")
	if e.isPublic(attached) || e.isPublic(pending) || e.isPublic(other) {
		t.Fatal("semua awalnya privat")
	}
	if r := e.get("GET", "/api/files/"+attached, nil); r.code != 401 {
		t.Fatalf("privat anonim: %d", r.code)
	}

	// dryRun tidak mengubah apa pun.
	patch := func(public bool, dry bool) {
		t.Helper()
		path := "/api/admin/collections/products/fields/foto"
		if dry {
			path += "?dryRun=true"
		}
		code, out := e.do("PATCH", path, map[string]any{"name": "foto", "type": "file", "mimeTypes": []string{"image/*"}, "public": public})
		if code != 200 {
			t.Fatalf("PATCH public=%v: %d %v", public, code, out)
		}
	}
	patch(true, true)
	if e.isPublic(attached) {
		t.Fatal("dryRun mengubah berkas")
	}

	patch(true, false)
	if !e.isPublic(attached) || !e.isPublic(pending) || e.isPublic(other) {
		t.Fatalf("setelah public=true: attached=%v pending=%v other=%v", e.isPublic(attached), e.isPublic(pending), e.isPublic(other))
	}
	if r := e.get("GET", "/api/files/"+attached, nil); r.code != 200 {
		t.Fatalf("anonim setelah dipublikkan: %d", r.code)
	}

	// Metadata field menyimpan opsinya, lalu berkas baru yang diunggah ikut publik.
	if c, err := e.testEnv.svc.Get(context.Background(), "products"); err != nil {
		t.Fatal(err)
	} else if f, _ := c.Field("foto"); !f.Public {
		t.Fatalf("field tidak menyimpan public: %+v", f)
	}
	if up := e.uploadAs(asUser(userA)); !e.isPublic(up) {
		t.Fatal("upload baru ke field public harus publik")
	}

	patch(false, false)
	if e.isPublic(attached) || e.isPublic(pending) {
		t.Fatalf("setelah public=false: attached=%v pending=%v", e.isPublic(attached), e.isPublic(pending))
	}
	if r := e.get("GET", "/api/files/"+attached, nil); r.code != 401 {
		t.Fatalf("anonim setelah ditutup: %d", r.code)
	}
}

// public hanya bermakna untuk field file: tipe lain membuangnya, dan JSON field memuatnya.
func TestPublicOptionOnlyForFileFields(t *testing.T) {
	e := newServeEnv(t)
	code, out := e.do("POST", "/api/admin/collections/products/fields", map[string]any{"name": "catatan", "type": "text", "public": true})
	if code != 201 {
		t.Fatalf("tambah field: %d %v", code, out)
	}
	c, err := e.testEnv.svc.Get(context.Background(), "products")
	if err != nil {
		t.Fatal(err)
	}
	if f, _ := c.Field("catatan"); f.Public {
		t.Fatal("field non-file tidak boleh menyimpan public")
	}
}
