package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/config"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

func (s *Server) migrationsDir() string {
	switch {
	case s.Config != nil && s.Config.MigrationsDir != "":
		return s.Config.MigrationsDir
	case s.MigrationsDir != "":
		return s.MigrationsDir
	}
	return config.DefaultMigrationsDir
}

// userMigrations membaca file migrasi dari folder migrasi (kosong bila folder belum ada).
func (s *Server) userMigrations() ([]migrate.Migration, error) {
	return config.ReadMigrations(s.migrationsDir())
}

// schemaSettings adalah pengaturan skema yang berlaku. Mode lingkungan dan folder migrasi
// diatur lewat flag, env, atau kancil.json; hanya izin perubahan skema di production yang
// bisa diubah dari admin UI.
type schemaSettings struct {
	Env                            string     `json:"env"`
	AllowSchemaChanges             bool       `json:"allowSchemaChanges"`
	AllowSchemaChangesInProduction bool       `json:"allowSchemaChangesInProduction"`
	ChangedAt                      *time.Time `json:"changedAt,omitempty"`
	ChangedBy                      string     `json:"changedBy,omitempty"`
	Reason                         string     `json:"reason,omitempty"`
	UnlockWarnings                 []string   `json:"unlockWarnings"`
	WriteMigrationFiles            bool       `json:"writeMigrationFiles"`
	MigrationsDir                  string     `json:"migrationsDir"`
	MigrationsDirSource            string     `json:"migrationsDirSource"`
	MigrationsDirExists            bool       `json:"migrationsDirExists"`
	MigrationFiles                 int        `json:"migrationFiles"`
	ConfigFile                     string     `json:"configFile,omitempty"`
}

func (s *Server) schemaSettings(r *http.Request) (schemaSettings, error) {
	lock, err := s.Collections.SchemaLock(r.Context())
	if err != nil {
		return schemaSettings{}, err
	}
	out := schemaSettings{
		Env:                            lock.Env,
		AllowSchemaChanges:             lock.Allowed,
		AllowSchemaChangesInProduction: lock.AllowInProduction,
		ChangedAt:                      lock.ChangedAt,
		ChangedBy:                      lock.ChangedBy,
		Reason:                         lock.Reason,
		UnlockWarnings:                 lock.UnlockWarnings,
		WriteMigrationFiles:            s.Collections.Migrations != nil,
		MigrationsDir:                  s.migrationsDir(),
		MigrationsDirSource:            "default",
	}
	if c := s.Config; c != nil {
		out.MigrationsDirSource, out.ConfigFile = c.MigrationsDirSource, c.ConfigFile
	} else if s.MigrationsDir != "" {
		out.MigrationsDirSource = "server"
	}
	if st, err := os.Stat(out.MigrationsDir); err == nil && st.IsDir() {
		out.MigrationsDirExists = true
	}
	migs, err := s.userMigrations()
	if err != nil {
		return schemaSettings{}, err
	}
	out.MigrationFiles = len(migs)
	return out, nil
}

// GET /api/admin/settings/schema — mode lingkungan, kunci skema, dan folder migrasi.
func (s *Server) getSchemaSettings(w http.ResponseWriter, r *http.Request) {
	out, err := s.schemaSettings(r)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// PATCH /api/admin/settings/schema
// body: { "allowSchemaChangesInProduction": true, "confirm": true, "reason": "…" }
// Membuka/mengunci perubahan skema dari admin UI di production (dicatat di _logs beserta
// pelaku, IP, dan alasan). Membuka butuh confirm: true; tanpa itu dijawab 409
// confirmation_required berisi daftar peringatan yang harus diakui. Mengunci kembali tidak
// butuh confirm. Setting lain dibaca dari konfigurasi server dan ditolak di sini.
func (s *Server) updateSchemaSettings(w http.ResponseWriter, r *http.Request) {
	var body map[string]json.RawMessage
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	for k := range body {
		switch k {
		case "allowSchemaChangesInProduction", "confirm", "reason":
		default:
			s.handleError(w, r, &schema.ValidationError{Field: k, Message: "“" + k + "” diatur lewat flag, variabel lingkungan, atau kancil.json, bukan dari admin UI."})
			return
		}
	}
	var allow, confirm bool
	if raw, ok := body["allowSchemaChangesInProduction"]; !ok || json.Unmarshal(raw, &allow) != nil {
		s.handleError(w, r, &schema.ValidationError{Field: "allowSchemaChangesInProduction", Message: "Wajib diisi true atau false."})
		return
	}
	if raw, ok := body["confirm"]; ok && json.Unmarshal(raw, &confirm) != nil {
		s.handleError(w, r, &schema.ValidationError{Field: "confirm", Message: "confirm harus true atau false."})
		return
	}
	actor := s.actor(r)
	if raw, ok := body["reason"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &actor.Reason) != nil {
			s.handleError(w, r, &schema.ValidationError{Field: "reason", Message: "reason harus berupa teks."})
			return
		}
	}
	if _, err := s.Collections.SetAllowInProduction(r.Context(), allow, confirm, actor); err != nil {
		s.handleError(w, r, err)
		return
	}
	s.getSchemaSettings(w, r)
}

