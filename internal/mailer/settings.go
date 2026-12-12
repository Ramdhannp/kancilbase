// Package mailer mengirim email transaksional (verifikasi email, reset password) lewat SMTP.
// Konfigurasi non-rahasia ada di _settings; kredensial hanya dari environment.
package mailer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/mail"
	"net/url"
	"strings"
	"text/template"

	"github.com/jackc/pgx/v5"
)

// Kunci _settings.
const (
	KeyAppURL   = "app.url"
	KeyHost     = "smtp.host"
	KeyPort     = "smtp.port"
	KeyTLS      = "smtp.tls"
	KeyFrom     = "smtp.from"
	KeyFromName = "smtp.from_name"

	KeyVerificationSubject = "mail.verification.subject"
	KeyVerificationBody    = "mail.verification.body"
	KeyResetSubject        = "mail.reset.subject"
	KeyResetBody           = "mail.reset.body"
)

// Mode koneksi.
const (
	TLSStartTLS = "starttls" // sambungan polos lalu STARTTLS (port 587); wajib berhasil
	TLSImplicit = "tls"      // TLS sejak awal (port 465)
	TLSNone     = "none"     // tanpa enkripsi: hanya untuk dev (mis. Mailpit)
)

// Environment untuk kredensial.
const (
	EnvUsername = "KANCIL_SMTP_USERNAME"
	EnvPassword = "KANCIL_SMTP_PASSWORD"
)

// Settings konfigurasi non-rahasia.
type Settings struct {
	// AppURL alamat dasar tautan di email (mis. https://app.contoh.id). Tidak pernah diambil dari
	// header Host request, supaya tautan reset tidak bisa diarahkan ke domain lain.
	AppURL    string
	Host      string
	Port      int
	TLS       string
	From      string
	FromName  string
	Templates Templates
}

// Templates teks email yang bisa diubah; kosong = bawaan.
type Templates struct {
	VerificationSubject, VerificationBody string
	ResetSubject, ResetBody               string
}

// Default nilai bawaan.
func Default() Settings { return Settings{Port: 587, TLS: TLSStartTLS} }

// Configured: cukup untuk mengirim email (server, pengirim, dan alamat dasar tautan).
func (s Settings) Configured() bool { return s.Host != "" && s.From != "" && s.AppURL != "" }

// Missing nama setelan yang belum diisi, untuk pesan ke admin.
func (s Settings) Missing() []string {
	var out []string
	for _, c := range []struct{ key, v string }{{KeyHost, s.Host}, {KeyFrom, s.From}, {KeyAppURL, s.AppURL}} {
		if c.v == "" {
			out = append(out, c.key)
		}
	}
	return out
}

// Querier cukup untuk *pgxpool.Pool dan pgx.Tx.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

var allKeys = []string{KeyAppURL, KeyHost, KeyPort, KeyTLS, KeyFrom, KeyFromName,
	KeyVerificationSubject, KeyVerificationBody, KeyResetSubject, KeyResetBody}

// Load membaca setelan dari _settings; yang belum ada memakai nilai bawaan.
func Load(ctx context.Context, db Querier) (Settings, error) {
	s := Default()
	rows, err := db.Query(ctx, `SELECT key, value FROM _settings WHERE key = ANY($1)`, allKeys)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var raw []byte
		if err := rows.Scan(&key, &raw); err != nil {
			return s, err
		}
		var v any
		if json.Unmarshal(raw, &v) != nil {
			continue
		}
		str, _ := v.(string)
		switch key {
		case KeyAppURL:
			s.AppURL = strings.TrimRight(str, "/")
		case KeyHost:
			s.Host = str
		case KeyPort:
			if n, ok := v.(float64); ok && n == float64(int(n)) {
				s.Port = int(n)
			}
		case KeyTLS:
			if str != "" {
				s.TLS = str
			}
		case KeyFrom:
			s.From = str
		case KeyFromName:
			s.FromName = str
		case KeyVerificationSubject:
			s.Templates.VerificationSubject = str
		case KeyVerificationBody:
			s.Templates.VerificationBody = str
		case KeyResetSubject:
			s.Templates.ResetSubject = str
		case KeyResetBody:
			s.Templates.ResetBody = str
		}
	}
	return s, rows.Err()
}

// ValidationError galat isian setelan (field = kunci JSON di API).
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

