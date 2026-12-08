package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
)

// logAdmin mencatat aksi pengelolaan admin di _logs dengan pelaku sesi yang dipakai. Email target
// tidak ikut dicatat; id-nya cukup.
func (s *Server) logAdmin(r *http.Request, action, targetID string, meta map[string]any) {
	if meta == nil {
		meta = map[string]any{}
	}
	meta["kind"], meta["action"], meta["target"] = "admin", action, targetID
	data, _ := json.Marshal(meta)
	var actorCol, actorID any
	if id := s.identity(r); id.session != nil {
		actorCol, actorID = id.session.Collection, id.session.RecordID
	}
	_, err := s.Pool.Exec(context.WithoutCancel(r.Context()), `INSERT INTO _logs (level, message, actor_collection, actor_id, method, path, ip, data)
		VALUES ('info', $1, $2, $3::uuid, $4, $5, $6, $7)`, action, actorCol, actorID, r.Method, r.URL.Path, clientIP(r), data)
	if err != nil {
		s.logger().Warn("gagal mencatat log admin", "action", action, "err", err)
	}
}

// GET /api/admin/superusers → { items: [{ id, email, createdAt, current }] }
func (s *Server) listSuperusers(w http.ResponseWriter, r *http.Request) {
	list, err := auth.ListSuperusers(r.Context(), s.Pool)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	me := ""
	if id := s.identity(r); id.session != nil && id.session.Collection == auth.SuperusersCollection {
		me = id.session.RecordID
	}
	items := make([]map[string]any, 0, len(list))
	for _, u := range list {
		items = append(items, map[string]any{"id": u.ID, "email": u.Email, "createdAt": u.CreatedAt, "current": u.ID == me})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// POST /api/admin/superusers  { email, password, confirm }
//
// Superuser tambahan. Aturan email dan password sama dengan halaman setup.
func (s *Server) createSuperuser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email           string  `json:"email"`
		Password        string  `json:"password"`
		Confirm         *string `json:"confirm"`
		PasswordConfirm *string `json:"passwordConfirm"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	email := strings.ToLower(strings.TrimSpace(body.Email))
	fields := map[string]any{}
	switch {
	case email == "":
		fields["email"] = map[string]string{"message": "Email wajib diisi."}
	case !auth.ValidEmail(email):
		fields["email"] = map[string]string{"message": "Format email tidak valid."}
	}
	confirm := body.Confirm
	if confirm == nil {
		confirm = body.PasswordConfirm
	}
	if issues := auth.PasswordIssues(body.Password, email); len(issues) > 0 {
		fields["password"] = map[string]string{"message": issues[0]}
	} else if confirm != nil && *confirm != body.Password {
		fields["confirm"] = map[string]string{"message": "Konfirmasi password tidak sama."}
	}
	if len(fields) > 0 {
		writeError(w, http.StatusBadRequest, "Periksa kembali isian form.", fields)
		return
	}
	id, err := auth.CreateSuperuser(r.Context(), s.Pool, email, body.Password, false)
	if errors.Is(err, auth.ErrEmailTaken) {
		writeError(w, http.StatusBadRequest, "Periksa kembali isian form.", map[string]any{"email": map[string]string{"message": "Email ini sudah menjadi superuser."}})
		return
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	s.logAdmin(r, "superuser.create", id, nil)
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "email": email, "createdAt": time.Now().UTC()})
}

// DELETE /api/admin/superusers/{id}
//
// Menghapus superuser beserta semua sesinya. Superuser terakhir tidak bisa dihapus (409
// last_superuser); menghapus diri sendiri boleh selama masih ada yang lain, dan sesinya langsung
// mati.
func (s *Server) deleteSuperuser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, err := auth.DeleteSuperuser(r.Context(), s.Pool, id)
	switch {
	case errors.Is(err, auth.ErrSuperuserNotFound):
		writeError(w, http.StatusNotFound, err.Error(), nil)
		return
	case errors.Is(err, auth.ErrLastSuperuser):
		writeError(w, http.StatusConflict, err.Error(), map[string]any{"code": "last_superuser"})
		return
	case err != nil:
		s.handleError(w, r, err)
		return
	}
	self := false
	if cur := s.identity(r); cur.session != nil && cur.session.RecordID == id {
		self = true
	}
	s.logAdmin(r, "superuser.delete", id, map[string]any{"self": self})
	w.WriteHeader(http.StatusNoContent)
}
