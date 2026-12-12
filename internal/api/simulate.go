package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/filter"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/rules"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// simStep adalah satu langkah keputusan yang ditampilkan di panel uji akses.
type simStep struct {
	Label  string `json:"label"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// simResult adalah hasil simulasi satu request.
type simResult struct {
	Status  int       `json:"status"`
	Summary string    `json:"summary"`
	Steps   []simStep `json:"steps"`
	// Visible/Total hanya untuk list.
	Visible *int64 `json:"visible,omitempty"`
	Total   *int64 `json:"total,omitempty"`
	// Record yang akan dibuat (create yang lolos), tanpa field hidden.
	Record records.Record `json:"record,omitempty"`
}

var okStatus = map[string]int{"list": 200, "view": 200, "create": 200, "update": 200, "delete": 204}

// POST /api/admin/collections/{id}/rules/simulate
//
//	{
//	  "op": "update",
//	  "caller": {"kind": "user", "id": "<uuid>", "collection": "users"},  // anon | superuser | user
//	  "recordId": "<uuid>",            // view/update/delete
//	  "body": {...},                   // create/update (@request.body.*)
//	  "query": {"k": "v"},             // @request.query.*
//	  "rules": {"update": "..."}       // opsional: rule draf yang belum disimpan
//	}
//
// Menjawab status yang akan diterima request sungguhan beserta langkah-langkahnya, dengan
// data asli di database. Tidak ada yang berubah: create dijalankan lalu di-ROLLBACK.
func (s *Server) simulateAccess(w http.ResponseWriter, r *http.Request) {
	c, err := s.Collections.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	var in struct {
		Op     string `json:"op"`
		Caller struct {
			Kind       string `json:"kind"`
			ID         string `json:"id"`
			Collection string `json:"collection"`
		} `json:"caller"`
		RecordID string             `json:"recordId"`
		Body     map[string]any     `json:"body"`
		Query    map[string]string  `json:"query"`
		Rules    map[string]*string `json:"rules"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		s.handleError(w, r, err)
		return
	}
	if _, ok := okStatus[in.Op]; !ok {
		s.handleError(w, r, &schema.ValidationError{Field: "op", Message: "op harus salah satu: list, view, create, update, delete."})
		return
	}
	draft := c.Rules
	for op, rule := range in.Rules {
		if _, ok := okStatus[op]; !ok {
			s.handleError(w, r, &schema.ValidationError{Field: "rules", Message: "Operasi rule tidak dikenal: " + op + "."})
			return
		}
		collections.SetRule(&draft, op, rule)
	}
	draft = collections.NormalizeRules(draft)
	sim := *c
	sim.Rules = draft

	req := rules.Request{Query: in.Query, Ctx: filter.Context{Now: time.Now()}}
	res := simResult{Steps: []simStep{}}
	step := func(label string, ok bool, detail string) {
		res.Steps = append(res.Steps, simStep{Label: label, OK: ok, Detail: detail})
	}
	switch in.Caller.Kind {
	case "", "anon":
		step("Tanpa token", true, "")
	case "superuser":
		req.Superuser = true
		step("Sesi superuser", true, "melewati semua rule")
	case "user":
		authName := in.Caller.Collection
		if authName == "" {
			authName = "users"
		}
		ac, err := s.Collections.Lookup(r.Context(), authName)
		if err != nil || ac.Type != schema.TypeAuth {
			s.handleError(w, r, &schema.ValidationError{Field: "caller.collection", Message: "Collection auth tidak ditemukan."})
			return
		}
		auth, err := s.Records.LoadAuth(r.Context(), ac, in.Caller.ID)
		if err != nil {
			s.handleError(w, r, &schema.ValidationError{Field: "caller.id", Message: "Pengguna tidak ditemukan."})
			return
		}
		req.Auth = auth
		label := fmt.Sprint(auth["id"])
		if e, ok := auth["email"].(string); ok && e != "" {
			label = e
		}
		step("Login sebagai "+label, true, authName)
	default:
		s.handleError(w, r, &schema.ValidationError{Field: "caller.kind", Message: "caller.kind harus anon, superuser, atau user."})
		return
	}

	// Rule draf yang tidak valid dilaporkan apa adanya (server sungguhan akan menolak menyimpan).
	ruleText := func(op string) string {
		if v := collections.RuleFor(draft, op); v != nil {
			return *v
		}
		return "rule kosong — hanya superuser"
	}
	check := func(op string, body map[string]any) (rules.Result, records.Cond, bool) {
		rule := collections.RuleFor(draft, op)
		if rule != nil && !req.Superuser {
			if chk := filter.ValidateRule(*rule, &sim, s.resolver(r.Context()), filter.RuleOptions{Op: op}); chk.Error != nil {
				step("rule "+op, false, "rule tidak valid: "+chk.Error.Message)
				res.Status, res.Summary = http.StatusBadRequest, "Rule "+op+" tidak valid."
				return rules.Result{}, records.Cond{}, false
			}
		}
		rq := req
		rq.Body = body
		var args filter.Args
		out := s.rules().Compile(&sim, rule, records.Alias, s.resolver(r.Context()), rq, &args)
		return out, records.Cond{SQL: out.SQL, Args: args.Values}, true
	}
	// relationsOK meniru checkRelationTargets untuk pemanggil simulasi: relasi ke record yang tidak
	// boleh ia lihat dibalas 400 seperti record yang tidak ada.
	relationsOK := func(body map[string]any) bool {
		if req.Superuser {
			return true
		}
		allow := func(ctx context.Context, name string) (*schema.Collection, records.Cond, bool) {
			target, err := s.Collections.Lookup(ctx, name)
			if err != nil {
				return nil, records.Cond{}, false
			}
			var args filter.Args
			rq := req
			rq.Body = nil
			out := s.rules().Compile(target, target.Rules.View, records.Alias, s.resolver(ctx), rq, &args)
			return target, records.Cond{SQL: out.SQL, Args: args.Values}, out.SQL != "FALSE"
		}
		err := s.relationTargetErrors(r.Context(), c, body, req.Auth, allow)
		var ferrs records.FieldErrors
		switch {
		case err == nil:
			return true
		case errors.As(err, &ferrs):
			step("relasi ke record yang boleh dilihat", false, ferrs.Error())
			res.Status, res.Summary = http.StatusBadRequest, "Data tidak valid: "+ferrs.Error()
		default:
			step("relasi ke record yang boleh dilihat", false, err.Error())
			res.Status, res.Summary = http.StatusInternalServerError, "Gagal memeriksa relasi."
		}
		return false
	}
	needsLogin := func(op string) {
		step("Pre-check: harus login", false, ruleText(op))
		res.Status, res.Summary = http.StatusUnauthorized, "Rule butuh pengguna yang login."
	}
	write := func() {
		writeJSON(w, http.StatusOK, res)
	}
	ctx := r.Context()

	switch in.Op {
	case "list":
		out, cond, ok := check("list", nil)
		if !ok {
			write()
			return
		}
		if out.Verdict == rules.NeedsLogin {
			needsLogin("list")
			write()
			return
		}
		total, err := s.Records.Count(ctx, c, records.All)
		if err != nil {
			s.handleError(w, r, err)
			return
		}
		visible, err := s.Records.Count(ctx, c, cond)
		if err != nil {
			s.handleError(w, r, err)
			return
		}
		res.Visible, res.Total = &visible, &total
		step("rule list per baris", visible > 0 || total == 0, ruleText("list"))
		res.Status = http.StatusOK
		res.Summary = fmt.Sprintf("%d dari %d record terlihat; sisanya tersaring diam-diam (list tetap 200).", visible, total)
		write()
		return

	case "create":
		if in.Body == nil {
			in.Body = map[string]any{}
		}
		out, cond, ok := check("create", in.Body)
		if !ok {
			write()
			return
		}
		switch out.Verdict {
		case rules.NeedsLogin:
			needsLogin("create")
		case rules.Deny:
			step("rule create", false, ruleText("create"))
			res.Status, res.Summary = http.StatusForbidden, "Rule create menolak sebelum data disentuh."
		default:
			if !relationsOK(in.Body) {
				break
			}
			rec, err := s.Records.SimulateCreate(ctx, c, in.Body, req.Superuser, cond)
			var ferrs records.FieldErrors
			switch {
			case errors.As(err, &ferrs):
				step("validasi data", false, ferrs.Error())
				res.Status, res.Summary = http.StatusBadRequest, "Data tidak valid: "+ferrs.Error()
			case errors.Is(err, records.ErrForbidden):
				step("rule create (pada baris baru)", false, ruleText("create"))
				res.Status, res.Summary = http.StatusForbidden, "Rule create menolak baris baru; transaksi di-ROLLBACK."
			case err != nil:
				s.handleError(w, r, err)
				return
			default:
				step("rule create (pada baris baru)", true, ruleText("create"))
				res.Status, res.Summary, res.Record = http.StatusOK, "Record akan dibuat (simulasi di-ROLLBACK, tidak ada yang tersimpan).", rec
			}
		}
		write()
		return
	}

	// update: seperti server sungguhan, relasi di body diperiksa sebelum record disentuh (setelah
	// pre-check rule update yang tidak bergantung data).
	if in.Op == "update" {
		if out, _, ok := check("update", in.Body); !ok {
			write()
			return
		} else if out.SQL != "FALSE" && !relationsOK(in.Body) {
			write()
			return
		}
	}

	// view / update / delete: record harus ada dan lolos rule view dulu.
	exists, err := s.Records.Matches(ctx, c, in.RecordID, records.All)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	viewOut, viewCond, ok := check("view", nil)
	if !ok {
		write()
		return
	}
	if viewOut.Verdict == rules.NeedsLogin {
		needsLogin("view")
		write()
		return
	}
	if !exists {
		step("record", false, "tidak ada")
		res.Status, res.Summary = http.StatusNotFound, "Record tidak ada."
		write()
		return
	}
	visible, err := s.Records.Matches(ctx, c, in.RecordID, viewCond)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	if in.Op == "view" {
		step("rule view", visible, ruleText("view"))
		if visible {
			res.Status, res.Summary = http.StatusOK, "Record boleh dilihat."
		} else {
			res.Status, res.Summary = http.StatusNotFound, "Tidak lolos rule view, jadi dibalas 404 supaya keberadaan record tidak bocor."
		}
		write()
		return
	}
	// update/delete: rule operasi dinilai lebih dulu (WHERE id = $n AND <rule>); akses view
	// hanya menentukan jenis penolakan (404 bila tidak terlihat, 403 bila terlihat).
	opOut, opCond, ok := check(in.Op, in.Body)
	if !ok {
		write()
		return
	}
	if opOut.Verdict == rules.NeedsLogin {
		needsLogin(in.Op)
		write()
		return
	}
	pass, err := s.Records.Matches(ctx, c, in.RecordID, opCond)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	label := "rule " + in.Op
	if in.Op == "update" {
		label += " (pada data sebelum diubah)"
	}
	step(label, pass, ruleText(in.Op))
	switch {
	case pass && in.Op == "update":
		res.Status, res.Summary = http.StatusOK, "Record akan diperbarui."
	case pass:
		res.Status, res.Summary = okStatus["delete"], "Record akan dihapus."
	case !visible:
		step("rule view", false, ruleText("view"))
		res.Status, res.Summary = http.StatusNotFound, "Tidak lolos rule "+in.Op+" dan tidak lolos rule view, jadi dibalas 404 supaya keberadaan record tidak bocor."
	default:
		step("rule view", true, ruleText("view"))
		res.Status, res.Summary = http.StatusForbidden, "Record terlihat, tapi rule "+in.Op+" menolak."
	}
	write()
}
