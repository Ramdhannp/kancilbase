package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// Batas dan bawaan paginasi GET /api/admin/logs.
const (
	logsDefaultPerPage = 50
	logsMaxPerPage     = 200
	logsMaxQuery       = 200
)

var (
	logLevels      = map[string]bool{"info": true, "warn": true, "error": true}
	logStatusRE    = regexp.MustCompile(`^[1-5][0-9]{2}$`)
	logStatusCls   = regexp.MustCompile(`^[1-5]xx$`)
	logActorCollRE = regexp.MustCompile(`^_?[a-z][a-z0-9_]*$`)
)

// logActionSQL: data.action; entri lama yang ditulis sebelum action diseragamkan dipetakan dari data.kind-nya.
const logActionSQL = `coalesce(data ->> 'action', CASE data ->> 'kind'
	WHEN 'rule_change' THEN 'rule.change'
	WHEN 'rule_overwritten' THEN 'rule.overwrite'
	WHEN 'schema_lock_change' THEN 'schema.lock.change'
	WHEN 'hook_exec' THEN 'hook.exec'
	END, '')`

// logFilter menyusun klausa WHERE dari query string; semua nilai lewat parameter ($n), tidak pernah disisipkan.
type logFilter struct {
	where []string
	args  []any
}

func (f *logFilter) add(cond string, vals ...any) {
	// $? diganti nomor parameter berurutan.
	for _, v := range vals {
		f.args = append(f.args, v)
		cond = strings.Replace(cond, "$?", "$"+strconv.Itoa(len(f.args)), 1)
	}
	f.where = append(f.where, cond)
}

func (f *logFilter) sql() string {
	if len(f.where) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(f.where, " AND ")
}

func logBad(field, msg string) error { return &schema.ValidationError{Field: field, Message: msg} }

func splitList(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseLogTime(field, raw string, endOfDay bool) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	t, err := time.Parse("2006-01-02", raw)
	if err != nil {
		return time.Time{}, logBad(field, field+" harus berformat RFC3339 atau YYYY-MM-DD.")
	}
	if endOfDay {
		t = t.Add(24*time.Hour - time.Nanosecond)
	}
	return t, nil
}

// buildLogFilter membaca saringan GET /api/admin/logs: level, kind, actor, status, from, to, q.
func buildLogFilter(r *http.Request) (*logFilter, error) {
	v := r.URL.Query()
	f := &logFilter{}

	if raw := v.Get("level"); raw != "" {
		levels := splitList(raw)
		for _, l := range levels {
			if !logLevels[l] {
				return nil, logBad("level", "level harus info, warn, atau error: "+l+".")
			}
		}
		f.add(`level = ANY($?)`, levels)
	}
	if raw := v.Get("kind"); raw != "" {
		kinds := splitList(raw)
		if len(kinds) > 0 {
			f.add(`data ->> 'kind' = ANY($?)`, kinds)
		}
	}
	if raw := strings.TrimSpace(v.Get("actor")); raw != "" {
		// Pilihan: <uuid> (id pelaku), <collection> (semua pelaku collection itu), atau <collection>:<uuid>.
		coll, id, hasID := "", "", false
		switch {
		case records.IsUUID(raw):
			id, hasID = strings.ToLower(raw), true
		case strings.Contains(raw, ":"):
			c, i, _ := strings.Cut(raw, ":")
			if !logActorCollRE.MatchString(c) || !records.IsUUID(i) {
				return nil, logBad("actor", "actor harus berupa id, nama collection, atau collection:id.")
			}
			coll, id, hasID = c, strings.ToLower(i), true
		case logActorCollRE.MatchString(raw):
			coll = raw
		default:
			return nil, logBad("actor", "actor harus berupa id, nama collection, atau collection:id.")
		}
		if hasID {
			f.add(`actor_id = $?::uuid`, id)
		}
		if coll != "" {
			f.add(`actor_collection = $?`, coll)
		}
	}
	if raw := v.Get("status"); raw != "" {
		var ors []string
		for _, s := range splitList(raw) {
			switch {
			case logStatusRE.MatchString(s):
				n, _ := strconv.Atoi(s)
				ors = append(ors, fmt.Sprintf("status = %d", n))
			case logStatusCls.MatchString(strings.ToLower(s)):
				n := int(s[0]-'0') * 100
				ors = append(ors, fmt.Sprintf("status BETWEEN %d AND %d", n, n+99))
			default:
				return nil, logBad("status", "status harus kode seperti 404 atau kelas seperti 5xx: "+s+".")
			}
		}
		if len(ors) > 0 {
			f.where = append(f.where, "("+strings.Join(ors, " OR ")+")")
		}
	}
	var from, to time.Time
	var err error
	if raw := v.Get("from"); raw != "" {
		if from, err = parseLogTime("from", raw, false); err != nil {
			return nil, err
		}
		f.add(`created_at >= $?`, from)
	}
	if raw := v.Get("to"); raw != "" {
		if to, err = parseLogTime("to", raw, true); err != nil {
			return nil, err
		}
		f.add(`created_at <= $?`, to)
	}
	if !from.IsZero() && !to.IsZero() && to.Before(from) {
		return nil, logBad("to", "to harus setelah from.")
	}
	if q := strings.TrimSpace(v.Get("q")); q != "" {
		if len([]rune(q)) > logsMaxQuery {
			return nil, logBad("q", fmt.Sprintf("q maksimal %d karakter.", logsMaxQuery))
		}
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
		f.add(`(message ILIKE $? OR path ILIKE $? OR ip ILIKE $? OR collection ILIKE $? OR data ->> 'action' ILIKE $? OR data ->> 'requestId' ILIKE $?)`,
			like, like, like, like, like, like)
	}
	return f, nil
}

