package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/hooks"
)

type cronRunItem struct {
	ScheduledAt time.Time  `json:"scheduledAt"`
	StartedAt   time.Time  `json:"startedAt"`
	FinishedAt  *time.Time `json:"finishedAt"`
	Trigger     string     `json:"trigger"`
	Status      string     `json:"status"`
	Instance    string     `json:"instance"`
	DurationMs  *int       `json:"durationMs"`
	Error       *string    `json:"error"`
	Warning     *string    `json:"warning"`
}

// cronStats ringkasan durasi dari riwayat yang ditampilkan (run yang benar-benar dijalankan).
type cronStats struct {
	Runs    int  `json:"runs"`
	OK      int  `json:"ok"`
	Failed  int  `json:"failed"`
	Skipped int  `json:"skipped"`
	AvgMs   *int `json:"avgMs"`
	P95Ms   *int `json:"p95Ms"`
	MaxMs   *int `json:"maxMs"`
}

// cronRuns GET /api/admin/hooks/cron/{name}/runs?limit=20: riwayat jalan job (terbaru dulu)
// beserta durasi rata-rata, p95, dan maksimum.
func (s *Server) cronRuns(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	name := r.PathValue("name")
	rows, err := s.Pool.Query(r.Context(), `SELECT scheduled_at, started_at, finished_at, trigger, status, instance, duration_ms, error, warning
		FROM _cron_runs WHERE job = $1 ORDER BY scheduled_at DESC LIMIT $2`, name, limit)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	defer rows.Close()
	items := []cronRunItem{}
	for rows.Next() {
		var it cronRunItem
		if err := rows.Scan(&it.ScheduledAt, &it.StartedAt, &it.FinishedAt, &it.Trigger, &it.Status, &it.Instance, &it.DurationMs, &it.Error, &it.Warning); err != nil {
			s.handleError(w, r, err)
			return
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		s.handleError(w, r, err)
		return
	}
	var st cronStats
	if err := s.Pool.QueryRow(r.Context(), `SELECT count(*),
			count(*) FILTER (WHERE status = 'ok'),
			count(*) FILTER (WHERE status = 'error'),
			count(*) FILTER (WHERE status = 'skipped'),
			round(avg(duration_ms) FILTER (WHERE status IN ('ok', 'error')))::int,
			round(percentile_cont(0.95) WITHIN GROUP (ORDER BY duration_ms) FILTER (WHERE status IN ('ok', 'error')))::int,
			max(duration_ms) FILTER (WHERE status IN ('ok', 'error'))
		FROM (SELECT status, duration_ms FROM _cron_runs WHERE job = $1 AND finished_at IS NOT NULL
		      ORDER BY scheduled_at DESC LIMIT $2) t`, name, limit).
		Scan(&st.Runs, &st.OK, &st.Failed, &st.Skipped, &st.AvgMs, &st.P95Ms, &st.MaxMs); err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "stats": st})
}

// runCronNow POST /api/admin/hooks/cron/{name}/run: jalankan job sekarang, di luar jadwal.
// 404 bila job tidak terdaftar, 409 bila job yang sama masih berjalan.
func (s *Server) runCronNow(w http.ResponseWriter, r *http.Request) {
	if s.Hooks == nil {
		writeError(w, http.StatusNotFound, "JS hooks tidak aktif di server ini.", nil)
		return
	}
	sch := &hooks.Scheduler{Store: s.Hooks, Pool: s.Pool, Logger: s.logger()}
	res, err := sch.RunNow(hooks.WithMeta(r.Context(), hooks.RequestMeta{RequestID: requestID(r), Actor: "superuser"}), r.PathValue("name"))
	if errors.Is(err, hooks.ErrJobNotFound) {
		writeError(w, http.StatusNotFound, "Job cron tidak ditemukan.", nil)
		return
	}
	if res.Status == hooks.CronSkipped {
		writeError(w, http.StatusConflict, "Job ini masih berjalan; coba lagi setelah selesai.", nil)
		return
	}
	out := res.Output
	for i, o := range out {
		out[i] = hooks.RedactText(o)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"job": res.Job, "status": res.Status, "trigger": res.Trigger, "durationMs": res.Duration.Milliseconds(),
		"error": hooks.RedactText(res.Error), "warning": res.Warning, "output": out,
	})
}