// GET /api/admin/migrations?scope=project|system|all — riwayat gabungan folder migrasi dan
// _migrations, satu baris per file terurut nama, dengan status applied|pending|changed|missing.
// Default hanya file proyek; migrasi tabel sistem (ikut binary) hanya muncul dengan
// scope=system atau scope=all dan setiap baris diberi scope.
func (s *Server) listMigrations(w http.ResponseWriter, r *http.Request) {
	scope := r.URL.Query().Get("scope")
	switch scope {
	case "":
		scope = migrate.ScopeProject
	case migrate.ScopeProject, migrate.ScopeSystem, "all":
	default:
		s.handleError(w, r, &schema.ValidationError{Field: "scope", Message: "scope harus project, system, atau all."})
		return
	}
	migs, err := s.userMigrations()
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	all, err := migrate.History(r.Context(), s.Pool, migs)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	items := make([]migrate.HistoryEntry, 0, len(all))
	counts := map[string]int{migrate.StatusApplied: 0, migrate.StatusPending: 0, migrate.StatusChanged: 0, migrate.StatusMissing: 0}
	for _, e := range all {
		if scope != "all" && e.Scope != scope {
			continue
		}
		items = append(items, e)
		counts[e.Status]++
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "counts": counts, "scope": scope, "dir": s.migrationsDir()})
}

