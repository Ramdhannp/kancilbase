package api

import (
	"net/http"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// POST /api/admin/collections/{id}/fields?dryRun=true  body: Field
func (s *Server) addField(w http.ResponseWriter, r *http.Request) {
	var f schema.Field
	if err := decodeJSON(w, r, &f); err != nil {
		s.handleError(w, r, err)
		return
	}
	res, err := s.Collections.AddField(r.Context(), r.PathValue("id"), f, isDryRun(r))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	status := http.StatusCreated
	if res.DryRun {
		status = http.StatusOK
	}
	writeJSON(w, status, res)
}

// PATCH /api/admin/collections/{id}/fields/{field}?dryRun=true  body: Field (nilai lengkap setelah diubah)
func (s *Server) updateField(w http.ResponseWriter, r *http.Request) {
	var f schema.Field
	if err := decodeJSON(w, r, &f); err != nil {
		s.handleError(w, r, err)
		return
	}
	res, err := s.Collections.UpdateField(r.Context(), r.PathValue("id"), r.PathValue("field"), f, isDryRun(r))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// DELETE /api/admin/collections/{id}/fields/{field}?dryRun=true
func (s *Server) deleteField(w http.ResponseWriter, r *http.Request) {
	res, err := s.Collections.DeleteField(r.Context(), r.PathValue("id"), r.PathValue("field"), isDryRun(r))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
