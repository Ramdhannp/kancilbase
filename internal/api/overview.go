package api

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/mailer"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// overviewWarning satu peringatan startup/keadaan instance. Code stabil untuk UI; Message untuk manusia.
type overviewWarning struct {
	Code    string   `json:"code"`
	Message string   `json:"message"`
	Items   []string `json:"items,omitempty"`
}

// builtinUsers collection auth bawaan; tidak dihitung sebagai "collection pertama" di quickstart.
const builtinUsers = "users"

type quickstartStep struct {
	ID   string `json:"id"`
	Done bool   `json:"done"`
}

// startedAtOnce mengisi waktu mulai bila pemanggil tidak mengaturnya.
func (s *Server) startTime() time.Time {
	s.startedOnce.Do(func() {
		if s.StartedAt.IsZero() {
			s.StartedAt = time.Now()
		}
	})
	return s.StartedAt
}

// GET /api/admin/overview
//
// Ringkasan instance untuk Beranda dan Mulai cepat. Hanya keadaan, tidak pernah rahasia: tanpa
// DATABASE_URL, kredensial SMTP/S3, client secret OAuth, kunci plugin, atau kunci penandatangan.
// Jumlah record adalah perkiraan statistik Postgres (recordsApproximate = true).
func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	started := s.startTime()
	out := map[string]any{
		"version":       s.version(),
		"env":           s.env(),
		"startedAt":     started.UTC(),
		"uptimeSeconds": int64(time.Since(started).Seconds()),
	}

	var pgVersion string
	var pgNum int
	if err := s.Pool.QueryRow(ctx, `SELECT current_setting('server_version'), current_setting('server_version_num')::int`).Scan(&pgVersion, &pgNum); err != nil {
		s.handleError(w, r, err)
		return
	}
	if i := strings.IndexByte(pgVersion, ' '); i > 0 {
		pgVersion = pgVersion[:i]
	}
	out["postgres"] = map[string]any{"version": pgVersion, "major": pgNum / 10000}

	cols, err := s.Collections.List(ctx)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	counts, stats, err := s.overviewCounts(ctx, cols)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	out["counts"] = counts

	st, err := mailer.Load(ctx, s.Pool)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	out["smtp"] = map[string]any{"configured": st.Configured(), "credentialsConfigured": s.SMTPCredentials.Set()}

	storageInfo := map[string]any{"driver": nil, "available": []string{}}
	if rt := s.storageRuntime(); rt != nil {
		if snap, err := rt.Current(ctx); err == nil {
			storageInfo = map[string]any{"driver": snap.Settings.Driver, "available": snap.Manager.Names()}
		}
	}
	out["storage"] = storageInfo

	clients, err := auth.LoadOAuthClients(ctx, s.Pool)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	oauth := []string{}
	for _, name := range auth.OAuthProviderNames {
		if c := clients[name]; c.Enabled && c.Configured() {
			oauth = append(oauth, name)
		}
	}
	out["oauth"] = map[string]any{"enabled": oauth}

	active, loaded := []string{}, 0
	if s.Plugins != nil {
		for _, name := range s.Plugins.Names() {
			loaded++
			if s.Plugins.Enabled(name) {
				active = append(active, name)
			}
		}
	}
	sort.Strings(active)
	out["plugins"] = map[string]any{"active": active, "loaded": loaded}

	hk := map[string]any{"enabled": false, "files": 0, "errors": 0, "recordHooks": 0, "routes": 0, "crons": 0}
	if s.Hooks != nil {
		if reg := s.Hooks.Current(); reg != nil {
			hk["enabled"] = true
			var files, errs, rec, routes, crons int
			for _, f := range reg.Files {
				if f.Status != "loaded" {
					errs++
					continue
				}
				files++
				for _, g := range f.Registrations {
					switch g.Kind {
					case "record":
						rec++
					case "route":
						routes++
					case "cron":
						crons++
					}
				}
			}
			hk["files"], hk["errors"], hk["recordHooks"], hk["routes"], hk["crons"] = files, errs, rec, routes, crons
		}
	}
	out["hooks"] = hk

	rtInfo := map[string]any{"enabled": false, "clients": 0}
	if s.Realtime != nil {
		rtInfo = map[string]any{"enabled": true, "clients": len(s.Realtime.Clients())}
	}
	out["realtime"] = rtInfo

	s.startupMu.RLock()
	rep := s.startup
	s.startupMu.RUnlock()
	if rep == nil {
		rep = s.RunStartupCheck(ctx)
	}
	out["warnings"] = overviewWarnings(rep)

	hasRules := false
	for _, c := range cols {
		if !c.IsSystem && (anyRule(c.Rules)) {
			hasRules = true
		}
	}
	out["quickstart"] = map[string]any{"steps": []quickstartStep{
		{"superuser", true}, // pemanggil superuser: pasti sudah ada
		{"collection", stats.ownCollections > 0},
		{"rules", hasRules},
		{"record", stats.anyRecord},
		{"email", st.Configured()},
		{"file", stats.anyFile},
	}}
	writeJSON(w, http.StatusOK, out)
}

