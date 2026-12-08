package mailer

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// Credentials kredensial SMTP dari environment; boleh kosong untuk relay tanpa autentikasi.
type Credentials struct {
	Username, Password string
}

// Set: username dan password keduanya ada.
func (c Credentials) Set() bool { return c.Username != "" && c.Password != "" }

// Message satu email teks polos.
type Message struct {
	To      string
	Subject string
	Text    string
}

// Sender mengirim email dengan setelan yang diberikan.
type Sender interface {
	Send(ctx context.Context, s Settings, m Message) error
}

// ErrNotConfigured setelan SMTP belum lengkap.
var ErrNotConfigured = errors.New("mailer: SMTP belum diatur")

// SendError kegagalan pengiriman. Message aman ditampilkan ke admin (tanpa kredensial); Cause
// hanya untuk log.
type SendError struct {
	Stage   string // connect | starttls | auth | send
	Message string
	Cause   error
}

func (e *SendError) Error() string { return e.Message }
func (e *SendError) Unwrap() error { return e.Cause }

// SMTP pengirim lewat net/smtp.
type SMTP struct {
	Creds   Credentials
	Timeout time.Duration
	// TLSConfig untuk uji (sertifikat tanda tangan sendiri); nil = bawaan dengan ServerName host.
	TLSConfig *tls.Config
}

const defaultTimeout = 15 * time.Second

// Send membuka satu koneksi per email. Alamat dan subjek yang memuat pemisah baris ditolak
// sebelum menyentuh jaringan (mencegah injeksi header).
func (m *SMTP) Send(ctx context.Context, s Settings, msg Message) error {
	if !s.Configured() {
		return ErrNotConfigured
	}
	to, err := mail.ParseAddress(msg.To)
	if err != nil || strings.ContainsAny(msg.To, "\r\n") {
		return &SendError{Stage: "send", Message: "Alamat tujuan tidak valid.", Cause: err}
	}
	if strings.ContainsAny(msg.Subject, "\r\n") {
		return &SendError{Stage: "send", Message: "Subjek tidak boleh memuat baris baru."}
	}
	timeout := m.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	addr := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	tlsConf := m.TLSConfig
	if tlsConf == nil {
		tlsConf = &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}
	}
	d := net.Dialer{}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return &SendError{Stage: "connect", Message: "Tidak bisa tersambung ke " + addr + ".", Cause: err}
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if s.TLS == TLSImplicit {
		tc := tls.Client(conn, tlsConf)
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return &SendError{Stage: "starttls", Message: "Jabat tangan TLS gagal.", Cause: err}
		}
		conn = tc
	}
	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		_ = conn.Close()
		return &SendError{Stage: "connect", Message: "Server SMTP tidak menjawab dengan benar.", Cause: err}
	}
	defer c.Close()

	if s.TLS == TLSStartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return &SendError{Stage: "starttls", Message: "Server tidak mendukung STARTTLS. Pilih mode koneksi lain, atau none hanya untuk dev."}
		}
		if err := c.StartTLS(tlsConf); err != nil {
			return &SendError{Stage: "starttls", Message: "Jabat tangan STARTTLS gagal.", Cause: err}
		}
	}
	if m.Creds.Set() {
		if ok, _ := c.Extension("AUTH"); !ok {
			return &SendError{Stage: "auth", Message: "Server tidak menawarkan autentikasi, tetapi kredensial SMTP diisi."}
		}
		if err := c.Auth(smtp.PlainAuth("", m.Creds.Username, m.Creds.Password, s.Host)); err != nil {
			if strings.Contains(err.Error(), "unencrypted") {
				return &SendError{Stage: "auth", Message: "Kredensial SMTP tidak dikirim lewat koneksi tanpa enkripsi. Pakai mode starttls atau tls.", Cause: err}
			}
			return &SendError{Stage: "auth", Message: "Login SMTP ditolak. Periksa KANCIL_SMTP_USERNAME dan KANCIL_SMTP_PASSWORD.", Cause: err}
		}
	}
	from := mail.Address{Name: s.FromName, Address: s.From}
	if err := c.Mail(s.From); err != nil {
		return &SendError{Stage: "send", Message: "Server menolak alamat pengirim.", Cause: err}
	}
	if err := c.Rcpt(to.Address); err != nil {
		return &SendError{Stage: "send", Message: "Server menolak alamat tujuan.", Cause: err}
	}
	w, err := c.Data()
	if err != nil {
		return &SendError{Stage: "send", Message: "Server menolak isi email.", Cause: err}
	}
	if _, err := w.Write(build(from, *to, msg, s.Host)); err != nil {
		return &SendError{Stage: "send", Message: "Gagal mengirim isi email.", Cause: err}
	}
	if err := w.Close(); err != nil {
		return &SendError{Stage: "send", Message: "Server menolak email.", Cause: err}
	}
	_ = c.Quit()
	return nil
}

// build menyusun pesan MIME teks polos UTF-8 (quoted-printable).
func build(from, to mail.Address, msg Message, host string) []byte {
	var id [12]byte
	_, _ = rand.Read(id[:])
	var b bytes.Buffer
	h := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, v) }
	h("From", from.String())
	h("To", to.String())
	h("Subject", mime.QEncoding.Encode("utf-8", msg.Subject))
	h("Date", time.Now().UTC().Format(time.RFC1123Z))
	h("Message-ID", "<"+hex.EncodeToString(id[:])+"@"+host+">")
	h("MIME-Version", "1.0")
	h("Content-Type", `text/plain; charset="utf-8"`)
	h("Content-Transfer-Encoding", "quoted-printable")
	b.WriteString("\r\n")
	qp := quotedprintable.NewWriter(&b)
	_, _ = qp.Write([]byte(strings.ReplaceAll(msg.Text, "\r\n", "\n")))
	_ = qp.Close()
	return b.Bytes()
}
