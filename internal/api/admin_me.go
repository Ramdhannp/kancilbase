package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ramdhannp/kancilbase/internal/auth"
)

// PATCH /api/admin/me  { currentPassword, newPassword?, newPasswordConfirm?, email? }
//
// Superuser mengelola akunnya sendiri. currentPassword WAJIB untuk setiap perubahan: password lama
// untuk ganti password, password untuk ganti email. Ganti password mencabut semua sesi superuser
// ini kecuali sesi yang dipakai request (alasan password_changed). Ganti email tidak mencabut sesi.
// Password baru tunduk pada kebijakan yang sama dengan setup (auth.PasswordIssues) dan tidak boleh
// sama dengan password lama. Password lama yang salah dibatasi laju (per superuser dan per IP).
// Dicatat di _logs (aksi me.update) beserta pelaku; isian tidak pernah dicatat.
func (s *Server) updateMe(w http.ResponseWriter, r *http.Request) {
	id := s.identity(r)
	if id.superuser == nil {
		writeError(w, http.StatusUnauthorized, "Butuh sesi login superuser untuk mengubah akun sendiri.", nil)
		return
	}
	var body struct {
		CurrentPassword    string  `json:"currentPassword"`
		NewPassword        *string `json:"newPassword"`
		NewPasswordConfirm *string `json:"newPasswordConfirm"`
		Email              *string `json:"email"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	fields := map[string]any{}
	bad := func(field, msg string) { fields[field] = map[string]string{"message": msg} }
	if body.NewPassword == nil && body.Email == nil {
		bad("newPassword", "Isi newPassword atau email yang ingin diubah.")
	}
	if body.CurrentPassword == "" {
		bad("currentPassword", "Password saat ini wajib diisi.")
	}
	var newEmail string
	if body.Email != nil {
		newEmail = strings.ToLower(strings.TrimSpace(*body.Email))
		switch {
		case newEmail == "":
			bad("email", "Email wajib diisi.")
		case !auth.ValidEmail(newEmail):
			bad("email", "Format email tidak valid.")
		}
	}
	if len(fields) > 0 {
		writeError(w, http.StatusBadRequest, "Periksa kembali isian form.", fields)
		return
	}

	ctx, now := r.Context(), time.Now()
	self := id.superuser.RecordID
	lim, ipLim := s.loginLimiter(), s.ipLimiter()
	key, ipKey := "me|"+self, "me-ip|"+clientIP(r)
	for _, k := range []struct {
		l   *auth.LoginLimiter
		key string
	}{{lim, key}, {ipLim, ipKey}} {
		if ok, retry := k.l.Allow(k.key, now); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeError(w, http.StatusTooManyRequests, "Terlalu banyak percobaan. Coba lagi dalam "+strconv.Itoa(retry)+" detik.", map[string]any{"retryAfter": retry})
			return
		}
	}

	var changed []string
	var revoked int64
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var curEmail, hash string
		if err := tx.QueryRow(ctx, `SELECT email, password_hash FROM _superusers WHERE id::text = $1 FOR UPDATE`, self).Scan(&curEmail, &hash); err != nil {
			return err
		}
		if ok, _ := auth.VerifyPassword(body.CurrentPassword, hash); !ok {
			return errWrongCurrentPassword
		}
		set, args := []string{"updated_at = now()"}, []any{self}
		if body.Email != nil && newEmail != curEmail {
			args = append(args, newEmail)
			set = append(set, "email = $"+strconv.Itoa(len(args)))
			changed = append(changed, "email")
		}
		if body.NewPassword != nil {
			pw := *body.NewPassword
			emailForPolicy := curEmail
			if newEmail != "" {
				emailForPolicy = newEmail
			}
			if issues := auth.PasswordIssues(pw, emailForPolicy); len(issues) > 0 {
				return fieldError{"newPassword", issues[0]}
			}
			if body.NewPasswordConfirm != nil && *body.NewPasswordConfirm != pw {
				return fieldError{"newPasswordConfirm", "Konfirmasi password tidak sama."}
			}
			if same, _ := auth.VerifyPassword(pw, hash); same {
				return fieldError{"newPassword", "Password baru tidak boleh sama dengan password lama."}
			}
			h, err := auth.HashPassword(pw)
			if err != nil {
				return err
			}
			args = append(args, h)
			set = append(set, "password_hash = $"+strconv.Itoa(len(args)))
			changed = append(changed, "password")
		}
		if len(changed) == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE _superusers SET `+strings.Join(set, ", ")+` WHERE id::text = $1`, args...); err != nil {
			return err
		}
		if body.NewPassword != nil {
			n, err := auth.RevokeAll(ctx, tx, auth.SuperusersCollection, self, id.session.ID, auth.RevokePasswordChanged, now)
			if err != nil {
				return err
			}
			revoked = n
		}
		return nil
	})
	var fe fieldError
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, errWrongCurrentPassword):
		lim.Fail(key, now)
		ipLim.Fail(ipKey, now)
		s.logAdmin(r, "me.update_denied", self, map[string]any{"reason": "wrong_password"})
		writeError(w, http.StatusBadRequest, "Periksa kembali isian form.", map[string]any{"currentPassword": map[string]string{"message": "Password saat ini salah."}})
		return
	case errors.As(err, &fe):
		writeError(w, http.StatusBadRequest, "Periksa kembali isian form.", map[string]any{fe.field: map[string]string{"message": fe.msg}})
		return
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		writeError(w, http.StatusBadRequest, "Periksa kembali isian form.", map[string]any{"email": map[string]string{"message": auth.ErrEmailTaken.Error()}})
		return
	case err != nil:
		s.handleError(w, r, err)
		return
	}
	lim.Reset(key)
	if len(changed) > 0 {
		s.logAdmin(r, "me.update", self, map[string]any{"changed": changed, "sessionsRevoked": revoked})
	}
	rec, err := s.accountRecord(ctx, nil, self)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	rec["changed"], rec["sessionsRevoked"] = append([]string{}, changed...), revoked
	writeJSON(w, http.StatusOK, rec)
}

var errWrongCurrentPassword = errors.New("password saat ini salah")

type fieldError struct{ field, msg string }

func (e fieldError) Error() string { return e.field + ": " + e.msg }
