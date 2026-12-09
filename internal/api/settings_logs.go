package api

import (
	"math"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/housekeeping"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

func writeLogSettings(w http.ResponseWriter, days int) {
	writeJSON(w, http.StatusOK, map[string]any{
		"retentionDays": days,
		"default":       housekeeping.DefaultLogRetentionDays,
		"min":           housekeeping.MinLogRetentionDays,
		"max":           housekeeping.MaxLogRetentionDays,
	})
}

// GET /api/admin/settings/logs → { retentionDays, default, min, max }
// retentionDays 0 = simpan selamanya.
func (s *Server) getLogSettings(w http.ResponseWriter, r *http.Request) {
	days, err := housekeeping.LogRetentionDays(r.Context(), s.Pool)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeLogSettings(w, days)
}

// PATCH /api/admin/settings/logs  { retentionDays }
// 0 = simpan selamanya, selain itu 1–3650 hari. Job housekeeping menghapus baris _logs yang lebih tua
// per batch. Perubahan dicatat di _logs beserta pelakunya (action settings.logs.update).
func (s *Server) updateLogSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RetentionDays *float64 `json:"retentionDays"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	bad := func(msg string) error { return &schema.ValidationError{Field: "retentionDays", Message: msg} }
	if body.RetentionDays == nil {
		s.handleError(w, r, bad("retentionDays wajib diisi."))
		return
	}
	v := *body.RetentionDays
	if v != math.Trunc(v) || math.IsInf(v, 0) || math.IsNaN(v) {
		s.handleError(w, r, bad("retentionDays harus bilangan bulat."))
		return
	}
	if v < 0 || v > housekeeping.MaxLogRetentionDays {
		v = -1 // di luar rentang; pesan baku dari ValidateLogRetentionDays
	}
	days := int(v)
	if err := housekeeping.ValidateLogRetentionDays(days); err != nil {
		s.handleError(w, r, bad(err.Error()+"."))
		return
	}
	var before int
	err := pgx.BeginFunc(r.Context(), s.Pool, func(tx pgx.Tx) error {
		var err error
		if before, err = housekeeping.LogRetentionDays(r.Context(), tx); err != nil {
			return err
		}
		return housekeeping.SaveLogRetentionDays(r.Context(), tx, days)
	})
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	s.logAdmin(r, "settings.logs.update", "logs.retention_days", map[string]any{"before": before, "after": days})
	writeLogSettings(w, days)
}
