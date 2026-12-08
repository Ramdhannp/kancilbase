package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime/debug"
	"strings"
)

// probeMethods: method yang dicoba untuk menyusun header Allow saat sebuah path ada tetapi
// method-nya tidak didaftarkan.
var probeMethods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

// allowedMethods mengembalikan method yang punya route untuk path r di mux. Pola di skip
// (mis. catch-all "/") tidak dihitung sebagai route.
func allowedMethods(mux *http.ServeMux, r *http.Request, skip ...string) []string {
	var allow []string
	for _, m := range probeMethods {
		probe := httptest.NewRequest(m, r.URL.String(), nil)
		probe.Host = r.Host
		_, pattern := mux.Handler(probe)
		if pattern == "" || contains(skip, pattern) {
			continue
		}
		allow = append(allow, m)
	}
	return allow
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// writeMethodNotAllowed: 405 berformat baku + header Allow.
func writeMethodNotAllowed(w http.ResponseWriter, r *http.Request, allow []string) {
	w.Header().Set("Allow", strings.Join(allow, ", "))
	writeError(w, http.StatusMethodNotAllowed, "Method "+r.Method+" tidak didukung di endpoint ini.", map[string]any{"allow": allow})
}

// withJSONFallback membungkus mux supaya path yang tidak cocok dibalas 404/405 berformat JSON
// baku, bukan teks polos bawaan net/http.
func withJSONFallback(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		if allow := allowedMethods(mux, r); len(allow) > 0 {
			writeMethodNotAllowed(w, r, allow)
			return
		}
		writeError(w, http.StatusNotFound, "Endpoint tidak ditemukan.", nil)
	})
}

// withRecover mengubah panic di handler menjadi 500 berformat baku. Detail panic dan stack hanya
// masuk log server; klien menerima requestId untuk dicocokkan dengan log.
func (s *Server) withRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v)
			}
			s.logger().Error("panic di handler", "method", r.Method, "path", r.URL.Path,
				"requestId", requestID(r), "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
			writeError(w, http.StatusInternalServerError, "Terjadi kesalahan di server.", map[string]any{"requestId": requestID(r)})
		}()
		next.ServeHTTP(w, r)
	})
}
