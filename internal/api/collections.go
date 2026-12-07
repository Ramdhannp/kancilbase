package api

import (
	"encoding/json"
	"net/http"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// collectionView adalah collection plus jumlah record untuk admin UI.
type collectionView struct {
	*schema.Collection
	RecordCount int64            `json:"recordCount"`
	Lock        collections.Lock `json:"lock"`
}

func (s *Server) view(r *http.Request, c *schema.Collection) (collectionView, error) {
	n, err := s.Collections.Count(r.Context(), c.Name)
	return collectionView{Collection: c, RecordCount: n, Lock: collections.LockStatus(c, s.resolver(r.Context()))}, err
}

// GET /api/admin/collections
func (s *Server) listCollections(w http.ResponseWriter, r *http.Request) {
	all, err := s.Collections.List(r.Context())
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	items := make([]collectionView, 0, len(all))
	for _, c := range all {
		v, err := s.view(r, c)
		if err != nil {
			s.handleError(w, r, err)
			return
		}
		items = append(items, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// GET /api/admin/collections/{id}
func (s *Server) getCollection(w http.ResponseWriter, r *http.Request) {
	c, err := s.Collections.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	v, err := s.view(r, c)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// POST /api/admin/collections?dryRun=true  body: { "name": "posts", "type": "base" }
func (s *Server) createCollection(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name  string          `json:"name"`
		Type  string          `json:"type"`
		Rules json.RawMessage `json:"rules"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	if len(body.Rules) > 0 && string(body.Rules) != "null" {
		// Default lock tidak bisa dilewati saat membuat collection: rule dibuka sesudahnya,
		// lewat endpoint rule yang memvalidasi dan mencatat perubahan.
		s.handleError(w, r, &schema.ValidationError{Field: "rules", Message: "Collection baru selalu terkunci (hanya superuser). Atur rule setelah collection dibuat."})
		return
	}
	if body.Type == "" {
		body.Type = schema.TypeBase
	}
	res, err := s.Collections.Create(r.Context(), body.Name, body.Type, isDryRun(r))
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

// PATCH /api/admin/collections/{id}?dryRun=true  body: { "name": "articles" }
func (s *Server) updateCollection(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name *string `json:"name"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	if body.Name == nil {
		s.handleError(w, r, &schema.ValidationError{Field: "name", Message: "Tidak ada perubahan yang dikirim."})
		return
	}
	res, err := s.Collections.Rename(r.Context(), r.PathValue("id"), *body.Name, isDryRun(r))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// DELETE /api/admin/collections/{id}?dryRun=true
func (s *Server) deleteCollection(w http.ResponseWriter, r *http.Request) {
	res, err := s.Collections.Delete(r.Context(), r.PathValue("id"), isDryRun(r))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
