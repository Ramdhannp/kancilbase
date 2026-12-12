package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/filter"
	"github.com/Ramdhannp/kancilbase/internal/hooks"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/rules"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

var (
	errRuleDenied   = records.ErrForbidden
	errUnauthorized = errors.New("Silakan login terlebih dahulu (token tidak ada, tidak valid, atau kedaluwarsa).")
)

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

// rule mengompilasi rule akses lewat engine: superuser = TRUE, rule kosong (nil) = FALSE
// (hanya superuser), "@public" = TRUE. Argumen kondisi ditambahkan ke args.
func (s *Server) rule(r *http.Request, c *schema.Collection, rule *string, body map[string]any, args *filter.Args) rules.Result {
	ctx := s.ruleContext(r, body)
	return s.rules().Compile(c, rule, records.Alias, s.resolver(r.Context()), rules.Request{
		Superuser: s.superuser(r), Auth: ctx.Auth, Body: ctx.Body, Query: ctx.Query, Ctx: ctx,
	}, args)
}

// preCheckLogin menjalankan pre-check rule sebelum body dibaca atau divalidasi: pemanggil
// anonim yang ditolak hanya karena belum login langsung dibalas 401 (PRD 2.3).
func (s *Server) preCheckLogin(w http.ResponseWriter, r *http.Request, c *schema.Collection, rule *string) bool {
	if !s.anonymous(r) {
		return true
	}
	var args filter.Args
	if s.rule(r, c, rule, nil, &args).Verdict == rules.NeedsLogin {
		s.handleError(w, r, errUnauthorized)
		return false
	}
	return true
}

func (s *Server) rules() *rules.Engine {
	s.rulesOnce.Do(func() {
		if s.Rules == nil {
			s.Rules = &rules.Engine{Logger: s.logger()}
		}
	})
	return s.Rules
}

