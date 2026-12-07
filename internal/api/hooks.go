package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/hooks"
)

// hooksResponse isi GET /api/admin/hooks: file di kb_hooks/, pendaftarannya, dan konflik lintas file.
type hooksResponse struct {
	Enabled bool `json:"enabled"`
	*hooks.Registry
	// CronRuns jadwal terakhir tiap job cron (dari _cron_runs), dikunci nama job.
	CronRuns map[string]cronRun `json:"cronRuns"`
	// Reloads riwayat muat ulang (terbaru dulu): startup, manual, atau watcher hot reload.
	Reloads []hooks.ReloadEvent `json:"reloads"`
	Runtime hooksRuntime        `json:"runtime"`
}

type hooksRuntime struct {
	HotReload bool   `json:"hotReload"`
	TimeoutMs int64  `json:"timeoutMs"`
	Esbuild   string `json:"esbuild"`
}

func (s *Server) hooksState(r *http.Request, reg *hooks.Registry) hooksResponse {
	return hooksResponse{
		Enabled: true, Registry: reg, CronRuns: s.lastCronRuns(r.Context()), Reloads: s.Hooks.Events(),
		Runtime: hooksRuntime{HotReload: s.Hooks.Watching(), TimeoutMs: hooks.DefaultTimeout.Milliseconds(), Esbuild: hooks.EsbuildVersion()},
	}
}

type cronRun struct {
	ScheduledAt time.Time `json:"scheduledAt"`
	Status      string    `json:"status"`
	Instance    string    `json:"instance"`
	DurationMs  *int      `json:"durationMs"`
	Error       *string   `json:"error"`
}

// lastCronRuns jadwal terakhir per job. Tanpa database atau tabel belum dimigrasi → kosong.
func (s *Server) lastCronRuns(ctx context.Context) map[string]cronRun {
	out := map[string]cronRun{}
	if s.Pool == nil {
		return out
	}
	rows, err := s.Pool.Query(ctx, `SELECT DISTINCT ON (job) job, scheduled_at, status, instance, duration_ms, error
		FROM _cron_runs ORDER BY job, scheduled_at DESC`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var job string
		var r cronRun
		if rows.Scan(&job, &r.ScheduledAt, &r.Status, &r.Instance, &r.DurationMs, &r.Error) == nil {
			out[job] = r
		}
	}
	return out
}

func (s *Server) listHooks(w http.ResponseWriter, r *http.Request) {
	reg := s.Hooks.Current()
	if reg == nil {
		writeJSON(w, http.StatusOK, hooksResponse{
			Enabled: false, Registry: &hooks.Registry{Files: []hooks.FileStatus{}, Conflicts: []hooks.Conflict{}},
			CronRuns: map[string]cronRun{}, Reloads: []hooks.ReloadEvent{},
			Runtime: hooksRuntime{TimeoutMs: hooks.DefaultTimeout.Milliseconds(), Esbuild: hooks.EsbuildVersion()},
		})
		return
	}
	writeJSON(w, http.StatusOK, s.hooksState(r, reg))
}

// reloadHooks POST /api/admin/hooks/reload: muat ulang seluruh folder hooks sekarang.
func (s *Server) reloadHooks(w http.ResponseWriter, r *http.Request) {
	if s.Hooks == nil {
		writeError(w, http.StatusNotFound, "JS hooks tidak aktif di server ini.", nil)
		return
	}
	reg, err := s.Hooks.Reload()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Folder hooks tidak bisa dibaca; versi sebelumnya tetap dipakai.", nil)
		s.logger().Error("reload hooks", "error", err)
		return
	}
	writeJSON(w, http.StatusOK, s.hooksState(r, reg))
}

// hookLogs GET /api/admin/hooks/logs?status=error|timeout|ok&file=posts.js&limit=50: eksekusi
// hook terbaru dari memori (teks sudah disamarkan). Error & timeout juga tersimpan di _logs.
func (s *Server) hookLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > hooks.MaxExecutions {
		limit = 50
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.Hooks.Executions().List(q.Get("status"), q.Get("file"), limit)})
}
