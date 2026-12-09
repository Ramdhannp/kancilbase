package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/plugins"
)

// pluginSettingItem satu pengaturan di GET /api/admin/plugins: skema dari kode plugin dan status
// di instance ini. Nilai rahasia tidak pernah ada (dari env maupun database); Value hanya untuk
// pengaturan non-rahasia yang tersimpan di database.
type pluginSettingItem struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Hint    string   `json:"hint,omitempty"`
	Type    string   `json:"type"`
	Options []string `json:"options,omitempty"`
	Default string   `json:"default,omitempty"`
	// Required dan Secret dari skema. Secret = hanya dari environment (EnvName); API menolak
	// menyimpannya.
	Required bool   `json:"required"`
	Secret   bool   `json:"secret"`
	EnvName  string `json:"envName"`
	// SetInEnv: variabel lingkungan terisi (diutamakan atas database). SetInDB: ada di _plugins.config.
	SetInEnv bool `json:"setInEnv"`
	SetInDB  bool `json:"setInDb"`
	Value    any  `json:"value,omitempty"`
}

// pluginSettings skema + status pengaturan plugin; kosong (bukan nil) bila plugin tidak punya skema.
func (s *Server) pluginSettings(name string, cfg map[string]any) []pluginSettingItem {
	out := []pluginSettingItem{}
	if s.Plugins == nil {
		return out
	}
	for _, sp := range s.Plugins.Settings(name) {
		_, inEnv := plugins.EnvSetting(name, sp.Key)
		v, present := cfg[sp.Key]
		inDB := present && v != nil && !(isString(v) && strings.TrimSpace(v.(string)) == "")
		it := pluginSettingItem{
			Key: sp.Key, Label: sp.Label, Hint: sp.Hint, Type: string(sp.Type), Options: sp.Options, Default: sp.Default,
			Required: sp.Required, Secret: sp.Secret, EnvName: sp.EnvName(name), SetInEnv: inEnv, SetInDB: inDB,
		}
		if inDB && !sp.Secret {
			it.Value = v
		}
		out = append(out, it)
	}
	return out
}

func isString(v any) bool { _, ok := v.(string); return ok }

type fieldMsg struct {
	Message string `json:"message"`
	Code    string `json:"code,omitempty"`
	Env     string `json:"env,omitempty"`
}

// PATCH /api/admin/plugins/{name}/config  { "config": { "<key>": <nilai>|null, … } }
//
// Mengubah pengaturan NON-rahasia di _plugins.config; hanya kunci yang dikirim yang berubah, null
// (atau teks kosong) menghapus. Tiap isian divalidasi terhadap skema plugin dan semua galat
// dikembalikan sekaligus per field (data.<key>.message). Kunci rahasia ditolak 400 dengan
// data.code = secret_must_be_env dan nama variabel lingkungannya: rahasia hanya dari environment.
// Kunci yang tidak dikenal ditolak. Dicatat di _logs (aksi plugin.config) beserta pelaku dan nama
// kunci yang berubah, tanpa nilainya. Hanya berlaku bila kode plugin ada di binary ini.
func (s *Server) updatePluginConfig(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var body struct {
		Config map[string]any `json:"config"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	if body.Config == nil {
		writeError(w, http.StatusBadRequest, "Periksa kembali isian.", map[string]any{"config": fieldMsg{Message: "Wajib berupa objek { kunci: nilai }."}, "code": "validation"})
		return
	}
	ctx := r.Context()
	if s.Plugins == nil || !s.pluginLoaded(name) {
		var exists bool
		_ = s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM _plugins WHERE name = $1)`, name).Scan(&exists)
		if !exists {
			writeError(w, http.StatusNotFound, "Plugin tidak ditemukan.", map[string]any{"code": "plugin_not_found"})
		} else {
			writeError(w, http.StatusConflict, "Kode plugin ini tidak ada di binary server, jadi pengaturannya tidak bisa divalidasi.", map[string]any{"code": "plugin_not_loaded"})
		}
		return
	}

	fields := map[string]any{}
	secretAttempt := false
	set := map[string]any{}
	var del []string
	keys := make([]string, 0, len(body.Config))
	for k := range body.Config {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		sp, ok := s.Plugins.SettingSpec(name, k)
		switch {
		case !ok:
			fields[k] = fieldMsg{Message: "Pengaturan ini tidak dikenal oleh plugin."}
		case sp.Secret:
			secretAttempt = true
			env := sp.EnvName(name)
			fields[k] = fieldMsg{Message: "Rahasia tidak boleh disimpan lewat API. Isi variabel lingkungan " + env + " di server.", Code: "secret_must_be_env", Env: env}
		default:
			v, err := sp.Normalize(body.Config[k])
			switch {
			case err != nil:
				fields[k] = fieldMsg{Message: capitalize(err.Error()) + "."}
			case v == nil && sp.Required:
				if _, inEnv := plugins.EnvSetting(name, k); !inEnv {
					fields[k] = fieldMsg{Message: "Wajib diisi; tidak bisa dikosongkan."}
				} else {
					del = append(del, k)
				}
			case v == nil:
				del = append(del, k)
			default:
				set[k] = v
			}
		}
	}
	if len(fields) > 0 {
		if secretAttempt {
			fields["code"] = "secret_must_be_env"
		} else {
			fields["code"] = "validation"
		}
		msg := "Periksa kembali isian pengaturan plugin."
		if secretAttempt {
			msg = "Ada rahasia di isian: rahasia plugin hanya boleh diisi lewat variabel lingkungan."
		}
		writeError(w, http.StatusBadRequest, msg, fields)
		return
	}

	var changed []string
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var raw []byte
		if err := tx.QueryRow(ctx, `SELECT config FROM _plugins WHERE name = $1 FOR UPDATE`, name).Scan(&raw); err != nil {
			return err
		}
		cfg := map[string]any{}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return err
		}
		for k, v := range set {
			if !jsonEqual(cfg[k], v) {
				cfg[k] = v
				changed = append(changed, k)
			}
		}
		for _, k := range del {
			if _, ok := cfg[k]; ok {
				delete(cfg, k)
				changed = append(changed, k)
			}
		}
		if len(changed) == 0 {
			return nil
		}
		out, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE _plugins SET config = $2::jsonb, updated_at = now() WHERE name = $1`, name, out)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "Plugin tidak ditemukan.", map[string]any{"code": "plugin_not_found"})
		return
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	sort.Strings(changed)
	if len(changed) > 0 {
		s.logAdmin(r, "plugin.config", name, map[string]any{"plugin": name, "keys": changed})
	}
	item, err := s.pluginItem(ctx, name)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugin": item, "changed": append([]string{}, changed...)})
}

// pluginItem satu plugin lengkap (baris + registri), untuk respons perubahan.
func (s *Server) pluginItem(ctx context.Context, name string) (pluginItem, error) {
	rows, err := s.pluginRows(ctx, s.Pool, name)
	if err != nil || len(rows) != 1 {
		return pluginItem{}, errors.Join(err, errors.New("baris plugin hilang setelah diubah"))
	}
	for _, it := range s.pluginItems(rows) {
		if it.Name == name {
			return it, nil
		}
	}
	return pluginItem{}, errors.New("plugin tidak ditemukan setelah diubah")
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
