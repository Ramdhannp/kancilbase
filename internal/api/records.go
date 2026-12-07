package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/filter"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

var (
	errRuleDenied   = records.ErrForbidden
	errUnauthorized = errors.New("Silakan login terlebih dahulu (token tidak ada, tidak valid, atau kedaluwarsa).")
)

// needsLogin: pemanggil anonim dan rule menolak hanya karena belum login, yaitu rule merujuk
// @request.auth.* dan hasil pre-check-nya (bagian yang tidak bergantung data) sudah FALSE.
// Kasus ini dibalas 401, bukan 403/404, supaya client tahu harus login dulu.
func (s *Server) needsLogin(r *http.Request, rule *string, compiled string) bool {
	if compiled != "FALSE" || rule == nil || !s.anonymous(r) {
		return false
	}
	n, err := filter.Parse(*rule)
	if err != nil {
		return false
	}
	usesAuth := false
	filter.Walk(n, func(c filter.Compare) {
		for _, o := range []filter.Operand{c.Left, c.Right} {
			if v, ok := o.(filter.Var); ok && strings.HasPrefix(v.Name, "request.auth.") {
				usesAuth = true
			}
		}
	})
	return usesAuth
}

// ruleContext menyusun nilai variabel rule dari request.
func (s *Server) ruleContext(r *http.Request, body map[string]any) filter.Context {
	q := map[string]string{}
	for k, v := range r.URL.Query() {
		if len(v) > 0 {
			q[k] = v[0]
		}
	}
	return filter.Context{Auth: s.authRecord(r), Body: body, Query: q, Now: time.Now()}
}

// resolver mencari collection tujuan relasi untuk traversal di rule/filter.
func (s *Server) resolver(ctx context.Context) filter.Resolver {
	return func(name string) (*schema.Collection, bool) {
		c, err := s.Collections.Lookup(ctx, name)
		return c, err == nil
	}
}

// ruleCond mengompilasi rule akses menjadi kondisi WHERE ke args:
// superuser = TRUE, rule kosong (nil) = FALSE (hanya superuser), "@public" = TRUE.
// Rule yang tidak valid (mis. field-nya sudah dihapus) menolak akses, tidak pernah membuka.
func (s *Server) ruleCond(r *http.Request, c *schema.Collection, rule *string, body map[string]any, args *filter.Args) string {
	if s.superuser(r) {
		return "TRUE"
	}
	if rule == nil {
		return "FALSE"
	}
	n, err := filter.Parse(*rule)
	if err == nil && n == nil {
		return "FALSE" // rule berisi spasi saja diperlakukan kosong
	}
	var sql string
	if err == nil {
		mark := len(args.Values)
		sql, err = filter.Compile(n, c, records.Alias, s.resolver(r.Context()), s.ruleContext(r, body), filter.Options{AllowHidden: true}, args)
		if err != nil {
			args.Values = args.Values[:mark]
		}
	}
	if err != nil {
		s.logger().Warn("rule tidak valid, akses ditolak", "collection", c.Name, "rule", *rule, "err", err)
		return "FALSE"
	}
	return sql
}

// readCond menggabungkan rule (list/view) dengan filter dari client (?filter=).
// Filter yang salah dibalas 400; filter client tidak boleh menyentuh field hidden.
func (s *Server) readCond(r *http.Request, c *schema.Collection, rule *string, clientFilter string) (records.Cond, error) {
	var args filter.Args
	where := s.ruleCond(r, c, rule, nil, &args)
	if where == "FALSE" {
		if s.needsLogin(r, rule, where) {
			return records.Cond{}, errUnauthorized
		}
		return records.Cond{SQL: "FALSE"}, nil
	}
	if strings.TrimSpace(clientFilter) != "" {
		n, err := filter.Parse(clientFilter)
		if err != nil {
			return records.Cond{}, &schema.ValidationError{Field: "filter", Message: "Filter tidak valid: " + err.Error()}
		}
		f, err := filter.Compile(n, c, records.Alias, s.resolver(r.Context()), s.ruleContext(r, nil), filter.Options{}, &args)
		if err != nil {
			var ce *filter.CompileError
			if errors.As(err, &ce) {
				return records.Cond{}, &schema.ValidationError{Field: "filter", Message: "Filter tidak valid: " + ce.Msg}
			}
			return records.Cond{}, err
		}
		where = "(" + where + ") AND (" + f + ")"
	}
	return records.Cond{SQL: where, Args: args.Values}, nil
}

