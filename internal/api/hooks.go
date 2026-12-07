package api

import (
	"net/http"

	"github.com/Ramdhannp/kancilbase/internal/hooks"
)

// hooksResponse isi GET /api/admin/hooks: file di kb_hooks/, pendaftarannya, dan konflik lintas file.
type hooksResponse struct {
	Enabled bool `json:"enabled"`
	*hooks.Registry
}

func (s *Server) listHooks(w http.ResponseWriter, r *http.Request) {
	reg := s.Hooks.Current()
	if reg == nil {
		writeJSON(w, http.StatusOK, hooksResponse{Enabled: false, Registry: &hooks.Registry{Files: []hooks.FileStatus{}, Conflicts: []hooks.Conflict{}}})
		return
	}
	writeJSON(w, http.StatusOK, hooksResponse{Enabled: true, Registry: reg})
}

// reloadHooks POST /api/admin/hooks/reload: muat ulang seluruh folder hooks sekarang.
func (s *Server) reloadHooks(w http.ResponseWriter, r *http.Request) {
	if s.Hooks == nil {
		writeError(w, http.StatusNotFound, "JS hooks tidak aktif di server ini.", nil)
		return
	}
	reg, err := s.Hooks.Reload()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Folder hooks tidak bisa dibaca; versi sebelumnya tetap dipakai.", nil)
		s.logger().Error("reload hooks", "error", err)
		return
	}
	writeJSON(w, http.StatusOK, hooksResponse{Enabled: true, Registry: reg})
}
