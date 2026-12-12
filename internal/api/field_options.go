package api

import (
	"net/http"

	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// GET /api/admin/collections/{id}/fields/{field}/options?q=&ids=&limit=
// Isi pemilih nilai di form record admin: pilihan field select, atau record collection tujuan
// relation beserta labelnya. ids= meresolusi id yang sudah terpilih menjadi label.
func (s *Server) fieldOptions(w http.ResponseWriter, r *http.Request) {
	c, err := s.Collections.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	limit, err := intParam(r, "limit")
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	var target *schema.Collection
	if f, ok := c.Field(r.PathValue("field")); ok && f.Type == schema.FieldRelation {
		if target, err = s.Collections.Get(r.Context(), f.RelationTo); err != nil {
			s.handleError(w, r, err)
			return
		}
	}
	q := r.URL.Query()
	res, err := s.Records.FieldOptions(r.Context(), c, r.PathValue("field"), target, records.OptionsQuery{
		Q: q.Get("q"), IDs: splitParam(q.Get("ids")), Limit: limit,
	})
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
