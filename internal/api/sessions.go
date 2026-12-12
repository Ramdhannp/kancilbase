package api

import (
	"net/http"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/records"
)

// sessionInfo bentuk sesi di respons: tanpa hash token, hanya konteks perangkat dan waktu.
func sessionInfo(sess *auth.Session, currentID string) map[string]any {
	last := sess.CreatedAt
	if sess.LastRefreshedAt != nil {
		last = *sess.LastRefreshedAt
	}
	return map[string]any{
		"id":           sess.ID,
		"userAgent":    sess.UserAgent,
		"ip":           sess.IP,
		"createdAt":    sess.CreatedAt,
		"lastActiveAt": last,
		"expiresAt":    sess.ExpiresAt,
		"current":      sess.ID == currentID,
	}
}

// callerSession sesi pemanggil untuk collection auth pada path. Tanpa login atau login dari
// collection lain dibalas 401 (kelola sesi hanya untuk akunnya sendiri).
func (s *Server) callerSession(w http.ResponseWriter, r *http.Request) (*auth.Session, bool) {
	c, ok := s.authCollection(w, r)
	if !ok {
		return nil, false
	}
	name := auth.SuperusersCollection
	if c != nil {
		name = c.Name
	}
	id := s.identity(r)
	if id.err != nil {
		writeUnauthorized(w, errUnauthorized.Error(), id.reason)
		return nil, false
	}
	if id.session == nil || id.session.Collection != name {
		writeUnauthorized(w, errUnauthorized.Error(), "")
		return nil, false
	}
	return id.session, true
}

// GET /api/collections/{collection}/sessions
//
// Sesi aktif milik akun yang sedang login (collection auth atau _superusers); "current" menandai
// sesi yang dipakai request ini.
func (s *Server) listOwnSessions(w http.ResponseWriter, r *http.Request) {
	me, ok := s.callerSession(w, r)
	if !ok {
		return
	}
	list, err := auth.ListActive(r.Context(), s.Pool, me.Collection, me.RecordID, time.Now())
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeSessionList(w, list, me.ID)
}

// DELETE /api/collections/{collection}/sessions/{id}
//
// Mencabut satu sesi milik sendiri ("keluarkan perangkat ini"). Sesi milik akun lain, yang sudah
// dicabut, atau yang tidak ada dibalas 404 tanpa membedakannya.
func (s *Server) revokeOwnSession(w http.ResponseWriter, r *http.Request) {
	me, ok := s.callerSession(w, r)
	if !ok {
		return
	}
	target := r.PathValue("id")
	reason := auth.RevokeRevoked
	if target == me.ID {
		reason = auth.RevokeLogout
	}
	done, err := auth.RevokeOwned(r.Context(), s.Pool, me.Collection, me.RecordID, target, reason, time.Now())
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	if !done {
		writeError(w, http.StatusNotFound, "Sesi tidak ditemukan.", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DELETE /api/collections/{collection}/sessions
//
// Mencabut semua sesi akun ini kecuali yang dipakai request ini ("keluarkan perangkat lain").
// Untuk keluar dari semua perangkat termasuk yang ini, pakai auth-logout dengan all: true.
func (s *Server) revokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	me, ok := s.callerSession(w, r)
	if !ok {
		return
	}
	n, err := auth.RevokeAll(r.Context(), s.Pool, me.Collection, me.RecordID, me.ID, auth.RevokeRevoked, time.Now())
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": n})
}

// GET /api/admin/sessions?collection=&recordId=
//
// Sesi aktif satu akun (pengguna atau superuser) untuk halaman admin.
func (s *Server) adminListSessions(w http.ResponseWriter, r *http.Request) {
	collection, recordID := r.URL.Query().Get("collection"), r.URL.Query().Get("recordId")
	if collection == "" || !records.IsUUID(recordID) {
		fields := map[string]any{}
		if collection == "" {
			fields["collection"] = map[string]string{"message": "Collection wajib diisi."}
		}
		if !records.IsUUID(recordID) {
			fields["recordId"] = map[string]string{"message": "recordId harus berupa UUID."}
		}
		writeError(w, http.StatusBadRequest, "Periksa kembali parameter.", fields)
		return
	}
	list, err := auth.ListActive(r.Context(), s.Pool, collection, recordID, time.Now())
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeSessionList(w, list, s.sessionID(r))
}

// DELETE /api/admin/sessions/{id}
//
// Superuser mencabut sesi akun mana pun, termasuk superuser lain. 404 bila tidak ada sesi aktif.
func (s *Server) adminRevokeSession(w http.ResponseWriter, r *http.Request) {
	target := r.PathValue("id")
	reason := auth.RevokeRevoked
	if target == s.sessionID(r) {
		reason = auth.RevokeLogout
	}
	n, err := auth.RevokeByID(r.Context(), s.Pool, target, reason, time.Now())
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	if n == 0 {
		writeError(w, http.StatusNotFound, "Sesi tidak ditemukan.", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeSessionList(w http.ResponseWriter, list []*auth.Session, currentID string) {
	items := make([]map[string]any, 0, len(list))
	for _, sess := range list {
		items = append(items, sessionInfo(sess, currentID))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
