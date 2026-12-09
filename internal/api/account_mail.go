package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/mailer"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// Batas permintaan email (verifikasi dan reset): per alamat dan per IP, per instance.
const (
	MailMaxPerEmail = 3
	MailMaxPerIP    = 10
	MailWindow      = 15 * time.Minute
	// mailSendTimeout batas satu pekerjaan kirim di latar belakang (token + SMTP).
	mailSendTimeout = 30 * time.Second
)

func (s *Server) mailLimiters() (perEmail, perIP *auth.LoginLimiter) {
	s.mailLimiterOnce.Do(func() {
		if s.MailLimiter == nil {
			s.MailLimiter = &auth.LoginLimiter{Max: MailMaxPerEmail, Window: MailWindow}
		}
		if s.MailIPLimiter == nil {
			s.MailIPLimiter = &auth.LoginLimiter{Max: MailMaxPerIP, Window: MailWindow}
		}
	})
	return s.MailLimiter, s.MailIPLimiter
}

func (s *Server) testMailLimiter() *auth.LoginLimiter {
	s.mailLimiters()
	s.testLimiterOnce.Do(func() { s.TestMailLimiter = &auth.LoginLimiter{Max: 1, Window: 10 * time.Second} })
	return s.TestMailLimiter
}

func (s *Server) mailSender() mailer.Sender {
	if s.Mailer != nil {
		return s.Mailer
	}
	return &mailer.SMTP{Creds: s.SMTPCredentials}
}

// WaitMail menunggu pengiriman email di latar belakang selesai (untuk shutdown dan tes).
func (s *Server) WaitMail() { s.mailWG.Wait() }

// background menjalankan fn di goroutine dengan context lepas dari request. Permintaan email
// dibalas sebelum akun dicari, jadi waktu respons tidak membocorkan ada tidaknya akun.
func (s *Server) background(fn func(ctx context.Context)) {
	s.mailWG.Add(1)
	go func() {
		defer s.mailWG.Done()
		defer func() {
			if v := recover(); v != nil {
				s.logger().Error("pengiriman email panik", "panic", v)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), mailSendTimeout)
		defer cancel()
		fn(ctx)
	}()
}

// logMail mencatat aksi email di _logs. Alamat email tidak ikut dicatat.
func (s *Server) logMail(ctx context.Context, level, action, collection, recordID, ip string, meta map[string]any) {
	if meta == nil {
		meta = map[string]any{}
	}
	meta["kind"], meta["action"] = "email", action
	data, _ := json.Marshal(meta)
	var rid any
	if recordID != "" {
		rid = recordID
	}
	_, err := s.Pool.Exec(context.WithoutCancel(ctx), `INSERT INTO _logs (level, message, collection, record_id, ip, data)
		VALUES ($1, $2, NULLIF($3, ''), $4::uuid, NULLIF($5, ''), $6)`, level, action, collection, rid, ip, data)
	if err != nil {
		s.logger().Warn("gagal mencatat log email", "action", action, "err", err)
	}
}

func smtpOff(w http.ResponseWriter, st mailer.Settings) {
	writeError(w, http.StatusServiceUnavailable,
		"Email belum diatur di server ini, jadi tautan tidak bisa dikirim.",
		map[string]any{"code": "smtp_not_configured", "missing": st.Missing()})
}

