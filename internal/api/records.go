package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

var errRuleDenied = errors.New("Rule menolak akses.")

// allowed memutuskan akses satu operasi tanpa memandang isi record:
//   - superuser selalu boleh;
//   - rule kosong (nil) = hanya superuser;
//   - "@public" = semua orang;
//   - rule lain ditolak dulu (deny by default) sampai evaluasi rule tersedia.
func (s *Server) allowed(r *http.Request, rule *string) bool {
	if s.superuser(r) {
		return true
	}
	return rule != nil && strings.TrimSpace(*rule) == "@public"
}

func (s *Server) collectionFor(w http.ResponseWriter, r *http.Request) (*schema.Collection, bool) {
	c, err := s.Collections.Get(r.Context(), r.PathValue("collection"))
	if err != nil {
		s.handleError(w, r, err)
		return nil, false
	}
	return c, true
}

// expander hanya meng-expand relasi ke collection yang boleh dilihat pemanggil.
func (s *Server) expander(r *http.Request) records.Expander {
	return func(ctx context.Context, relationTo string) (*schema.Collection, bool) {
		target, err := s.Collections.Get(ctx, relationTo)
		if err != nil || !s.allowed(r, target.Rules.View) {
			return nil, false
		}
		return target, true
	}
}

func splitParam(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func intParam(r *http.Request, name string) (int, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, &schema.ValidationError{Field: name, Message: name + " harus berupa angka minimal 1."}
	}
	return n, nil
}

// GET /api/collections/{collection}/records?page=&perPage=&sort=&fields=&expand=
// Selalu 200; record yang tidak boleh dilihat tidak ikut.
func (s *Server) listRecords(w http.ResponseWriter, r *http.Request) {
	c, ok := s.collectionFor(w, r)
	if !ok {
		return
	}
	page, err := intParam(r, "page")
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	perPage, err := intParam(r, "perPage")
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	q := records.ListQuery{
		Page:    page,
		PerPage: perPage,
		Sort:    r.URL.Query().Get("sort"),
		Fields:  splitParam(r.URL.Query().Get("fields")),
		Expand:  splitParam(r.URL.Query().Get("expand")),
	}
	res, err := s.Records.List(r.Context(), c, q, !s.allowed(r, c.Rules.List), s.expander(r))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// GET /api/collections/{collection}/records/{id}?expand=
// 404 bila tidak ada atau tidak lolos rule view (keberadaan record tidak bocor).
func (s *Server) viewRecord(w http.ResponseWriter, r *http.Request) {
	c, ok := s.collectionFor(w, r)
	if !ok {
		return
	}
	if !s.allowed(r, c.Rules.View) {
		s.handleError(w, r, records.ErrNotFound)
		return
	}
	rec, err := s.Records.Get(r.Context(), c, r.PathValue("id"), splitParam(r.URL.Query().Get("expand")), s.expander(r))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// POST /api/collections/{collection}/records — 403 bila rule create menolak.
func (s *Server) createRecord(w http.ResponseWriter, r *http.Request) {
	c, ok := s.collectionFor(w, r)
	if !ok {
		return
	}
	if !s.allowed(r, c.Rules.Create) {
		s.handleError(w, r, errRuleDenied)
		return
	}
	var body map[string]any
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	rec, err := s.Records.Create(r.Context(), c, body, s.superuser(r))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// denyWrite: tanpa akses view → 404; boleh dilihat tapi operasi ditolak → 403.
func (s *Server) denyWrite(w http.ResponseWriter, r *http.Request, c *schema.Collection) {
	if s.allowed(r, c.Rules.View) {
		if _, err := s.Records.Get(r.Context(), c, r.PathValue("id"), nil, nil); err == nil {
			s.handleError(w, r, errRuleDenied)
			return
		}
	}
	s.handleError(w, r, records.ErrNotFound)
}

// PATCH /api/collections/{collection}/records/{id}
func (s *Server) updateRecord(w http.ResponseWriter, r *http.Request) {
	c, ok := s.collectionFor(w, r)
	if !ok {
		return
	}
	if !s.allowed(r, c.Rules.Update) {
		s.denyWrite(w, r, c)
		return
	}
	var body map[string]any
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	rec, err := s.Records.Update(r.Context(), c, r.PathValue("id"), body, s.superuser(r))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// DELETE /api/collections/{collection}/records/{id} — 204 bila berhasil.
func (s *Server) deleteRecord(w http.ResponseWriter, r *http.Request) {
	c, ok := s.collectionFor(w, r)
	if !ok {
		return
	}
	if !s.allowed(r, c.Rules.Delete) {
		s.denyWrite(w, r, c)
		return
	}
	if err := s.Records.Delete(r.Context(), c, r.PathValue("id")); err != nil {
		s.handleError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
