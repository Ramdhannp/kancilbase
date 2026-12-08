package storage

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newTestS3(t *testing.T, f *fakeS3, mod func(*S3Config)) *S3 {
	t.Helper()
	cfg := S3Config{
		Endpoint:  f.srv.URL,
		Region:    "us-east-1",
		Bucket:    f.bucket,
		Prefix:    "uploads/",
		PathStyle: true,
		AccessKey: "AKIATEST",
		SecretKey: "rahasia",
		PartSize:  5 << 20,
		Transport: f.srv.Client().Transport,
	}
	if mod != nil {
		mod(&cfg)
	}
	d, err := NewS3(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestS3Driver(t *testing.T) {
	f := newFakeS3("media")
	defer f.close()
	d := newTestS3(t, f, nil)
	counter := 0
	runConformance(t, target{
		name: DriverS3,
		d:    d,
		newObj: func(t *testing.T) Object {
			counter++
			return Object{Key: "ab/obj" + string(rune('a'+counter%26)) + string(rune('a'+counter/26)) + ".bin"}
		},
		// 11 MiB dengan bagian 5 MiB: tiga bagian multipart (5 + 5 + 1).
		bigSize:  11 << 20,
		leftover: func(t *testing.T) int { return f.count() },
	})

	ctx := context.Background()

	t.Run("berkas besar memakai multipart dengan bagian terbatas", func(t *testing.T) {
		f.mu.Lock()
		f.parts, f.puts = nil, 0
		f.mu.Unlock()
		obj := Object{Key: "besar/multipart.bin"}
		data := randBytes(t, 11<<20)
		if _, err := d.Put(ctx, obj, bytes.NewReader(data), PutOptions{}); err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.parts) < 3 {
			t.Fatalf("bagian multipart: %v", f.parts)
		}
		for _, n := range f.parts {
			if n > 5<<20 {
				t.Fatalf("bagian %d byte melebihi PartSize", n)
			}
		}
		if f.puts != 0 {
			t.Fatalf("PUT tunggal tidak diharapkan: %d", f.puts)
		}
		if len(f.uploads) != 0 {
			t.Fatalf("multipart tidak selesai: %d", len(f.uploads))
		}
	})

	t.Run("berkas kecil satu PUT tunggal dengan content-type", func(t *testing.T) {
		f.mu.Lock()
		f.puts = 0
		f.mu.Unlock()
		obj := Object{Key: "kecil/satu.png"}
		if _, err := d.Put(ctx, obj, strings.NewReader("png"), PutOptions{ContentType: "image/png"}); err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.puts != 1 || f.types["uploads/kecil/satu.png"] != "image/png" {
			t.Fatalf("puts=%d type=%q", f.puts, f.types["uploads/kecil/satu.png"])
		}
	})

	t.Run("prefix diterapkan dan multipart batal bersih", func(t *testing.T) {
		for _, k := range f.keys() {
			if !strings.HasPrefix(k, "uploads/") {
				t.Errorf("objek tanpa prefix: %s", k)
			}
		}
		if n := f.openUploads(); n != 0 {
			t.Errorf("multipart menggantung: %d", n)
		}
	})

	t.Run("kredensial dikirim dan tidak bocor ke objek", func(t *testing.T) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.auth) == 0 || !strings.Contains(f.auth[0], "Credential=AKIATEST/") {
			t.Fatalf("authorization: %v", f.auth)
		}
		for _, a := range f.auth {
			if strings.Contains(a, "rahasia") {
				t.Fatal("secret key muncul di header")
			}
		}
	})

	t.Run("key berbahaya ditolak", func(t *testing.T) {
		for _, k := range []string{"", "../x", "/abs", "a//b"} {
			if _, err := d.Put(ctx, Object{Key: k}, strings.NewReader("x"), PutOptions{}); !errors.Is(err, ErrBadKey) {
				t.Errorf("put %q: %v", k, err)
			}
			if _, err := d.Open(ctx, Object{Key: k}); !errors.Is(err, ErrBadKey) {
				t.Errorf("open %q: %v", k, err)
			}
		}
	})

	t.Run("presign", func(t *testing.T) {
		obj := Object{Key: "ab/obj.png"}
		raw, err := d.PresignGet(ctx, obj, PresignOptions{TTL: 5 * time.Minute, Filename: "Foto Produk é.png", Attachment: true, ContentType: "image/png"})
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		if !strings.HasSuffix(u.Path, "/media/uploads/ab/obj.png") {
			t.Errorf("path: %s", u.Path)
		}
		if q.Get("X-Amz-Expires") != "300" || q.Get("X-Amz-Signature") == "" {
			t.Errorf("query: %v", q)
		}
		disp := q.Get("response-content-disposition")
		if !strings.HasPrefix(disp, "attachment;") || !strings.Contains(disp, "filename") {
			t.Errorf("disposition: %q", disp)
		}
		if q.Get("response-content-type") != "image/png" {
			t.Errorf("content-type: %q", q.Get("response-content-type"))
		}
		inline, err := d.PresignGet(ctx, obj, PresignOptions{TTL: time.Minute})
		if err != nil || strings.Contains(inline, "response-content-disposition") {
			t.Errorf("tanpa nama/lampiran tidak perlu disposition: %v %s", err, inline)
		}
		if _, err := d.PresignGet(ctx, obj, PresignOptions{}); err == nil {
			t.Error("TTL nol seharusnya ditolak")
		}
		var _ Presigner = d
	})
}

