package api

import (
	"errors"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/filter"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// POST /api/admin/collections/{id}/rules/validate
// Body: {"rules": {"list": "...", "view": null, ...}} — hanya operasi yang dikirim yang dinilai.
// Respons: {"list": {valid, error?, warnings}, ...}. Selalu 200 bila body sah: rule yang
// salah dilaporkan per operasi lengkap dengan posisinya, supaya editor bisa menandainya.
func (s *Server) validateRules(w http.ResponseWriter, r *http.Request) {
	c, err := s.Collections.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	var body struct {
		Rules map[string]*string `json:"rules"`
		// Reason: alasan perubahan, dicatat di audit (dianjurkan di production).
		Reason string `json:"reason"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	valid := map[string]bool{}
	for _, op := range collections.RuleOps {
		valid[op] = true
	}
	auth, _ := s.Collections.Lookup(r.Context(), "users")
	out := map[string]filter.Check{}
	for op, rule := range body.Rules {
		if !valid[op] {
			s.handleError(w, r, &schema.ValidationError{Field: "rules", Message: "Operasi rule tidak dikenal: " + op + "."})
			return
		}
		src := ""
		if rule != nil {
			src = *rule
		}
		if len(src) > collections.MaxRuleLength {
			out[op] = filter.Check{Valid: false, Error: &filter.Issue{Message: "Rule terlalu panjang.", Pos: -1}, Warnings: []filter.Issue{}}
			continue
		}
		out[op] = filter.ValidateRule(src, c, s.resolver(r.Context()), filter.RuleOptions{Op: op, AuthCollection: auth})
	}
	writeJSON(w, http.StatusOK, out)
}

// actor mengembalikan pelaku perubahan beserta konteks request untuk audit.
func (s *Server) actor(r *http.Request) collections.Actor {
	a := collections.Actor{Collection: "_superusers", Display: "superuser"}
	if s.Actor != nil {
		a = s.Actor(r)
	} else if s.jwtMode() {
		if id := s.identity(r); id.superuser != nil {
			a.ID, a.Display = id.superuser.RecordID, id.email
		}
	}
	if a.IP == "" {
		a.IP = remoteIP(r)
	}
	if a.UserAgent == "" {
		a.UserAgent = truncate(r.UserAgent(), 300)
	}
	a.Method, a.Path = r.Method, r.URL.Path
	return a
}

// remoteIP: alamat koneksi langsung. Header X-Forwarded-For tidak dipercaya karena bisa
// diisi klien; reverse proxy tepercaya mengisi Actor.IP lewat Server.Actor.
func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// PATCH /api/admin/collections/{id}/rules?dryRun=true
// Body: {"rules": {"list": "@public", "delete": null}} — hanya operasi yang dikirim yang
// berubah; null = kosong (hanya superuser). Rule divalidasi terhadap skema; rule yang salah
// dibalas 400 dengan data["rules.<op>"] = {message, pos}. Setiap operasi yang berubah
// dicatat di _logs. Rule boleh diubah walau skema dikunci (production).
// Respons: {collection, changes, warnings}.
func (s *Server) updateRules(w http.ResponseWriter, r *http.Request) {
	c, err := s.Collections.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	var body struct {
		Rules map[string]*string `json:"rules"`
		// Reason: alasan perubahan, dicatat di audit (dianjurkan di production).
		Reason string `json:"reason"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	if len(body.Rules) == 0 {
		s.handleError(w, r, &schema.ValidationError{Field: "rules", Message: "Tidak ada rule yang dikirim."})
		return
	}
	next := c.Rules
	known := map[string]bool{}
	for _, op := range collections.RuleOps {
		known[op] = true
	}
	auth, _ := s.Collections.Lookup(r.Context(), "users")
	invalid := map[string]any{}
	warnings := map[string][]filter.Issue{}
	var firstMsg string
	for _, op := range collections.RuleOps {
		rule, ok := body.Rules[op]
		if !ok {
			continue
		}
		collections.SetRule(&next, op, rule)
		if rule == nil {
			continue
		}
		var check filter.Check
		if len(*rule) > collections.MaxRuleLength {
			check = filter.Check{Error: &filter.Issue{Message: "Rule terlalu panjang.", Pos: -1}}
		} else {
			check = filter.ValidateRule(*rule, c, s.resolver(r.Context()), filter.RuleOptions{Op: op, AuthCollection: auth})
		}
		if check.Error != nil {
			invalid["rules."+op] = check.Error
			if firstMsg == "" {
				firstMsg = "Rule " + op + " tidak valid: " + check.Error.Message
			}
		} else if len(check.Warnings) > 0 {
			warnings[op] = check.Warnings
		}
	}
	for op := range body.Rules {
		if !known[op] {
			s.handleError(w, r, &schema.ValidationError{Field: "rules", Message: "Operasi rule tidak dikenal: " + op + "."})
			return
		}
	}
	if len(invalid) > 0 {
		writeError(w, http.StatusBadRequest, firstMsg, invalid)
		return
	}
	actor := s.actor(r)
	actor.Reason = body.Reason
	updated, changes, migration, err := s.Collections.UpdateRulesWithMigration(r.Context(), c.ID, next, actor, isDryRun(r))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	if changes == nil {
		changes = []collections.RuleChange{}
	}
	v, err := s.view(r, updated)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	out := map[string]any{"collection": v, "changes": changes, "warnings": warnings, "dryRun": isDryRun(r)}
	if migration != "" {
		out["migration"] = migration
	}
	writeJSON(w, http.StatusOK, out)
}

// ruleChangeQuery membaca saringan riwayat dari query string, dipakai kedua endpoint riwayat:
// op=list,update (satu atau lebih), actor, since/until (RFC3339 atau YYYY-MM-DD), q (cari teks),
// env, unrecorded, limit (1-200), cursor (nextCursor halaman sebelumnya).
func ruleChangeQuery(r *http.Request) (collections.RuleChangeQuery, error) {
	v := r.URL.Query()
	bad := func(field, msg string) error { return &schema.ValidationError{Field: field, Message: msg} }
	q := collections.RuleChangeQuery{Actor: v.Get("actor"), Search: v.Get("q"), Env: v.Get("env"), Cursor: v.Get("cursor")}
	var err error
	if q.Limit, err = intParam(r, "limit"); err != nil {
		return q, err
	}
	if q.Env != "" && q.Env != collections.EnvDev && q.Env != collections.EnvProduction {
		return q, bad("env", "env harus dev atau production.")
	}
	if raw := v.Get("op"); raw != "" {
		for _, op := range strings.Split(raw, ",") {
			op = strings.TrimSpace(op)
			if !slices.Contains(collections.RuleOps, op) {
				return q, bad("op", "Operasi rule tidak dikenal: "+op+".")
			}
			q.Ops = append(q.Ops, op)
		}
	}
	for _, f := range []struct {
		name string
		dst  *time.Time
	}{{"since", &q.Since}, {"until", &q.Until}} {
		raw := v.Get(f.name)
		if raw == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			if t, err = time.Parse("2006-01-02", raw); err != nil {
				return q, bad(f.name, f.name+" harus berformat RFC3339 atau YYYY-MM-DD.")
			}
		}
		*f.dst = t
	}
	if !q.Since.IsZero() && !q.Until.IsZero() && !q.Since.Before(q.Until) {
		return q, bad("until", "until harus setelah since.")
	}
	if raw := v.Get("unrecorded"); raw != "" {
		if q.Unrecorded, err = strconv.ParseBool(raw); err != nil {
			return q, bad("unrecorded", "unrecorded harus true atau false.")
		}
	}
	return q, nil
}

// GET /api/admin/collections/{id}/rules/history — riwayat perubahan rule satu collection
// (terbaru dulu), dengan saringan dan halaman cursor (lihat ruleChangeQuery).
// Respons: {items, total, nextCursor?}.
func (s *Server) ruleHistory(w http.ResponseWriter, r *http.Request) {
	q, err := ruleChangeQuery(r)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	c, err := s.Collections.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	q.CollectionID = c.ID
	page, err := s.Collections.QueryRuleChanges(r.Context(), q)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// GET /api/admin/rules/history?collection=&... — perubahan rule di semua collection.
// collection boleh id atau nama (nama collection yang sudah dihapus tetap bisa dicari);
// unrecorded=true hanya yang belum termuat di file migrasi. Respons: {items, total, nextCursor?}.
func (s *Server) ruleAudit(w http.ResponseWriter, r *http.Request) {
	q, err := ruleChangeQuery(r)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	if name := r.URL.Query().Get("collection"); name != "" {
		switch c, err := s.Collections.Get(r.Context(), name); {
		case err == nil:
			q.CollectionID = c.ID
		case errors.Is(err, collections.ErrNotFound):
			q.CollectionName = name
		default:
			s.handleError(w, r, err)
			return
		}
	}
	page, err := s.Collections.QueryRuleChanges(r.Context(), q)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}
