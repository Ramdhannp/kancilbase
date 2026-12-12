package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Ramdhannp/kancilbase/internal/hooks"
	"github.com/Ramdhannp/kancilbase/internal/webui"
)

// customRoutes melayani endpoint dari routerAdd(). Path bawaan selalu menang karena sudah
// terdaftar lebih dulu di mux dan prefix-nya ditolak registry. Tidak ada yang cocok → 404 JSON.
func (s *Server) customRoutes(w http.ResponseWriter, r *http.Request, builtin *http.ServeMux) {
	// "/" tanpa route hooks: arahkan ke admin UI supaya http://localhost:8090 langsung terbuka.
	if r.URL.Path == "/" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		if s.Hooks == nil {
			http.Redirect(w, r, webui.Prefix, http.StatusFound)
			return
		}
		if _, _, found, _ := s.Hooks.Current().MatchRoute(r.Method, "/"); !found {
			http.Redirect(w, r, webui.Prefix, http.StatusFound)
			return
		}
	}
	if s.Hooks == nil {
		notFoundOrMethod(w, r, builtin)
		return
	}
	route, params, found, allowed := s.Hooks.Current().MatchRoute(r.Method, r.URL.Path)
	if !found {
		notFoundOrMethod(w, r, builtin)
		return
	}
	if !allowed {
		writeError(w, http.StatusMethodNotAllowed, "Method tidak diizinkan untuk endpoint ini.", nil)
		return
	}
	// Sesi dibaca sekali; token yang tidak sah selalu 401, juga untuk endpoint publik.
	r, err := s.withAuth(r)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	superuser := s.superuser(r)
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

	rt := &hooks.Runtime{Store: s.Hooks, Timeout: s.HookTimeout, Logger: s.logger()}
	ctx := hooks.WithMeta(r.Context(), hooks.RequestMeta{RequestID: requestID(r), Actor: s.actorLabel(r)})
	resp, err := rt.ServeRoute(ctx, s.Pool, hooks.RouteRequest{
		Route: route, Params: params, Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(),
		Header: r.Header, Body: body, Auth: s.authRecord(r), Superuser: superuser,
	})
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	switch {
	case !resp.HasBody:
		w.WriteHeader(resp.Status)
	case resp.Text != nil:
		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		}
		w.WriteHeader(resp.Status)
		_, _ = io.Copy(w, strings.NewReader(*resp.Text))
	default:
		body := resp.JSON
		if raw, ok := body.(json.RawMessage); ok {
			body = scrubRaw(raw)
		} else {
			body = scrubSecrets(body)
		}
		writeJSON(w, resp.Status, body)
	}
}

// requireRouteAuth menerapkan akses sebuah endpoint kustom (JS maupun plugin): 401 untuk anonim,
// 403 untuk pengguna biasa di endpoint superuser. Mengembalikan false bila respons sudah ditulis.
func (s *Server) requireRouteAuth(w http.ResponseWriter, r *http.Request, access hooks.RouteAuth) bool {
	switch access {
	case hooks.RouteAuthUser:
		if s.anonymous(r) {
			writeError(w, http.StatusUnauthorized, "Endpoint ini butuh login.", nil)
			return false
		}
	case hooks.RouteAuthSuperuser:
		if !s.superuser(r) {
			if s.anonymous(r) {
				writeError(w, http.StatusUnauthorized, "Endpoint ini butuh sesi superuser.", nil)
			} else {
				writeError(w, http.StatusForbidden, "Endpoint ini hanya untuk superuser.", nil)
			}
			return false
		}
	}
	return true
}

// notFoundOrMethod: path yang hanya didaftarkan route bawaan untuk method lain (mis. DELETE
// /api/health) dibalas 405 dengan header Allow; selain itu 404. Keduanya berformat JSON baku.
func notFoundOrMethod(w http.ResponseWriter, r *http.Request, builtin *http.ServeMux) {
	if builtin != nil {
		if allow := allowedMethods(builtin, r, "/"); len(allow) > 0 {
			writeMethodNotAllowed(w, r, allow)
			return
		}
	}
	writeError(w, http.StatusNotFound, "Endpoint tidak ditemukan.", nil)
}