func TestS3Check(t *testing.T) {
	ctx := context.Background()
	f := newFakeS3("media")
	defer f.close()

	d := newTestS3(t, f, nil)
	if err := d.Check(ctx); err != nil {
		t.Fatalf("check normal: %v", err)
	}
	if f.count() != 0 {
		t.Fatalf("objek uji tertinggal: %v", f.keys())
	}

	bad := newTestS3(t, f, func(c *S3Config) { c.Bucket = "tidak-ada" })
	if err := bad.Check(ctx); err == nil || !strings.Contains(err.Error(), "tidak-ada") {
		t.Fatalf("bucket hilang: %v", err)
	}

	f.mu.Lock()
	f.denyPut = true
	f.mu.Unlock()
	if err := d.Check(ctx); err == nil || !strings.Contains(err.Error(), "menulis") {
		t.Fatalf("tanpa izin tulis: %v", err)
	}
}

func TestNewS3Validation(t *testing.T) {
	ok := S3Config{Endpoint: "https://s3.example.com", Bucket: "b", AccessKey: "a", SecretKey: "s"}
	cases := []struct {
		name string
		mod  func(*S3Config)
		want string
	}{
		{"endpoint kosong", func(c *S3Config) { c.Endpoint = "" }, "endpoint"},
		{"endpoint ber-path", func(c *S3Config) { c.Endpoint = "https://s3.example.com/bucket" }, "path"},
		{"skema aneh", func(c *S3Config) { c.Endpoint = "ftp://s3.example.com" }, "skema"},
		{"bucket kosong", func(c *S3Config) { c.Bucket = " " }, "bucket"},
		{"tanpa access key", func(c *S3Config) { c.AccessKey = "" }, "KANCIL_S3_ACCESS_KEY"},
		{"tanpa secret key", func(c *S3Config) { c.SecretKey = "" }, "KANCIL_S3_SECRET_KEY"},
		{"part terlalu kecil", func(c *S3Config) { c.PartSize = 1 << 20 }, "5 MiB"},
	}
	for _, c := range cases {
		cfg := ok
		c.mod(&cfg)
		if _, err := NewS3(cfg); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v (mengharapkan %q)", c.name, err, c.want)
		}
	}
	if _, err := NewS3(ok); err != nil {
		t.Fatalf("konfigurasi valid: %v", err)
	}
	// Tanpa skema dianggap HTTPS; host:port dengan http eksplisit tanpa TLS.
	for _, ep := range []string{"s3.example.com", "http://minio:9000", "https://minio:9000/"} {
		c := ok
		c.Endpoint = ep
		if _, err := NewS3(c); err != nil {
			t.Errorf("endpoint %q: %v", ep, err)
		}
	}
}

func TestS3CredentialsFromEnv(t *testing.T) {
	env := map[string]string{EnvS3AccessKey: "a", EnvS3SecretKey: "s"}
	a, s := S3CredentialsFromEnv(func(k string) string { return env[k] })
	if a != "a" || s != "s" {
		t.Fatalf("%q %q", a, s)
	}
}
