package storage

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// fakeS3 adalah S3 minimal (path-style) untuk menguji driver tanpa layanan eksternal:
// objek, multipart, Range, dan bucket. Tanda tangan tidak diverifikasi, hanya dicatat.
type fakeS3 struct {
	mu      sync.Mutex
	bucket  string
	objects map[string][]byte
	types   map[string]string
	uploads map[string]*fakeUpload
	// parts mencatat ukuran setiap bagian multipart yang diterima.
	parts []int
	// puts mencatat jumlah PUT objek tunggal.
	puts int
	auth []string
	// denyPut membuat PUT objek ditolak 403 (kredensial tanpa izin tulis).
	denyPut bool
	srv     *httptest.Server
}

type fakeUpload struct {
	key   string
	parts map[int][]byte
}

func newFakeS3(bucket string) *fakeS3 {
	f := &fakeS3{bucket: bucket, objects: map[string][]byte{}, types: map[string]string{}, uploads: map[string]*fakeUpload{}}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeS3) close() { f.srv.Close() }

func (f *fakeS3) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.objects)
}

func (f *fakeS3) openUploads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.uploads)
}

func (f *fakeS3) keys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for k := range f.objects {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func s3Error(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code><Message>%s</Message></Error>`, code, code)
}

func (f *fakeS3) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a := r.Header.Get("Authorization"); a != "" {
		f.auth = append(f.auth, a)
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	bucket, key, _ := strings.Cut(path, "/")
	if bucket != f.bucket {
		s3Error(w, 404, "NoSuchBucket")
		return
	}
	q := r.URL.Query()
	if key == "" {
		// HEAD bucket / GET ?location
		if r.Method == http.MethodHead || r.Method == http.MethodGet {
			w.WriteHeader(200)
			return
		}
		s3Error(w, 405, "MethodNotAllowed")
		return
	}
	switch {
	case r.Method == http.MethodPost && q.Has("uploads"):
		id := fmt.Sprintf("up%d", len(f.uploads)+1+len(f.parts))
		f.uploads[id] = &fakeUpload{key: key, parts: map[int][]byte{}}
		fmt.Fprintf(w, `<?xml version="1.0"?><InitiateMultipartUploadResult><Bucket>%s</Bucket><Key>%s</Key><UploadId>%s</UploadId></InitiateMultipartUploadResult>`, bucket, key, id)
	case r.Method == http.MethodPut && q.Has("uploadId"):
		u := f.uploads[q.Get("uploadId")]
		if u == nil {
			s3Error(w, 404, "NoSuchUpload")
			return
		}
		n, _ := strconv.Atoi(q.Get("partNumber"))
		b, _ := io.ReadAll(r.Body)
		u.parts[n] = b
		f.parts = append(f.parts, len(b))
		sum := md5.Sum(b)
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
	case r.Method == http.MethodPost && q.Has("uploadId"):
		u := f.uploads[q.Get("uploadId")]
		if u == nil {
			s3Error(w, 404, "NoSuchUpload")
			return
		}
		var req struct {
			Parts []struct {
				PartNumber int `xml:"PartNumber"`
			} `xml:"Part"`
		}
		body, _ := io.ReadAll(r.Body)
		if err := xml.Unmarshal(body, &req); err != nil {
			s3Error(w, 400, "MalformedXML")
			return
		}
		var all bytes.Buffer
		for _, p := range req.Parts {
			all.Write(u.parts[p.PartNumber])
		}
		f.objects[u.key] = all.Bytes()
		delete(f.uploads, q.Get("uploadId"))
		fmt.Fprintf(w, `<?xml version="1.0"?><CompleteMultipartUploadResult><Bucket>%s</Bucket><Key>%s</Key><ETag>"done"</ETag></CompleteMultipartUploadResult>`, bucket, key)
	case r.Method == http.MethodDelete && q.Has("uploadId"):
		delete(f.uploads, q.Get("uploadId"))
		w.WriteHeader(204)
	case r.Method == http.MethodPut:
		if f.denyPut {
			s3Error(w, 403, "AccessDenied")
			return
		}
		b, _ := io.ReadAll(r.Body)
		f.objects[key] = b
		f.types[key] = r.Header.Get("Content-Type")
		f.puts++
		sum := md5.Sum(b)
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		b, ok := f.objects[key]
		if !ok {
			s3Error(w, 404, "NoSuchKey")
			return
		}
		sum := md5.Sum(b)
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeContent(w, r, "", time.Unix(1700000000, 0), bytes.NewReader(b))
	case r.Method == http.MethodDelete:
		delete(f.objects, key)
		w.WriteHeader(204)
	default:
		s3Error(w, 405, "MethodNotAllowed")
	}
}