func bad(field, format string, args ...any) error {
	return &ValidationError{Field: field, Message: fmt.Sprintf(format, args...)}
}

// maxTemplateLen batas teks template supaya _settings tidak dipakai untuk menyimpan data besar.
const maxTemplateLen = 8000

// Validate memeriksa isian. Nilai kosong untuk host/from/appUrl dibolehkan (= email dimatikan).
func (s Settings) Validate() error {
	if s.Host != "" && (len(s.Host) > 253 || strings.ContainsAny(s.Host, " \t\r\n/@:")) {
		return bad("host", "Host SMTP tidak valid: tulis nama server saja, tanpa skema atau port.")
	}
	if s.Port < 1 || s.Port > 65535 {
		return bad("port", "Port harus antara 1 dan 65535.")
	}
	switch s.TLS {
	case TLSStartTLS, TLSImplicit, TLSNone:
	default:
		return bad("tls", "Mode koneksi harus starttls, tls, atau none.")
	}
	if s.From != "" {
		a, err := mail.ParseAddress(s.From)
		if err != nil || a.Address != s.From {
			return bad("from", "Alamat pengirim harus berupa satu alamat email, mis. no-reply@contoh.id.")
		}
	}
	if strings.ContainsAny(s.FromName, "\r\n") || len(s.FromName) > 100 {
		return bad("fromName", "Nama pengirim maksimal 100 karakter dan satu baris.")
	}
	if s.AppURL != "" {
		u, err := url.Parse(s.AppURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return bad("appUrl", "Alamat aplikasi harus berupa URL http(s) tanpa kredensial, query, atau fragment.")
		}
	}
	for field, t := range map[string]string{
		"verificationSubject": s.Templates.VerificationSubject, "verificationBody": s.Templates.VerificationBody,
		"resetSubject": s.Templates.ResetSubject, "resetBody": s.Templates.ResetBody,
	} {
		if len(t) > maxTemplateLen {
			return bad(field, "Template maksimal %d karakter.", maxTemplateLen)
		}
		if t == "" {
			continue
		}
		if _, err := template.New(field).Option("missingkey=error").Parse(t); err != nil {
			return bad(field, "Template tidak valid: %v", err)
		}
		// Uji render dengan data contoh: variabel salah ketik ketahuan sekarang, bukan saat pengguna menunggu email.
		const sampleLink = "https://contoh.invalid/tautan-uji"
		out, err := execute(t, Data{Email: "uji@contoh.id", Link: sampleLink, ExpiresIn: "1 jam"})
		if err != nil {
			return bad(field, "Template tidak bisa dirender: %v. Variabel yang tersedia: {{.Email}}, {{.Link}}, {{.ExpiresIn}}.", err)
		}
		if strings.HasSuffix(field, "Body") && !strings.Contains(out, sampleLink) {
			return bad(field, "Isi email harus memuat {{.Link}} supaya penerima mendapat tautannya.")
		}
	}
	return nil
}

// Save menyimpan semua setelan (nilai bawaan template yang kosong dihapus, bukan disimpan).
func Save(ctx context.Context, tx pgx.Tx, s Settings) error {
	for k, v := range map[string]any{
		KeyAppURL: s.AppURL, KeyHost: s.Host, KeyPort: s.Port, KeyTLS: s.TLS, KeyFrom: s.From, KeyFromName: s.FromName,
	} {
		raw, _ := json.Marshal(v)
		if _, err := tx.Exec(ctx, `INSERT INTO _settings (key, value, updated_at) VALUES ($1, $2, now())
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, k, raw); err != nil {
			return err
		}
	}
	for k, v := range map[string]string{
		KeyVerificationSubject: s.Templates.VerificationSubject, KeyVerificationBody: s.Templates.VerificationBody,
		KeyResetSubject: s.Templates.ResetSubject, KeyResetBody: s.Templates.ResetBody,
	} {
		if v == "" {
			if _, err := tx.Exec(ctx, `DELETE FROM _settings WHERE key = $1`, k); err != nil {
				return err
			}
			continue
		}
		raw, _ := json.Marshal(v)
		if _, err := tx.Exec(ctx, `INSERT INTO _settings (key, value, updated_at) VALUES ($1, $2, now())
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, k, raw); err != nil {
			return err
		}
	}
	return nil
}
