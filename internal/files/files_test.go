package files

import (
	"strings"
	"testing"
	"unicode/utf8"
)

var (
	pngHead  = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00")
	jpegHead = []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00")
	gifHead  = []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00")
	pdfHead  = []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n")
	svgHead  = []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect/></svg>`)
	htmlHead = []byte("<!DOCTYPE html><html><head><title>x</title></head><body>hi</body></html>")
	zipHead  = []byte("PK\x03\x04\x14\x00\x00\x00\x08\x00")
)

func TestDetectMime(t *testing.T) {
	cases := []struct {
		name string
		head []byte
		want string
		ext  string
	}{
		{"png", pngHead, "image/png", ".png"},
		{"jpeg", jpegHead, "image/jpeg", ".jpg"},
		{"gif", gifHead, "image/gif", ".gif"},
		{"pdf", pdfHead, "application/pdf", ".pdf"},
		{"svg", svgHead, "image/svg+xml", ".svg"},
		{"html", htmlHead, "text/html", ".html"},
		{"zip", zipHead, "application/zip", ".zip"},
		{"teks biasa tanpa parameter charset", []byte("halo dunia, ini teks biasa"), "text/plain", ".txt"},
		{"biner acak", []byte{0x00, 0x01, 0x02, 0xfe, 0xfd, 0x80}, "application/octet-stream", ""},
	}
	for _, c := range cases {
		if got := DetectMime(c.head); got != c.want {
			t.Errorf("%s: %q, seharusnya %q", c.name, got, c.want)
		}
		if got := extensionFor(c.head); got != c.ext {
			t.Errorf("%s: ekstensi %q, seharusnya %q", c.name, got, c.ext)
		}
	}
}

func TestMimeAllowed(t *testing.T) {
	cases := []struct {
		allowed  []string
		detected string
		want     bool
	}{
		{nil, "application/x-anything", true},
		{[]string{}, "image/png", true},
		{[]string{"image/png"}, "image/png", true},
		{[]string{"image/png"}, "image/jpeg", false},
		{[]string{"IMAGE/PNG"}, "image/png", true},
		{[]string{" image/png "}, "image/png", true},
		{[]string{"image/*"}, "image/webp", true},
		{[]string{"image/*"}, "application/pdf", false},
		{[]string{"image/*", "application/pdf"}, "application/pdf", true},
		{[]string{"*/*"}, "video/mp4", true},
		{[]string{"image/svg+xml"}, "image/svg+xml", true},
		// Tidak mengikuti hierarki jenis: text/plain bukan berarti HTML atau SVG boleh.
		{[]string{"text/plain"}, "text/html", false},
		{[]string{"text/plain"}, "image/svg+xml", false},
		{[]string{"application/zip"}, "application/vnd.openxmlformats-officedocument.wordprocessingml.document", false},
		// Wildcard hanya untuk tipe yang sama; "imagex/*" bukan "image/*".
		{[]string{"imagex/*"}, "image/png", false},
		{[]string{"image/"}, "image/png", false},
	}
	for _, c := range cases {
		if got := MimeAllowed(c.allowed, c.detected); got != c.want {
			t.Errorf("MimeAllowed(%v, %q) = %v, seharusnya %v", c.allowed, c.detected, got, c.want)
		}
	}
}

func TestSanitizeName(t *testing.T) {
	long := strings.Repeat("a", 300)
	runes := strings.Repeat("é", 200) // 2 byte per rune
	cases := []struct{ in, want string }{
		{"foto.jpg", "foto.jpg"},
		{"Laporan Bulanan 2026.pdf", "Laporan Bulanan 2026.pdf"},
		{"../../etc/passwd", "passwd"},
		{`C:\Users\rani\foto.png`, "foto.png"},
		{"a/b/c.txt", "c.txt"},
		{"nama\x00bahaya.png", "namabahaya.png"},
		{"baris\nbaru\r.png", "barisbaru.png"},
		{"  spasi.png  ", "spasi.png"},
		{"...", "berkas"},
		{"", "berkas"},
		{"/", "berkas"},
		{"\x01\x02", "berkas"},
		{"kopi-é-日本語.png", "kopi-é-日本語.png"},
		{".htaccess", "htaccess"},
	}
	for _, c := range cases {
		if got := SanitizeName(c.in); got != c.want {
			t.Errorf("SanitizeName(%q) = %q, seharusnya %q", c.in, got, c.want)
		}
	}
	got := SanitizeName(long + ".jpeg")
	if len(got) != MaxNameLen || !strings.HasSuffix(got, ".jpeg") {
		t.Errorf("nama panjang: %d byte, akhiran %q", len(got), got[len(got)-6:])
	}
	got = SanitizeName(runes + ".png")
	if len(got) > MaxNameLen || !utf8.ValidString(got) || !strings.HasSuffix(got, ".png") {
		t.Errorf("nama multibyte terpotong: %d byte, valid=%v", len(got), utf8.ValidString(got))
	}
	// Tanpa ekstensi pun dipotong di batas rune.
	got = SanitizeName(runes)
	if len(got) > MaxNameLen || !utf8.ValidString(got) {
		t.Errorf("nama tanpa ekstensi: %d byte, valid=%v", len(got), utf8.ValidString(got))
	}
}

func TestStoredNameAndKey(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		n, err := newStoredName(".png")
		if err != nil {
			t.Fatal(err)
		}
		if len(n) != 32+4 || !strings.HasSuffix(n, ".png") || seen[n] {
			t.Fatalf("nama tersimpan tidak valid atau kembar: %q", n)
		}
		seen[n] = true
		if k := keyFor(n); k != n[:2]+"/"+n {
			t.Fatalf("key: %q", k)
		}
	}
}