// logItem satu entri di respons GET /api/admin/logs.
type logItem struct {
	ID              int64           `json:"id"`
	CreatedAt       time.Time       `json:"createdAt"`
	Level           string          `json:"level"`
	Message         string          `json:"message"`
	Kind            string          `json:"kind"`
	Action          string          `json:"action"`
	Collection      *string         `json:"collection"`
	RecordID        *string         `json:"recordId"`
	ActorCollection *string         `json:"actorCollection"`
	ActorID         *string         `json:"actorId"`
	Method          *string         `json:"method"`
	Path            *string         `json:"path"`
	Status          *int32          `json:"status"`
	LatencyMs       *int32          `json:"latencyMs"`
	IP              *string         `json:"ip"`
	RequestID       *string         `json:"requestId"`
	Data            json.RawMessage `json:"data"`
}

// GET /api/admin/logs?level=&kind=&actor=&status=&from=&to=&q=&page=&perPage= — baca _logs (superuser), terbaru dulu,
// dengan paginasi di server.
//
//   - level: info, warn, error (boleh beberapa, dipisah koma).
//   - kind: nilai data.kind, mis. http, admin, file, email, rule_change, hook_exec (boleh beberapa).
//   - actor: id pelaku (uuid), nama collection pelaku (mis. _superusers, users), atau collection:id.
//   - status: kode HTTP (404) atau kelas (5xx); boleh beberapa.
//   - from, to: RFC3339 atau YYYY-MM-DD (to berbentuk tanggal mencakup seluruh hari itu).
//   - q: cari (tanpa membedakan huruf besar/kecil) di pesan, path, IP, collection, aksi, dan id request.
//   - page (bawaan 1), perPage (bawaan 50, maksimal 200).
//
// Respons: {page, perPage, totalItems, totalPages, items:[{id, createdAt, level, message, kind, action, collection,
// recordId, actorCollection, actorId, method, path, status, latencyMs, ip, requestId, data}]}.
func (s *Server) listLogs(w http.ResponseWriter, r *http.Request) {
	f, err := buildLogFilter(r)
	if err != nil {
		s.handleError(w, r, err)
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
	if page == 0 {
		page = 1
	}
	switch {
	case perPage == 0:
		perPage = logsDefaultPerPage
	case perPage > logsMaxPerPage:
		perPage = logsMaxPerPage
	}

	items, total, err := s.queryLogs(r.Context(), f, page, perPage)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	totalPages := int((total + int64(perPage) - 1) / int64(perPage))
	writeJSON(w, http.StatusOK, map[string]any{
		"page": page, "perPage": perPage, "totalItems": total, "totalPages": totalPages, "items": items,
	})
}

func (s *Server) queryLogs(ctx context.Context, f *logFilter, page, perPage int) ([]logItem, int64, error) {
	var total int64
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM _logs`+f.sql(), f.args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	items := []logItem{}
	if total == 0 {
		return items, 0, nil
	}
	args := append(append([]any{}, f.args...), perPage, (page-1)*perPage)
	rows, err := s.Pool.Query(ctx, `SELECT id, created_at, level, message, coalesce(data ->> 'kind', ''), `+logActionSQL+`,
			collection, record_id::text, actor_collection, actor_id::text, method, path, status, latency_ms, ip, data ->> 'requestId', data
		FROM _logs`+f.sql()+` ORDER BY created_at DESC, id DESC LIMIT $`+strconv.Itoa(len(args)-1)+` OFFSET $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var it logItem
		var data []byte
		if err := rows.Scan(&it.ID, &it.CreatedAt, &it.Level, &it.Message, &it.Kind, &it.Action, &it.Collection, &it.RecordID,
			&it.ActorCollection, &it.ActorID, &it.Method, &it.Path, &it.Status, &it.LatencyMs, &it.IP, &it.RequestID, &data); err != nil {
			return nil, 0, err
		}
		if data != nil {
			it.Data = data
		} else {
			it.Data = json.RawMessage("null")
		}
		items = append(items, it)
	}
	return items, total, rows.Err()
}
