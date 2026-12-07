package api

import (
	"net/http"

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

// actor mengembalikan pelaku perubahan untuk audit.
func (s *Server) actor(r *http.Request) collections.Actor {
	if s.Actor != nil {
		return s.Actor(r)
	}
	return collections.Actor{Collection: "_superusers", Display: "superuser"}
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
	updated, changes, migration, err := s.Collections.UpdateRulesWithMigration(r.Context(), c.ID, next, s.actor(r), isDryRun(r))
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

// GET /api/admin/collections/{id}/rules/history?limit=50 — riwayat perubahan rule (terbaru dulu).
func (s *Server) ruleHistory(w http.ResponseWriter, r *http.Request) {
	limit, err := intParam(r, "limit")
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	items, err := s.Collections.RuleHistory(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
