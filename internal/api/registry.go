package api

import "net/http"

// GET /api/admin/registry
// Isi registri collection yang dipakai jalur REST otomatis: metadata field (filter/sort/expand),
// field label, relasi masuk, generasi, dan waktu muat. ?refresh=1 membuang cache dulu.
func (s *Server) registry(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("refresh") == "1" {
		s.Collections.Invalidate()
	}
	snap, err := s.Collections.Registry(r.Context())
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}