// emailBody membaca {email} dan memvalidasinya (400 dengan galat per field).
func (s *Server) emailBody(w http.ResponseWriter, r *http.Request) (string, bool) {
	var body struct {
		Email string `json:"email"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return "", false
	}
	email := strings.TrimSpace(body.Email)
	switch {
	case email == "":
		writeError(w, http.StatusBadRequest, "Periksa kembali isian form.", map[string]any{"email": map[string]string{"message": "Email wajib diisi."}})
	case !auth.ValidEmail(email):
		writeError(w, http.StatusBadRequest, "Periksa kembali isian form.", map[string]any{"email": map[string]string{"message": "Format email tidak valid."}})
	default:
		return email, true
	}
	return "", false
}

// allowMail menghitung satu permintaan ke pembatas (ada atau tidaknya akun) dan membalas 429
// bila sudah melewati batas.
func (s *Server) allowMail(w http.ResponseWriter, r *http.Request, collection, email string) bool {
	perEmail, perIP := s.mailLimiters()
	now, ip := time.Now(), clientIP(r)
	emailKey := collection + "|" + strings.ToLower(email)
	for _, l := range []struct {
		lim *auth.LoginLimiter
		key string
	}{{perEmail, emailKey}, {perIP, ip}} {
		if ok, retry := l.lim.Allow(l.key, now); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeError(w, http.StatusTooManyRequests, "Terlalu banyak permintaan. Coba lagi dalam "+strconv.Itoa(retry)+" detik.", map[string]any{"retryAfter": retry})
			return false
		}
	}
	perEmail.Fail(emailKey, now)
	perIP.Fail(ip, now)
	return true
}

// link membangun tautan di email dari app.url (bukan dari header Host request).
func link(st mailer.Settings, kind, collection, token string) string {
	route := "verify"
	if kind == mailer.KindReset {
		route = "reset"
	}
	return st.AppURL + "/_/#/auth/" + route + "?token=" + url.QueryEscape(token) + "&collection=" + url.QueryEscape(collection)
}

// deliver membuat token untuk record dan mengirim emailnya.
func (s *Server) deliver(ctx context.Context, st mailer.Settings, kind, collection, recordID, email string) error {
	typ, ttl := auth.TokenVerification, auth.VerificationTTL
	if kind == mailer.KindReset {
		typ, ttl = auth.TokenPasswordReset, auth.PasswordResetTTL
	}
	token, err := auth.IssueToken(ctx, s.Pool, collection, recordID, typ, ttl, time.Now())
	if err != nil {
		return err
	}
	subject, text, err := mailer.Render(st, kind, mailer.Data{Email: email, Link: link(st, kind, collection, token), ExpiresIn: mailer.HumanDuration(ttl)})
	if err != nil {
		return err
	}
	return s.mailSender().Send(ctx, st, mailer.Message{To: email, Subject: subject, Text: text})
}

// POST /api/collections/{collection}/request-verification  { email }
//
// Mengirim ulang email verifikasi. Respons selalu 204 untuk alamat yang valid, ada atau tidaknya
// akun, sudah diverifikasi atau belum. Dibatasi per alamat dan per IP.
func (s *Server) requestVerification(w http.ResponseWriter, r *http.Request) {
	s.requestMail(w, r, mailer.KindVerification)
}

// POST /api/collections/{collection}/request-password-reset  { email }  (juga untuk _superusers)
func (s *Server) requestPasswordReset(w http.ResponseWriter, r *http.Request) {
	s.requestMail(w, r, mailer.KindReset)
}

func (s *Server) requestMail(w http.ResponseWriter, r *http.Request, kind string) {
	c, ok := s.authCollection(w, r)
	if !ok {
		return
	}
	if c == nil && kind == mailer.KindVerification {
		writeError(w, http.StatusNotFound, "Verifikasi email hanya untuk collection auth.", nil)
		return
	}
	email, ok := s.emailBody(w, r)
	if !ok {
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
	name := auth.SuperusersCollection
	if c != nil {
		name = c.Name
	}
	if !s.allowMail(w, r, name, email) {
		return
	}
	ip := clientIP(r)
	s.background(func(ctx context.Context) { s.processMailRequest(ctx, st, kind, name, email, ip) })
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) processMailRequest(ctx context.Context, st mailer.Settings, kind, collection, email, ip string) {
	action := "email.reset_requested"
	q := `SELECT id::text, email FROM ` + schema.Ident(collection) + ` WHERE lower(email) = lower($1)`
	if kind == mailer.KindVerification {
		action = "email.verification_requested"
		q += ` AND verified = false`
	}
	var id, stored string
	err := s.Pool.QueryRow(ctx, q, email).Scan(&id, &stored)
	if errors.Is(err, pgx.ErrNoRows) {
		s.logMail(ctx, "info", action, collection, "", ip, map[string]any{"sent": false})
		return
	}
	if err == nil {
		err = s.deliver(ctx, st, kind, collection, id, stored)
	}
	if err != nil {
		s.logger().Error("gagal mengirim email", "kind", kind, "err", err)
		s.logMail(ctx, "warn", "email.send_failed", collection, id, ip, map[string]any{"for": kind, "reason": mailFailure(err)})
		return
	}
	s.logMail(ctx, "info", action, collection, id, ip, map[string]any{"sent": true})
}

func mailFailure(err error) string {
	var se *mailer.SendError
	if errors.As(err, &se) {
		return se.Stage + ": " + se.Message
	}
	return "error"
}

// queueVerification mengirim email verifikasi setelah pendaftaran (best effort, di latar belakang).
func (s *Server) queueVerification(r *http.Request, c *schema.Collection, rec map[string]any) {
	id, _ := rec["id"].(string)
	email, _ := rec["email"].(string)
	if id == "" || email == "" || rec["verified"] == true {
		return
	}
	st, err := mailer.Load(r.Context(), s.Pool)
	if err != nil || !st.Configured() {
		return
	}
	ip := clientIP(r)
	s.background(func(ctx context.Context) {
		if err := s.deliver(ctx, st, mailer.KindVerification, c.Name, id, email); err != nil {
			s.logger().Error("gagal mengirim email verifikasi", "err", err)
			s.logMail(ctx, "warn", "email.send_failed", c.Name, id, ip, map[string]any{"for": mailer.KindVerification, "reason": mailFailure(err)})
		}
	})
}

// POST /api/collections/{collection}/confirm-verification  { token }  → { email }
func (s *Server) confirmVerification(w http.ResponseWriter, r *http.Request) {
	c, ok := s.authCollection(w, r)
	if !ok {
		return
	}
	if c == nil {
		writeError(w, http.StatusNotFound, "Verifikasi email hanya untuk collection auth.", nil)
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	// Perubahan verified lewat jalur update record yang sama dengan PATCH (hook before/after dan
	// event realtime ikut berjalan) dalam konteks sistem. Token dikonsumsi di transaksi yang sama,
	// sebelum hook, jadi token yang tidak berlaku tidak pernah memicu hook.
	ctx := r.Context()
	tok, err := auth.LookupToken(ctx, s.Pool, c.Name, auth.TokenVerification, body.Token)
	var rec records.Record
	if err == nil {
		rec, err = s.Records.UpdateSystem(ctx, c, tok.RecordID, map[string]any{"verified": true}, func(ctx context.Context, tx pgx.Tx) error {
			t, err := auth.ConsumeToken(ctx, tx, c.Name, auth.TokenVerification, body.Token, time.Now())
			if err != nil {
				return err
			}
			if t.RecordID != tok.RecordID {
				return auth.ErrMailTokenInvalid
			}
			return nil
		})
		if errors.Is(err, records.ErrNotFound) {
			err = auth.ErrMailTokenInvalid // akun sudah dihapus
		}
	}
	email, _ := rec["email"].(string)
	if errors.Is(err, auth.ErrMailTokenInvalid) {
		writeError(w, http.StatusBadRequest, "Tautan verifikasi tidak berlaku lagi. Minta tautan baru.", map[string]any{"code": "invalid_token"})
		return
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"email": email, "verified": true})
}

// POST /api/collections/{collection}/confirm-password-reset  { token, password, passwordConfirm }  → { email }
//
// Mengganti password, menandai token terpakai, dan mencabut SEMUA sesi akun itu (alasan
// password_changed). Email terverifikasi pada collection auth, karena tautan sampai ke kotak
// masuknya.
func (s *Server) confirmPasswordReset(w http.ResponseWriter, r *http.Request) {
	c, ok := s.authCollection(w, r)
	if !ok {
		return
	}
	name := auth.SuperusersCollection
	if c != nil {
		name = c.Name
	}
	var body struct {
		Token           string  `json:"token"`
		Password        string  `json:"password"`
		PasswordConfirm *string `json:"passwordConfirm"`
		Confirm         *string `json:"confirm"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	invalid := func() {
		writeError(w, http.StatusBadRequest, "Tautan reset tidak berlaku lagi. Minta tautan baru.", map[string]any{"code": "invalid_token"})
	}
	ctx, now := r.Context(), time.Now()
	t, err := auth.LookupToken(ctx, s.Pool, name, auth.TokenPasswordReset, body.Token)
	if err != nil && !errors.Is(err, auth.ErrMailTokenInvalid) {
		s.handleError(w, r, err)
		return
	}
	if err != nil || t.State(now) != auth.TokenValid {
		invalid()
		return
	}
	var email string
	if err := s.Pool.QueryRow(ctx, `SELECT email FROM `+schema.Ident(name)+` WHERE id::text = $1`, t.RecordID).Scan(&email); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			invalid()
			return
		}
		s.handleError(w, r, err)
		return
	}
	fields := map[string]any{}
	confirm := body.PasswordConfirm
	if confirm == nil {
		confirm = body.Confirm
	}
	if issues := auth.PasswordIssues(body.Password, email); len(issues) > 0 {
		fields["password"] = map[string]string{"message": issues[0]}
	} else if confirm != nil && *confirm != body.Password {
		fields["passwordConfirm"] = map[string]string{"message": "Konfirmasi password tidak sama."}
	}
	if len(fields) > 0 {
		fields["code"] = "validation"
		writeError(w, http.StatusBadRequest, "Periksa kembali isian form.", fields)
		return
	}
	hash, err := auth.HashPassword(body.Password)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := auth.ConsumeToken(ctx, tx, name, auth.TokenPasswordReset, body.Token, now); err != nil {
			return err
		}
		set := `password_hash = $2, updated_at = now()`
		if c != nil {
			set += `, verified = true`
		}
		if _, err := tx.Exec(ctx, `UPDATE `+schema.Ident(name)+` SET `+set+` WHERE id::text = $1`, t.RecordID, hash); err != nil {
			return err
		}
		_, err := auth.RevokeAll(ctx, tx, name, t.RecordID, "", auth.RevokePasswordChanged, now)
		return err
	})
	if errors.Is(err, auth.ErrMailTokenInvalid) { // dipakai bersamaan oleh permintaan lain
		invalid()
		return
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	s.logMail(ctx, "info", "password.reset", name, t.RecordID, clientIP(r), nil)
	writeJSON(w, http.StatusOK, map[string]any{"email": email})
}