// expander hanya meng-expand record relasi yang boleh dilihat pemanggil (rule view target).
func (s *Server) expander(r *http.Request) records.Expander {
	return func(ctx context.Context, relationTo string) (*schema.Collection, records.Cond, bool) {
		target, err := s.Collections.Lookup(ctx, relationTo)
		if err != nil {
			return nil, records.Cond{}, false
		}
		var args filter.Args
		where := s.ruleCond(r, target, target.Rules.View, nil, &args)
		return target, records.Cond{SQL: where, Args: args.Values}, where != "FALSE"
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

// GET /api/collections/{collection}/records?page=&perPage=&skipTotal=&filter=&sort=&fields=&expand=
// Selalu 200; record yang tidak lolos rule list tersaring diam-diam.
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
	if v := r.URL.Query().Get("skipTotal"); v != "" {
		skip, err := strconv.ParseBool(v)
		if err != nil {
			s.handleError(w, r, &schema.ValidationError{Field: "skipTotal", Message: "skipTotal harus true atau false."})
			return
		}
		q.SkipTotal = skip
	}
	where, err := s.readCond(r, c, c.Rules.List, r.URL.Query().Get("filter"))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	res, err := s.Records.List(r.Context(), c, q, where, s.expander(r))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// GET /api/collections/{collection}/records/{id}?fields=&expand=
// 404 bila tidak ada atau tidak lolos rule view (keberadaan record tidak bocor).
func (s *Server) viewRecord(w http.ResponseWriter, r *http.Request) {
	c, ok := s.collectionFor(w, r)
	if !ok {
		return
	}
	where, err := s.readCond(r, c, c.Rules.View, "")
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	q := records.ViewQuery{Fields: splitParam(r.URL.Query().Get("fields")), Expand: splitParam(r.URL.Query().Get("expand"))}
	rec, err := s.Records.Get(r.Context(), c, r.PathValue("id"), where, q, s.expander(r))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// POST /api/collections/{collection}/records?fields=&expand=
// Mengembalikan record yang baru dibuat. Rule create dievaluasi terhadap baris baru di dalam
// transaksi (boleh memakai @request.body.*); gagal → 403 dan tidak ada yang tersimpan.
func (s *Server) createRecord(w http.ResponseWriter, r *http.Request) {
	c, ok := s.collectionFor(w, r)
	if !ok {
		return
	}
	var body map[string]any
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	if body == nil {
		body = map[string]any{}
	}
	q := r.URL.Query()
	fields, expand := splitParam(q.Get("fields")), splitParam(q.Get("expand"))
	if err := records.ValidateShape(c, fields, expand); err != nil {
		s.handleError(w, r, err)
		return
	}
	var args filter.Args
	check := records.Cond{SQL: s.ruleCond(r, c, c.Rules.Create, body, &args)}
	check.Args = args.Values
	if check.SQL == "FALSE" {
		// Ditolak tanpa syarat data: jangan sentuh database sama sekali.
		if s.needsLogin(r, c.Rules.Create, check.SQL) {
			s.handleError(w, r, errUnauthorized)
			return
		}
		s.handleError(w, r, errRuleDenied)
		return
	}
	rec, err := s.Records.Create(r.Context(), c, body, s.superuser(r), check)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	rec, err = s.Records.Shape(r.Context(), c, rec, fields, expand, s.expander(r))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// denyWrite memilih status penolakan update/delete (PRD 2.3):
// belum login padahal rule butuh login → 401; tanpa akses view → 404;
// boleh dilihat tapi operasi ditolak → 403.
func (s *Server) denyWrite(w http.ResponseWriter, r *http.Request, c *schema.Collection, rule *string, body map[string]any) {
	var args filter.Args
	if s.needsLogin(r, rule, s.ruleCond(r, c, rule, body, &args)) {
		s.handleError(w, r, errUnauthorized)
		return
	}
	if where, err := s.readCond(r, c, c.Rules.View, ""); err == nil {
		if _, err := s.Records.Get(r.Context(), c, r.PathValue("id"), where, records.ViewQuery{Fields: []string{"id"}}, nil); err == nil {
			s.handleError(w, r, errRuleDenied)
			return
		}
	}
	s.handleError(w, r, records.ErrNotFound)
}

// PATCH /api/collections/{collection}/records/{id}?fields=&expand=
// Ubah sebagian: field yang tidak dikirim tidak berubah. Rule update dinilai terhadap data
// sebelum diubah dan boleh memakai @request.body.* untuk memvalidasi nilai baru.
// Gagal: belum login padahal rule butuh login → 401; tanpa akses view → 404; selain itu 403.
func (s *Server) updateRecord(w http.ResponseWriter, r *http.Request) {
	c, ok := s.collectionFor(w, r)
	if !ok {
		return
	}
	var body map[string]any
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	if body == nil {
		body = map[string]any{}
	}
	q := r.URL.Query()
	fields, expand := splitParam(q.Get("fields")), splitParam(q.Get("expand"))
	if err := records.ValidateShape(c, fields, expand); err != nil {
		s.handleError(w, r, err)
		return
	}
	var args filter.Args
	check := records.Cond{SQL: s.ruleCond(r, c, c.Rules.Update, body, &args)}
	check.Args = args.Values
	if check.SQL == "FALSE" {
		s.denyWrite(w, r, c, c.Rules.Update, body)
		return
	}
	rec, err := s.Records.Update(r.Context(), c, r.PathValue("id"), body, s.superuser(r), check)
	if errors.Is(err, records.ErrNotFound) {
		s.denyWrite(w, r, c, c.Rules.Update, body)
		return
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	rec, err = s.Records.Shape(r.Context(), c, rec, fields, expand, s.expander(r))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// DELETE /api/collections/{collection}/records/{id} — 204 bila berhasil.
// Gagal: belum login padahal rule butuh login → 401; record tidak ada atau tanpa akses view
// → 404 (keberadaan tidak bocor); terlihat tapi rule delete menolak → 403;
// masih dirujuk record lain → 409.
func (s *Server) deleteRecord(w http.ResponseWriter, r *http.Request) {
	c, ok := s.collectionFor(w, r)
	if !ok {
		return
	}
	var args filter.Args
	check := records.Cond{SQL: s.ruleCond(r, c, c.Rules.Delete, nil, &args)}
	check.Args = args.Values
	if check.SQL == "FALSE" {
		s.denyWrite(w, r, c, c.Rules.Delete, nil)
		return
	}
	err := s.Records.Delete(r.Context(), c, r.PathValue("id"), check)
	if errors.Is(err, records.ErrNotFound) {
		s.denyWrite(w, r, c, c.Rules.Delete, nil)
		return
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
