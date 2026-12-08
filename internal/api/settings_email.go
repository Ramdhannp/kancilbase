package api

import (
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/mailer"
)

func (s *Server) writeEmailSettings(w http.ResponseWriter, st mailer.Settings) {
	d := mailer.Defaults()
	writeJSON(w, http.StatusOK, map[string]any{
		"appUrl": st.AppURL, "host": st.Host, "port": st.Port, "tls": st.TLS, "from": st.From, "fromName": st.FromName,
		"credentialsConfigured": s.SMTPCredentials.Set(),
		"configured":            st.Configured(),
		"missing":               st.Missing(),
		"templates": map[string]any{
			"verificationSubject": st.Templates.VerificationSubject, "verificationBody": st.Templates.VerificationBody,
			"resetSubject": st.Templates.ResetSubject, "resetBody": st.Templates.ResetBody,
		},
		"defaults": map[string]any{
			"verificationSubject": d.VerificationSubject, "verificationBody": d.VerificationBody,
			"resetSubject": d.ResetSubject, "resetBody": d.ResetBody,
		},
		"variables": []string{"{{.Email}}", "{{.Link}}", "{{.ExpiresIn}}"},
	})
}

// GET /api/admin/settings/email
//
// Setelan SMTP non-rahasia dan template. Username/password hanya dilaporkan sudah ada atau belum
// (dari environment), nilainya tidak pernah dikembalikan.
func (s *Server) getEmailSettings(w http.ResponseWriter, r *http.Request) {
	st, err := mailer.Load(r.Context(), s.Pool)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	s.writeEmailSettings(w, st)
}

// PATCH /api/admin/settings/email  { appUrl?, host?, port?, tls?, from?, fromName?, templates? }
//
// Hanya field yang dikirim yang berubah; template "" mengembalikan ke bawaan.
func (s *Server) updateEmailSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AppURL    *string `json:"appUrl"`
		Host      *string `json:"host"`
		Port      *int    `json:"port"`
		TLS       *string `json:"tls"`
		From      *string `json:"from"`
		FromName  *string `json:"fromName"`
		Templates *struct {
			VerificationSubject *string `json:"verificationSubject"`
			VerificationBody    *string `json:"verificationBody"`
			ResetSubject        *string `json:"resetSubject"`
			ResetBody           *string `json:"resetBody"`
		} `json:"templates"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	var saved mailer.Settings
	err := pgx.BeginFunc(r.Context(), s.Pool, func(tx pgx.Tx) error {
		st, err := mailer.Load(r.Context(), tx)
		if err != nil {
			return err
		}
		set := func(dst *string, v *string) {
			if v != nil {
				*dst = strings.TrimSpace(*v)
			}
		}
		set(&st.AppURL, body.AppURL)
		st.AppURL = strings.TrimRight(st.AppURL, "/")
		set(&st.Host, body.Host)
		set(&st.From, body.From)
		set(&st.FromName, body.FromName)
		if body.TLS != nil {
			st.TLS = strings.TrimSpace(*body.TLS)
		}
		if body.Port != nil {
			st.Port = *body.Port
		}
		if t := body.Templates; t != nil {
			// Template tidak di-trim: spasi dan baris kosong di isi email disengaja.
			for dst, v := range map[*string]*string{
				&st.Templates.VerificationSubject: t.VerificationSubject, &st.Templates.VerificationBody: t.VerificationBody,
				&st.Templates.ResetSubject: t.ResetSubject, &st.Templates.ResetBody: t.ResetBody,
			} {
				if v != nil {
					*dst = *v
				}
			}
		}
		if err := st.Validate(); err != nil {
			return err
		}
		saved = st
		return mailer.Save(r.Context(), tx, st)
	})
	var ve *mailer.ValidationError
	if errors.As(err, &ve) {
		writeError(w, http.StatusBadRequest, "Periksa kembali isian form.", map[string]any{ve.Field: map[string]string{"message": ve.Message}})
		return
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	s.writeEmailSettings(w, saved)
}

// POST /api/admin/settings/email/test  { to }
//
// Mengirim email tes dengan setelan tersimpan dan menjawab hasilnya apa adanya (tahap yang
// gagal), supaya salah konfigurasi terlihat di admin, bukan diam-diam saat pengguna mereset
// password. Dicatat sebagai email.test di _logs.
func (s *Server) sendTestEmail(w http.ResponseWriter, r *http.Request) {
	var body struct {
		To string `json:"to"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	to := strings.TrimSpace(body.To)
	if a, err := mail.ParseAddress(to); err != nil || a.Address != to {
		writeError(w, http.StatusBadRequest, "Periksa kembali isian form.", map[string]any{"to": map[string]string{"message": "Alamat tujuan tidak valid."}})
		return
	}
	st, err := mailer.Load(r.Context(), s.Pool)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	if !st.Configured() {
		smtpOff(w, st)
		return
	}
	// Satu email tes per IP per 10 detik agar tombol tidak dipakai membanjiri kotak surat.
	if ok, retry := s.testMailLimiter().Allow(clientIP(r), time.Now()); !ok {
		tooManyAttempts(w, retry)
		return
	}
	s.testMailLimiter().Fail(clientIP(r), time.Now())
	subject, text, _ := mailer.Render(st, mailer.KindTest, mailer.Data{})
	err = s.mailSender().Send(r.Context(), st, mailer.Message{To: to, Subject: subject, Text: text})
	if err != nil {
		var se *mailer.SendError
		msg, stage := "Email tes gagal dikirim.", "send"
		if errors.As(err, &se) {
			msg, stage = se.Message, se.Stage
		}
		s.logMail(r.Context(), "warn", "email.test", "", "", clientIP(r), map[string]any{"ok": false, "stage": stage, "reason": msg})
		writeError(w, http.StatusBadGateway, msg, map[string]any{"code": "smtp_failed", "stage": stage})
		return
	}
	s.logMail(r.Context(), "info", "email.test", "", "", clientIP(r), map[string]any{"ok": true})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