// POST /api/collections/{collection}/inspect-token  { type, token }
//
// Memeriksa token sebelum form ditampilkan: state valid | expired | used | invalid. Email hanya
// ikut untuk token yang masih berlaku (pemegang token memang menerimanya lewat email).
func (s *Server) inspectToken(w http.ResponseWriter, r *http.Request) {
	c, ok := s.authCollection(w, r)
	if !ok {
		return
	}
	name := auth.SuperusersCollection
	if c != nil {
		name = c.Name
	}
	var body struct {
		Type  string `json:"type"`
		Token string `json:"token"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	if body.Type != auth.TokenVerification && body.Type != auth.TokenPasswordReset {
		writeError(w, http.StatusBadRequest, "Periksa kembali isian form.", map[string]any{"type": map[string]string{"message": "Jenis token harus verification atau password_reset."}})
		return
	}
	t, err := auth.LookupToken(r.Context(), s.Pool, name, body.Type, body.Token)
	if errors.Is(err, auth.ErrMailTokenInvalid) {
		writeJSON(w, http.StatusOK, map[string]any{"state": auth.TokenUnknown})
		return
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	out := map[string]any{"state": t.State(time.Now())}
	if out["state"] == auth.TokenValid {
		var email string
		if err := s.Pool.QueryRow(r.Context(), `SELECT email FROM `+schema.Ident(name)+` WHERE id::text = $1`, t.RecordID).Scan(&email); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"state": auth.TokenUnknown})
			return
		}
		out["email"], out["expiresAt"] = email, t.ExpiresAt
	}
	writeJSON(w, http.StatusOK, out)
}