func anyRule(r schema.Rules) bool {
	for _, p := range []*string{r.List, r.View, r.Create, r.Update, r.Delete} {
		if p != nil {
			return true
		}
	}
	return false
}

type overviewStats struct {
	// ownCollections: collection buatan pengguna selain "users" bawaan (langkah quickstart).
	ownCollections int
	anyRecord      bool
	anyFile        bool
}

// overviewCounts menghitung collection, perkiraan record, user, dan berkas. Collection sistem
// (users bawaan termasuk) tidak dihitung sebagai collection buatan pengguna. Perkiraan memakai
// pg_class.reltuples; tabel yang belum pernah dianalisis (reltuples < 0) dihitung eksak dengan batas.
func (s *Server) overviewCounts(ctx context.Context, cols []*schema.Collection) (map[string]any, overviewStats, error) {
	var st overviewStats
	names := make([]string, 0, len(cols))
	for _, c := range cols {
		if c.Type != schema.TypeView {
			names = append(names, c.Name)
		}
	}
	est := map[string]int64{}
	rows, err := s.Pool.Query(ctx, `SELECT relname, reltuples::bigint FROM pg_class
		WHERE relnamespace = current_schema()::regnamespace AND relkind = 'r' AND relname = ANY($1)`, names)
	if err != nil {
		return nil, st, err
	}
	for rows.Next() {
		var n string
		var t int64
		if err := rows.Scan(&n, &t); err != nil {
			rows.Close()
			return nil, st, err
		}
		est[n] = t
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, st, err
	}
	const capExact = 10000
	var records, users, userCols, sysCols int64
	for _, c := range cols {
		if c.Type == schema.TypeView {
			if !c.IsSystem {
				userCols++
				st.ownCollections++
			}
			continue
		}
		n, ok := est[c.Name]
		if !ok {
			continue // tabel belum ada
		}
		if n < capExact { // perkiraan kecil atau belum dianalisis: hitung eksak dengan batas, murah
			if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM `+schema.Ident(c.Name)+` LIMIT `+strconv.Itoa(capExact)+`) t`).Scan(&n); err != nil {
				return nil, st, err
			}
		}
		if c.IsSystem {
			sysCols++
		} else {
			userCols++
			if c.Name != builtinUsers {
				st.ownCollections++
			}
			records += n
			if n > 0 {
				st.anyRecord = true
			}
		}
		if c.Type == schema.TypeAuth {
			users += n
		}
	}
	var files int64
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM _files WHERE status IN ('pending', 'attached')`).Scan(&files); err != nil {
		return nil, st, err
	}
	st.anyFile = files > 0
	return map[string]any{
		"collections": userCols, "systemCollections": sysCols,
		"records": records, "recordsApproximate": true,
		"users": users, "files": files,
	}, st, nil
}

// overviewWarnings mengubah laporan startup menjadi peringatan berkode untuk UI.
func overviewWarnings(rep *collections.StartupReport) []overviewWarning {
	out := []overviewWarning{}
	if rep == nil {
		return out
	}
	if n := len(rep.Pending); n > 0 {
		out = append(out, overviewWarning{"migrations_pending", strconv.Itoa(n) + " file migrasi belum dijalankan.", rep.Pending})
	}
	if len(rep.Drifted) > 0 {
		out = append(out, overviewWarning{"migrations_changed", "File migrasi yang sudah dijalankan isinya berubah.", rep.Drifted})
	}
	if len(rep.Missing) > 0 {
		out = append(out, overviewWarning{"migrations_missing", "File migrasi tercatat di database tetapi tidak ada di folder migrasi.", rep.Missing})
	}
	if len(rep.RuleDrift) > 0 {
		items := make([]string, 0, len(rep.RuleDrift))
		seen := map[string]bool{}
		for _, d := range rep.RuleDrift {
			if !seen[d.Collection] {
				seen[d.Collection] = true
				items = append(items, d.Collection)
			}
		}
		out = append(out, overviewWarning{"rule_drift", "Rule di database berbeda dari hasil file migrasi.", items})
	}
	if rep.SchemaUnlocked {
		out = append(out, overviewWarning{"schema_unlocked", "Perubahan skema dari admin UI di production sedang diizinkan.", nil})
	}
	if len(rep.PublicWrites) > 0 {
		items := make([]string, 0, len(rep.PublicWrites))
		for _, p := range rep.PublicWrites {
			items = append(items, p.Collection+" ("+strings.Join(p.Ops, ", ")+")")
		}
		out = append(out, overviewWarning{"public_writes", "Ada collection yang operasi tulisnya terbuka untuk siapa pun.", items})
	}
	return out
}