// readCond menggabungkan rule (list/view) dengan filter dari client (?filter=).
// Filter yang salah dibalas 400; filter client tidak boleh menyentuh field hidden.
func (s *Server) readCond(r *http.Request, c *schema.Collection, rule *string, clientFilter string) (records.Cond, error) {
	var args filter.Args
	res := s.rule(r, c, rule, nil, &args)
	switch res.Verdict {
	case rules.NeedsLogin:
		return records.Cond{}, errUnauthorized
	case rules.Deny:
		return records.Cond{SQL: "FALSE"}, nil
	}
	where := res.SQL
	if strings.TrimSpace(clientFilter) != "" {
		n, err := filter.Parse(clientFilter)
		if err != nil {
			detail := map[string]any{"code": "invalid_filter"}
			var se *filter.SyntaxError
			if errors.As(err, &se) {
				detail["pos"] = se.Pos
			}
			return records.Cond{}, &schema.ValidationError{Field: "filter", Message: "Filter tidak valid: " + err.Error(), Detail: detail}
		}
		// Penelusuran relasi di filter client hanya melihat record relasi yang lolos rule view
		// collection tujuan; rule itu dikompilasi dengan alias subquery-nya sendiri.
		opts := filter.Options{TraversalCond: func(target *schema.Collection, alias string, a *filter.Args) string {
			ctx := s.ruleContext(r, nil)
			return s.rules().Compile(target, target.Rules.View, alias, s.resolver(r.Context()), rules.Request{
				Superuser: s.superuser(r), Auth: ctx.Auth, Query: ctx.Query, Ctx: ctx,
			}, a).SQL
		}}
		f, err := filter.Compile(n, c, records.Alias, s.resolver(r.Context()), s.ruleContext(r, nil), opts, &args)
		if err != nil {
			var ce *filter.CompileError
			if errors.As(err, &ce) {
				detail := map[string]any{"code": "invalid_filter"}
				if ce.Pos >= 0 {
					detail["pos"] = ce.Pos
				}
				return records.Cond{}, &schema.ValidationError{Field: "filter", Message: "Filter tidak valid: " + ce.Msg, Detail: detail}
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
		res := s.rule(r, target, target.Rules.View, nil, &args)
		return target, records.Cond{SQL: res.SQL, Args: args.Values}, res.SQL != "FALSE"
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
	if !ok || !s.preCheckLogin(w, r, c, c.Rules.Create) {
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
	res := s.rule(r, c, c.Rules.Create, body, &args)
	switch res.Verdict { // ditolak tanpa syarat data: jangan sentuh database sama sekali
	case rules.NeedsLogin:
		s.handleError(w, r, errUnauthorized)
		return
	case rules.Deny:
		s.handleError(w, r, errRuleDenied)
		return
	}
	if err := s.checkRelationTargets(r, c, body); err != nil {
		s.handleError(w, r, err)
		return
	}
	check := records.Cond{SQL: res.SQL, Args: args.Values}
	rec, err := s.Records.Create(s.hookCtx(r), c, body, s.superuser(r), check)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	if c.Type == schema.TypeAuth {
		s.queueVerification(r, c, rec)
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
	if s.rule(r, c, rule, body, &args).Verdict == rules.NeedsLogin {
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
	if !ok || !s.preCheckLogin(w, r, c, c.Rules.Update) {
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
	// oldPassword hanyalah bukti kepemilikan: dicabut dari body sebelum rule, hook, dan validasi, jadi
	// tidak pernah terlihat di @request.body.*, e.record, atau disimpan.
	gate, err := takeOldPassword(c, body)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	var args filter.Args
	res := s.rule(r, c, c.Rules.Update, body, &args)
	check := records.Cond{SQL: res.SQL, Args: args.Values}
	if res.SQL == "FALSE" {
		s.denyWrite(w, r, c, c.Rules.Update, body)
		return
	}
	if err := s.checkRelationTargets(r, c, body); err != nil {
		s.handleError(w, r, err)
		return
	}
	id := r.PathValue("id")
	if gate.Given != "" {
		gate.Verify = s.verifyOldPassword(r, c, id)
	}
	rec, err := s.Records.Update(records.WithPasswordGate(s.hookCtx(r), gate), c, id, body, s.superuser(r), check)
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
	res := s.rule(r, c, c.Rules.Delete, nil, &args)
	check := records.Cond{SQL: res.SQL, Args: args.Values}
	if res.SQL == "FALSE" {
		s.denyWrite(w, r, c, c.Rules.Delete, nil)
		return
	}
	err := s.Records.Delete(s.hookCtx(r), c, r.PathValue("id"), check)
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

// hookCtx menyertakan record pengguna yang login agar tersedia sebagai e.auth di JS hooks.
func (s *Server) hookCtx(r *http.Request) context.Context {
	ctx := hooks.WithMeta(r.Context(), hooks.RequestMeta{RequestID: requestID(r), Actor: s.actorLabel(r)})
	ctx = files.WithActor(ctx, s.uploader(r))
	ctx = records.WithSession(ctx, s.sessionID(r))
	return records.WithAuth(ctx, s.authRecord(r))
}

// actorLabel pelaku request untuk log eksekusi hook: "superuser", "<collection>:<id>", atau "anon".
func (s *Server) actorLabel(r *http.Request) string {
	if s.superuser(r) {
		return "superuser"
	}
	if rec := s.authRecord(r); rec != nil {
		col, _ := rec["collectionName"].(string)
		if col == "" {
			col = "users"
		}
		id, _ := rec["id"].(string)
		return col + ":" + id
	}
	return "anon"
}

// checkRelationTargets: pemanggil non-superuser hanya boleh mengisi field relation dengan record
// yang boleh ia lihat (rule view collection tujuan). Record yang tidak terlihat dibalas persis
// seperti record yang tidak ada, supaya keberadaannya tidak bisa ditebak dan data tidak bisa
// ditempelkan ke record milik orang lain. Menunjuk record auth sendiri selalu boleh. Hook (kode
// server) tidak dibatasi.
func (s *Server) checkRelationTargets(r *http.Request, c *schema.Collection, body map[string]any) error {
	if s.superuser(r) {
		return nil
	}
	return s.relationTargetErrors(r.Context(), c, body, s.authRecord(r), s.expander(r))
}

// relationTargetErrors inti checkRelationTargets dengan identitas eksplisit (dipakai juga
// simulasi akses, yang menilai atas nama pemanggil lain).
func (s *Server) relationTargetErrors(ctx context.Context, c *schema.Collection, body map[string]any, me map[string]any, allow records.Expander) error {
	errs := records.FieldErrors{}
	for _, f := range c.Fields {
		if f.Type != schema.FieldRelation || f.Hidden {
			continue
		}
		id, ok := body[f.Name].(string)
		if !ok || !records.IsUUID(id) {
			continue // kosong atau format salah: divalidasi service seperti biasa
		}
		if myID, _ := me["id"].(string); myID != "" && strings.EqualFold(myID, id) {
			if name, _ := me["collectionName"].(string); name == "" || name == f.RelationTo {
				continue
			}
		}
		target, cond, ok := allow(ctx, f.RelationTo)
		visible := false
		if target != nil && ok && strings.TrimSpace(cond.SQL) != "FALSE" {
			where := cond.SQL
			if strings.TrimSpace(where) == "" {
				where = "TRUE"
			}
			q := `SELECT EXISTS (SELECT 1 FROM ` + schema.Ident(target.Name) + ` ` + records.Alias +
				` WHERE ` + records.Alias + `.id = $` + strconv.Itoa(len(cond.Args)+1) + `::uuid AND (` + where + `))`
			if err := s.Pool.QueryRow(ctx, q, append(append([]any{}, cond.Args...), id)...).Scan(&visible); err != nil {
				return err
			}
		}
		if !visible {
			errs[f.Name] = "Record tujuan tidak ditemukan."
		}
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// takeOldPassword mencabut `oldPassword` dari body collection auth (collection lain tidak mengenalnya,
// field itu tetap diperlakukan sebagai field biasa). Bukan teks = galat 400 per field.
func takeOldPassword(c *schema.Collection, body map[string]any) (records.PasswordGate, error) {
	if c.Type != schema.TypeAuth {
		return records.PasswordGate{}, nil
	}
	v, ok := body["oldPassword"]
	if !ok {
		return records.PasswordGate{}, nil
	}
	delete(body, "oldPassword")
	given, isText := v.(string)
	if !isText && v != nil {
		return records.PasswordGate{}, records.FieldErrors{"oldPassword": "Harus berupa teks."}
	}
	return records.PasswordGate{Given: given}, nil
}

// verifyOldPassword memeriksa oldPassword terhadap hash record target dengan batas laju yang sama dengan
// login (loginLimiter per target + ipLimiter per IP, kunci terpisah dari login). Percobaan yang melewati
// batas dijawab 429 tanpa memeriksa hash; salah dihitung gagal, benar mereset hitungan target.
func (s *Server) verifyOldPassword(r *http.Request, c *schema.Collection, id string) func(context.Context, string, string) error {
	return func(_ context.Context, given, hash string) error {
		lim, ipLim, now := s.loginLimiter(), s.ipLimiter(), time.Now()
		key, ipKey := "oldpw|"+c.Name+"|"+id, "oldpw-ip|"+clientIP(r)
		for _, k := range []struct {
			l   *auth.LoginLimiter
			key string
		}{{lim, key}, {ipLim, ipKey}} {
			if ok, retry := k.l.Allow(k.key, now); !ok {
				return &records.RateLimitedError{RetryAfter: retry}
			}
		}
		if len(given) <= auth.MaxPasswordBytes {
			if valid, _ := auth.VerifyPassword(given, hash); valid {
				lim.Reset(key)
				return nil
			}
		}
		lim.Fail(key, now)
		ipLim.Fail(ipKey, now)
		return records.OldPasswordWrong()
	}
}