// GET /api/admin/migrations/preview — dampak migrasi yang belum dijalankan (dry-run, tanpa
// mengubah apa pun): daftar dampak per file, konflik metadata, dan apakah file akan gagal.
func (s *Server) previewMigrations(w http.ResponseWriter, r *http.Request) {
	migs, err := s.userMigrations()
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	rep, err := migrate.Preview(r.Context(), s.Pool, migs)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

// POST /api/admin/migrations/run  body: { "confirm": ["<file>", …], "force": false }
// Menjalankan migrasi yang belum dijalankan. File destruktif harus disebut di confirm, dan
// konflik metadata butuh force; bila ada yang belum dikonfirmasi, tidak ada file yang
// dijalankan dan responsnya 409 berisi pratinjau file tersebut.
func (s *Server) runMigrations(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirm []string `json:"confirm"`
		Force   bool     `json:"force"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(w, r, &body); err != nil {
			s.handleError(w, r, err)
			return
		}
	}
	migs, err := s.userMigrations()
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	opts := migrate.UpOptions{Confirm: body.Confirm, Force: body.Force, Via: migrate.ViaUI, Env: s.Collections.Mode()}
	if id := s.identity(r); id.session != nil {
		opts.Actor = migrate.Actor{Collection: id.session.Collection, ID: id.session.RecordID}
	}
	ran, err := migrate.UpChecked(r.Context(), s.Pool, migs, opts)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	if len(ran) > 0 {
		s.Collections.Invalidate()
	}
	if ran == nil {
		ran = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ran": ran})
}

// GET /api/admin/migrations/lock — apakah ada migrasi atau perubahan skema yang sedang
// memegang lock, dan sesi mana yang memegangnya.
func (s *Server) migrationLock(w http.ResponseWriter, r *http.Request) {
	h, err := migrate.LockStatus(r.Context(), s.Pool)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"locked": h != nil, "holder": h})
}

// POST /api/admin/migrations/snapshot?dryRun=true — mode dev: tulis file migrasi susulan
// berisi perubahan skema/rule yang belum ada di folder migrasi (mis. file gagal ditulis).
func (s *Server) snapshotMigration(w http.ResponseWriter, r *http.Request) {
	res, err := s.Collections.Snapshot(r.Context(), isDryRun(r))
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// GET /api/admin/migrations/rule-drift — rule di database yang berbeda dari hasil file
// migrasi (mis. diubah langsung di production), beserta siapa yang terakhir mengubahnya.
func (s *Server) ruleDrift(w http.ResponseWriter, r *http.Request) {
	migs, err := s.userMigrations()
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	items, err := s.Collections.RuleDrift(r.Context(), migs)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// RunStartupCheck dijalankan sekali saat server start (setelah migrasi sistem): memeriksa
// file migrasi yang belum dijalankan dan drift rule, menulis peringatan ke log, dan
// menyimpan laporannya untuk admin UI. Tidak pernah menghentikan startup.
func (s *Server) RunStartupCheck(ctx context.Context) *collections.StartupReport {
	migs, err := s.userMigrations()
	opts := collections.StartupOptions{WarnRuleDrift: true}
	if s.Config != nil {
		opts.WarnRuleDrift = s.Config.WarnRuleDrift
	}
	rep := s.Collections.StartupCheck(ctx, migs, opts)
	if err != nil {
		msg := "Gagal membaca folder migrasi " + s.migrationsDir() + ": " + err.Error()
		rep.Warnings = append(rep.Warnings, msg)
		s.logger().Warn(msg)
	}
	s.startupMu.Lock()
	s.startup = rep
	s.startupMu.Unlock()
	return rep
}

// GET /api/admin/migrations/startup-report?refresh=true — peringatan dari pemeriksaan
// startup (file migrasi tertunda, drift rule). refresh=true memeriksa ulang sekarang.
func (s *Server) startupReport(w http.ResponseWriter, r *http.Request) {
	s.startupMu.RLock()
	rep := s.startup
	s.startupMu.RUnlock()
	if rep == nil || r.URL.Query().Get("refresh") == "true" {
		rep = s.RunStartupCheck(r.Context())
	}
	writeJSON(w, http.StatusOK, rep)
}

// POST /api/admin/migrations/export?mode=preview|download|write&format=json|sql
// Mengekspor metadata collection dan rule yang belum ada di folder migrasi menjadi satu file
// migrasi (`kancil migrate snapshot`). preview: hanya isi; download: isi untuk di-commit dan
// dicatat sudah jalan di database ini (bisa di production); write: ditulis ke folder (dev).
// format=sql membalas isi file sebagai lampiran .sql.
func (s *Server) exportMigration(w http.ResponseWriter, r *http.Request) {
	mode := collections.ExportMode(r.URL.Query().Get("mode"))
	if mode == "" {
		mode = collections.ExportPreview
	}
	format := r.URL.Query().Get("format")
	if format != "" && format != "json" && format != "sql" {
		s.handleError(w, r, &schema.ValidationError{Field: "format", Message: "format harus json atau sql."})
		return
	}
	res, err := s.Collections.Export(r.Context(), s.migrationsDir(), mode)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	if format == "sql" {
		if res.Empty {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/sql; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+res.File+`"`)
		_, _ = w.Write([]byte(res.Content))
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// GET /api/admin/settings/schema/export — isi kancil.json dari pengaturan migrasi yang
// sedang berlaku (folder migrasi, penulisan file otomatis, peringatan drift rule).
func (s *Server) exportSchemaSettings(w http.ResponseWriter, r *http.Request) {
	cfg := config.Config{MigrationsDir: s.migrationsDir(), WriteMigrationFiles: s.Collections.Migrations != nil, WarnRuleDrift: true}
	base := ""
	if s.Config != nil {
		cfg = *s.Config
		if s.Config.ConfigFile != "" {
			base = filepath.Dir(s.Config.ConfigFile)
		}
	}
	if base == "" {
		base, _ = os.Getwd()
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+config.DefaultFile+`"`)
	_, _ = w.Write(cfg.FileContent(base))
}
