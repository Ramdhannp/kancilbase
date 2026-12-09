package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// pluginItem satu plugin di GET /api/admin/plugins. Gabungan baris _plugins (status tersimpan)
// dan kode yang terdaftar di binary ini (keterangan + kontribusi).
//
// Isi pengaturan TIDAK pernah dikirim: Config hanya memuat nama pengaturan dan apakah sudah terisi,
// karena nilainya bisa berupa kredensial.
type pluginItem struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Author      string `json:"author"`
	Official    bool   `json:"official"`
	// Installed ada barisnya di _plugins. Plugin yang kodenya terdaftar tapi belum punya baris
	// tidak bisa diaktifkan.
	Installed bool `json:"installed"`
	// Loaded kodenya terdaftar di binary ini. Baris tanpa kode (binary lama/plugin dicopot) tetap
	// tampil supaya admin bisa menonaktifkannya.
	Loaded bool `json:"loaded"`
	// Enabled status tersimpan di _plugins; Active status di instance ini. Berbeda sesaat setelah
	// instance lain mengubahnya, sampai instance ini memuat ulang.
	Enabled     bool            `json:"enabled"`
	Active      bool            `json:"active"`
	InstalledAt *time.Time      `json:"installedAt"`
	UpdatedAt   *time.Time      `json:"updatedAt"`
	Config      map[string]bool `json:"config"`
	// Settings skema dan status tiap pengaturan (tanpa nilai rahasia); lihat pluginSettingItem.
	Settings []pluginSettingItem `json:"settings"`
	Routes   []pluginRoute       `json:"routes"`
	Hooks    []pluginHook        `json:"hooks"`
	Jobs     []pluginJob         `json:"jobs"`
}

type pluginRoute struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Auth   string `json:"auth"`
}

type pluginHook struct {
	Event      string `json:"event"`
	Collection string `json:"collection"`
	Order      int    `json:"order"`
}

type pluginJob struct {
	Name     string `json:"name"`
	FullName string `json:"fullName"`
	Schedule string `json:"schedule"`
}

type pluginRow struct {
	name, version        string
	config               map[string]any
	enabled              bool
	createdAt, updatedAt time.Time
}

// configFilled pengaturan yang punya nilai: bukan null dan bukan teks kosong. false/0 dihitung terisi.
func configFilled(cfg map[string]any) map[string]bool {
	out := make(map[string]bool, len(cfg))
	for k, v := range cfg {
		switch x := v.(type) {
		case nil:
			out[k] = false
		case string:
			out[k] = strings.TrimSpace(x) != ""
		default:
			out[k] = true
		}
	}
	return out
}

