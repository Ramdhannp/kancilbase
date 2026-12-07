package api

import (
	"errors"
	"io/fs"
	"net/http"
	"os"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
)

func (s *Server) migrationsDir() string {
	if s.MigrationsDir == "" {
		return "migrations"
	}
	return s.MigrationsDir
}

// userMigrations membaca file migrasi dari folder migrations/ (kosong bila folder belum ada).
func (s *Server) userMigrations() ([]migrate.Migration, error) {
	migs, err := migrate.FromFS(os.DirFS(s.migrationsDir()), ".", "")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return migs, err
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
	ran, err := migrate.UpChecked(r.Context(), s.Pool, migs, migrate.UpOptions{Confirm: body.Confirm, Force: body.Force})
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
