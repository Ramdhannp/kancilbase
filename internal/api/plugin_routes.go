package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Ramdhannp/kancilbase/internal/hooks"
	"github.com/Ramdhannp/kancilbase/internal/plugins"
)

// pluginRoutes melayani endpoint milik plugin di /api/plugins/<plugin>/<path>. Plugin yang tidak
// ada, nonaktif, atau path yang tidak cocok dijawab 404 yang sama persis, supaya orang luar tidak
// bisa mengetahui plugin apa yang terpasang.
func (s *Server) pluginRoutes(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.EscapedPath(), plugins.PathPrefix)
	name, path, ok := strings.Cut(rest, "/")
	if !ok || name == "" || path == "" || s.Plugins == nil {
		writeError(w, http.StatusNotFound, "Endpoint tidak ditemukan.", nil)
		return
	}
	route, params, found, allowed, allow := s.Plugins.Match(r.Method, name, path)
	if !found {
		writeError(w, http.StatusNotFound, "Endpoint tidak ditemukan.", nil)
		return
	}
	if !allowed {
		writeMethodNotAllowed(w, r, allow)
		return
	}
	// Sesi dibaca sekali; token yang tidak sah selalu 401, juga untuk endpoint publik.
	r, err := s.withAuth(r)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	if !s.requireRouteAuth(w, r, route.Auth) {
		return
	}

	var body []byte
	if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				writeError(w, http.StatusRequestEntityTooLarge, "Body terlalu besar.", nil)
				return
			}
			writeError(w, http.StatusBadRequest, "Body tidak bisa dibaca.", nil)
			return
		}
	}
	relPath, perr := url.PathUnescape(path)
	if perr != nil {
		relPath = path
	}
	ctx := hooks.WithMeta(r.Context(), hooks.RequestMeta{RequestID: requestID(r), Actor: s.actorLabel(r)})
	resp, err := s.Plugins.Serve(ctx, name, route, &plugins.Request{
		Method: r.Method, Path: relPath, Params: params, Query: r.URL.Query(), Header: r.Header, Body: body,
		Auth: s.authRecord(r), Superuser: s.superuser(r), DB: s.Pool,
		RemoteIP: clientIP(r), Env: s.pluginEnv(), Records: pluginRecords{s: s, r: r},
	})
	if err != nil {
		var pe *plugins.Error
		if errors.As(err, &pe) {
			var data map[string]any
			if pe.Data != nil {
				data, _ = scrubSecrets(pe.Data).(map[string]any)
			}
			if pe.RetryAfter > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(pe.RetryAfter))
			}
			writeError(w, pe.Status, pe.Message, data)
			return
		}
		s.handleError(w, r, err)
		return
	}
	writePluginResponse(w, resp)
}

// Header yang diatur server, bukan plugin.
var pluginBlockedHeaders = map[string]bool{
	"Content-Length": true, "Transfer-Encoding": true, "Connection": true, "Upgrade": true,
}

func writePluginResponse(w http.ResponseWriter, resp *plugins.Response) {
	if resp == nil {
		resp = &plugins.Response{}
	}
	for k, v := range resp.Header {
		if !pluginBlockedHeaders[http.CanonicalHeaderKey(k)] {
			w.Header()[http.CanonicalHeaderKey(k)] = v
		}
	}
	status := resp.Status
	if status == 0 {
		status = http.StatusOK
		if resp.JSON == nil && resp.Raw == nil {
			status = http.StatusNoContent
		}
	}
	switch {
	case resp.JSON != nil:
		raw, err := json.Marshal(resp.JSON)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Respons plugin tidak bisa diubah menjadi JSON.", nil)
			return
		}
		writeJSON(w, status, scrubRaw(raw))
	case resp.Raw != nil:
		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", "application/octet-stream")
		}
		w.WriteHeader(status)
		_, _ = w.Write(resp.Raw)
	default:
		w.WriteHeader(status)
	}
}

// pluginEnv mode lingkungan server yang diteruskan ke plugin. Tidak diketahui = "" (plugin
// memperlakukannya seperti production), bukan "dev", supaya jalur khusus dev tidak terbuka tanpa sengaja.
func (s *Server) pluginEnv() string {
	if s.Config != nil && s.Config.Env != "" {
		return s.Config.Env
	}
	if s.Collections != nil {
		return s.Collections.Mode()
	}
	return ""
}
