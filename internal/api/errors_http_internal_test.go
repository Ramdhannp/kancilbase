package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRecoverJSON: panic di handler → 500 berformat baku dengan requestId, tanpa detail panic.
func TestRecoverJSON(t *testing.T) {
	var logs strings.Builder
	s := &Server{Logger: slog.New(slog.NewTextHandler(&logs, nil))}
	h := withRequestID(s.withRecover(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("rahasia-internal")
	})))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/x", nil))
	if rec.Code != 500 {
		t.Fatalf("status %d", rec.Code)
	}
	raw, _ := io.ReadAll(rec.Body)
	if strings.Contains(string(raw), "rahasia-internal") {
		t.Fatalf("detail panic bocor ke klien: %s", raw)
	}
	var body ErrorBody
	if err := json.Unmarshal(raw, &body); err != nil || body.Code != 500 {
		t.Fatalf("bukan error baku: %s", raw)
	}
	if body.Data["requestId"] != rec.Header().Get("X-Request-Id") {
		t.Errorf("requestId %v, header %q", body.Data["requestId"], rec.Header().Get("X-Request-Id"))
	}
	if !strings.Contains(logs.String(), "rahasia-internal") {
		t.Error("panic tidak dicatat di log server")
	}
}
