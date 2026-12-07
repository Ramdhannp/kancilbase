package api

import (
	"net/http"
	"strings"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// Route adalah satu endpoint REST yang otomatis tersedia untuk setiap collection.
type Route struct {
	Method string
	// Pattern relatif terhadap /api/collections/{collection}.
	Pattern string
	Op      string
	handler func(*Server) http.HandlerFunc
}

// CollectionRoutes adalah daftar endpoint yang dilayani untuk setiap collection (PRD 2.3).
// Endpoint tidak didaftarkan per nama collection: satu pola melayani semuanya, dan collection
// dicari dari cache saat request masuk, sehingga collection baru langsung bisa dipakai tanpa restart.
var CollectionRoutes = []Route{
	{"GET", "/records", "list", func(s *Server) http.HandlerFunc { return s.listRecords }},
	{"POST", "/records", "create", func(s *Server) http.HandlerFunc { return s.createRecord }},
	{"GET", "/records/{id}", "view", func(s *Server) http.HandlerFunc { return s.viewRecord }},
	{"PATCH", "/records/{id}", "update", func(s *Server) http.HandlerFunc { return s.updateRecord }},
	{"DELETE", "/records/{id}", "delete", func(s *Server) http.HandlerFunc { return s.deleteRecord }},
}

const collectionPrefix = "/api/collections/{collection}"

func (s *Server) registerCollectionRoutes(mux *http.ServeMux) {
	allowed := map[string][]string{}
	var order []string
	for _, rt := range CollectionRoutes {
		mux.HandleFunc(rt.Method+" "+collectionPrefix+rt.Pattern, s.authenticated(rt.handler(s)))
		if _, ok := allowed[rt.Pattern]; !ok {
			order = append(order, rt.Pattern)
		}
		allowed[rt.Pattern] = append(allowed[rt.Pattern], rt.Method)
	}
	// Pola tanpa method menangkap method lain → 405 berformat JSON baku (bawaan mux berupa teks).
	for _, p := range order {
		methods := strings.Join(allowed[p], ", ")
		mux.HandleFunc(collectionPrefix+p, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Allow", methods)
			writeError(w, http.StatusMethodNotAllowed, "Method "+r.Method+" tidak didukung di endpoint ini.", map[string]any{"allow": allowed[p]})
		})
	}
}

// authenticated memasang identitas pemanggil ke context; token tidak valid → 401.
func (s *Server) authenticated(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r, err := s.withAuth(r)
		if err != nil {
			s.handleError(w, r, err)
			return
		}
		next(w, r)
	}
}

// collectionFor mengambil collection dari path untuk endpoint REST publik.
// Collection internal (berawalan "_") diperlakukan seolah tidak ada.
func (s *Server) collectionFor(w http.ResponseWriter, r *http.Request) (*schema.Collection, bool) {
	c, err := s.Collections.Lookup(r.Context(), r.PathValue("collection"))
	if err == nil && !collections.IsRoutable(c) {
		err = collections.ErrNotFound
	}
	if err != nil {
		s.handleError(w, r, err)
		return nil, false
	}
	return c, true
}
