package api

import (
	"net/http"
	"strings"

	"github.com/Ramdhannp/kancilbase/internal/apipreview"
	"github.com/Ramdhannp/kancilbase/internal/clientip"
	"github.com/Ramdhannp/kancilbase/internal/records"
)

// baseURL memakai Server.PublicURL bila diisi; selain itu dari host request.
func (s *Server) baseURL(r *http.Request) string {
	if s.PublicURL != "" {
		return strings.TrimRight(s.PublicURL, "/")
	}
	return clientip.From(r).Scheme + "://" + r.Host
}

// apiPreview: GET /api/admin/collections/{id}/api-preview — contoh endpoint, curl,
// response, dan status code untuk tab API Preview. Contoh response memakai record
// pertama (field hidden tidak pernah ikut); bila kosong, nilai contoh.
func (s *Server) apiPreview(w http.ResponseWriter, r *http.Request) {
	c, err := s.Collections.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	res, err := s.Records.List(r.Context(), c, records.ListQuery{Page: 1, PerPage: 1}, records.All, nil)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	var first map[string]any
	if len(res.Items) > 0 {
		first = res.Items[0]
	}
	writeJSON(w, http.StatusOK, apipreview.Build(s.baseURL(r), c, first, res.TotalItems))
}
