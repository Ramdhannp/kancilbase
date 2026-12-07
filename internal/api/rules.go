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
