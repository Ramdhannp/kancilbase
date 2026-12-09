package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Benchmark overhead middleware log request: handler yang sama dijalankan tanpa dan dengan middleware.
// Penulisan ke database tidak termasuk (Sink kosong, worker menguras antrean di goroutine terpisah): yang diukur adalah
// biaya di jalur request (pembungkus respons, klasifikasi, pembacaan pelaku, penyusunan entri, enqueue).
//
//	go test ./internal/api -run '^$' -bench RequestLog -benchmem
func benchServer() (*Server, http.Handler, func()) {
	rl := &RequestLogger{QueueSize: 4096, Sink: func(context.Context, []reqEntry) error { return nil }}
	// Mode callback (IsSuperuser terpasang): pelaku dibaca tanpa database.
	s := &Server{RequestLog: rl, IsSuperuser: func(*http.Request) bool { return false }}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { rl.Run(ctx); close(done) }()
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"abc","judul":"halo"}`)
	})
	return s, withIdentityCache(inner), func() { cancel(); <-done }
}

func benchRun(b *testing.B, h http.Handler, method, path string) {
	b.Helper()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(method, path, strings.NewReader(`{"judul":"halo"}`))
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
}

func BenchmarkRequestLogBaselineWrite(b *testing.B) {
	_, inner, stop := benchServer()
	defer stop()
	benchRun(b, inner, "POST", "/api/collections/catatan/records")
}

// Request tulis yang dicatat.
func BenchmarkRequestLogWrite(b *testing.B) {
	s, inner, stop := benchServer()
	defer stop()
	benchRun(b, withIdentityCache(s.requestLog(inner)), "POST", "/api/collections/catatan/records")
}

// Request yang tidak dicatat (GET biasa): hanya pembungkus respons dan klasifikasi.
func BenchmarkRequestLogSkippedGET(b *testing.B) {
	s, inner, stop := benchServer()
	defer stop()
	benchRun(b, withIdentityCache(s.requestLog(inner)), "GET", "/api/collections/catatan/records")
}

func BenchmarkRequestLogBaselineGET(b *testing.B) {
	_, inner, stop := benchServer()
	defer stop()
	benchRun(b, inner, "GET", "/api/collections/catatan/records")
}