func (s *Server) pluginRows(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, name string) ([]pluginRow, error) {
	sql := `SELECT name, version, config, enabled, created_at, updated_at FROM _plugins`
	args := []any{}
	if name != "" {
		sql += ` WHERE name = $1`
		args = append(args, name)
	}
	rows, err := q.Query(ctx, sql+` ORDER BY name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []pluginRow
	for rows.Next() {
		var p pluginRow
		var raw []byte
		if err := rows.Scan(&p.name, &p.version, &raw, &p.enabled, &p.createdAt, &p.updatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &p.config); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// pluginItems menggabungkan baris _plugins dengan registri di memori, terurut nama.
func (s *Server) pluginItems(rows []pluginRow) []pluginItem {
	byName := map[string]*pluginItem{}
	rowCfg := map[string]map[string]any{}
	for _, row := range rows {
		created, updated := row.createdAt, row.updatedAt
		byName[row.name] = &pluginItem{
			Name: row.name, Version: row.version, Installed: true, Enabled: row.enabled,
			InstalledAt: &created, UpdatedAt: &updated, Config: configFilled(row.config),
		}
		rowCfg[row.name] = row.config
	}
	if s.Plugins != nil {
		for _, name := range s.Plugins.Names() {
			it := byName[name]
			if it == nil {
				it = &pluginItem{Name: name, Config: map[string]bool{}}
				byName[name] = it
			}
			it.Loaded = true
			if it.Version == "" {
				it.Version, _ = s.Plugins.Version(name)
			}
			it.Active = s.Plugins.Enabled(name)
			meta, _ := s.Plugins.Meta(name)
			it.Title, it.Description, it.Author, it.Official = meta.Title, meta.Description, meta.Author, meta.Official
		}
		for _, r := range s.Plugins.Routes() {
			if it := byName[r.Plugin]; it != nil {
				it.Routes = append(it.Routes, pluginRoute{Method: r.Method, Path: r.Path, Auth: string(r.Auth)})
			}
		}
		for _, h := range s.Plugins.List() {
			if it := byName[h.Plugin]; it != nil {
				it.Hooks = append(it.Hooks, pluginHook{Event: h.Event, Collection: h.Collection, Order: h.Order})
			}
		}
		for _, j := range s.Plugins.Jobs() {
			if it := byName[j.Plugin]; it != nil {
				it.Jobs = append(it.Jobs, pluginJob{Name: j.Name, FullName: j.FullName, Schedule: j.Schedule})
			}
		}
	}
	out := make([]pluginItem, 0, len(byName))
	for _, it := range byName {
		it.Settings = s.pluginSettings(it.Name, rowCfg[it.Name])
		if it.Title == "" {
			it.Title = it.Name
		}
		if it.Routes == nil {
			it.Routes = []pluginRoute{}
		}
		if it.Hooks == nil {
			it.Hooks = []pluginHook{}
		}
		if it.Jobs == nil {
			it.Jobs = []pluginJob{}
		}
		out = append(out, *it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// listPlugins GET /api/admin/plugins.
func (s *Server) listPlugins(w http.ResponseWriter, r *http.Request) {
	rows, err := s.pluginRows(r.Context(), s.Pool, "")
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.pluginItems(rows)})
}

// pluginImpact apa yang mulai/berhenti berlaku karena perubahan status.
type pluginImpact struct {
	Routes int `json:"routes"`
	Hooks  int `json:"hooks"`
	Jobs   int `json:"jobs"`
}

type pluginToggleResponse struct {
	pluginItem
	// Changed status tersimpan benar-benar berubah (false = permintaan sudah sesuai keadaan).
	Changed bool `json:"changed"`
	// Impact jumlah endpoint, hook, dan job yang mulai (enabled=true) atau berhenti (false) berlaku.
	Impact pluginImpact `json:"impact"`
}

// updatePlugin PATCH /api/admin/plugins/{name}  {"enabled": true|false}.
//
// Baris _plugins dikunci (FOR UPDATE) sejak dibaca sampai COMMIT, dan registri di memori diubah
// selagi kunci dipegang: dua permintaan bersamaan untuk plugin yang sama berurutan di database
// dan di registri, jadi keduanya tidak bisa berakhir berbeda. Bila COMMIT gagal, registri
// dikembalikan. Perubahan ini hanya berlaku di instance yang menerimanya (lihat pluginItem.Active).
func (s *Server) updatePlugin(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var body map[string]json.RawMessage
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	for k := range body {
		if k != "enabled" {
			s.handleError(w, r, &schema.ValidationError{Field: k, Message: "Hanya “enabled” yang bisa diubah di sini."})
			return
		}
	}
	var enabled bool
	if raw, ok := body["enabled"]; !ok || string(raw) == "null" || json.Unmarshal(raw, &enabled) != nil {
		s.handleError(w, r, &schema.ValidationError{Field: "enabled", Message: "Wajib diisi true atau false."})
		return
	}

	ctx := r.Context()
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	var current bool
	err = tx.QueryRow(ctx, `SELECT enabled FROM _plugins WHERE name = $1 FOR UPDATE`, name).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "Plugin tidak ditemukan.", map[string]any{"code": "plugin_not_found"})
		return
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	loaded := s.Plugins != nil && s.pluginLoaded(name)
	if enabled && !loaded {
		writeError(w, http.StatusConflict, "Kode plugin ini tidak ada di binary server, jadi tidak bisa diaktifkan.", map[string]any{"code": "plugin_not_loaded"})
		return
	}

	before := loaded && s.Plugins.Enabled(name)
	changed := current != enabled
	if changed {
		if _, err := tx.Exec(ctx, `UPDATE _plugins SET enabled = $2, updated_at = now() WHERE name = $1`, name, enabled); err != nil {
			s.handleError(w, r, err)
			return
		}
	}
	// Registri disesuaikan juga saat baris sudah benar (instance ini mungkin tertinggal).
	if loaded {
		s.Plugins.SetEnabled(name, enabled)
	}
	if err := tx.Commit(ctx); err != nil {
		if loaded {
			s.Plugins.SetEnabled(name, before)
		}
		s.handleError(w, r, err)
		return
	}
	if changed {
		s.logger().Info("plugin diubah", "plugin", name, "enabled", enabled, "by", s.actor(r).Display)
	}

	rows, err := s.pluginRows(ctx, s.Pool, name)
	if err != nil || len(rows) != 1 {
		s.handleError(w, r, errors.Join(err, errors.New("baris plugin hilang setelah diubah")))
		return
	}
	var item pluginItem
	for _, it := range s.pluginItems(rows) {
		if it.Name == name {
			item = it
		}
	}
	resp := pluginToggleResponse{pluginItem: item, Changed: changed}
	if before != enabled {
		resp.Impact = pluginImpact{Routes: len(item.Routes), Hooks: len(item.Hooks), Jobs: len(item.Jobs)}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) pluginLoaded(name string) bool {
	_, ok := s.Plugins.Meta(name)
	return ok
}
