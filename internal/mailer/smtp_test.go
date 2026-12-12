package mailer

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http/httptest"
	"net/mail"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSMTP server SMTP minimal untuk uji: mencatat pesan yang diterima.
type fakeSMTP struct {
	ln       net.Listener
	tlsConf  *tls.Config
	startTLS bool // menawarkan STARTTLS
	implicit bool // TLS sejak awal
	mu       sync.Mutex
	user     string // bila diisi, wajib AUTH PLAIN dengan pasangan ini (dijaga mu; ubah lewat requireAuth)
	pass     string
	msgs     []fakeMsg
}

type fakeMsg struct {
	from, to, data string
}

func newFakeSMTP(t *testing.T, startTLS, implicit bool) (*fakeSMTP, Settings, *x509.CertPool) {
	t.Helper()
	cert := httptest.NewTLSServer(nil)
	t.Cleanup(cert.Close)
	pool := x509.NewCertPool()
	pool.AddCert(cert.Certificate())
	f := &fakeSMTP{tlsConf: &tls.Config{Certificates: cert.TLS.Certificates}, startTLS: startTLS, implicit: implicit}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if implicit {
		ln = tls.NewListener(ln, f.tlsConf)
	}
	f.ln = ln
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(port)
	mode := TLSNone
	switch {
	case implicit:
		mode = TLSImplicit
	case startTLS:
		mode = TLSStartTLS
	}
	return f, Settings{AppURL: "https://app.contoh.id", Host: host, Port: p, TLS: mode, From: "no-reply@contoh.id", FromName: "KancilBase"}, pool
}

// requireAuth mewajibkan AUTH PLAIN dengan pasangan ini. Aman dipanggil saat server sudah berjalan.
func (f *fakeSMTP) requireAuth(user, pass string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.user, f.pass = user, pass
}

func (f *fakeSMTP) serve(c net.Conn) {
	defer c.Close()
	f.mu.Lock()
	user, pass := f.user, f.pass
	f.mu.Unlock()
	r, w := bufio.NewReader(c), c
	say := func(s string) { _, _ = w.Write([]byte(s + "\r\n")) }
	say("220 fake ESMTP")
	var from, to string
	authed := user == ""
	secure := f.implicit
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.TrimSpace(line)
		up := strings.ToUpper(cmd)
		switch {
		case strings.HasPrefix(up, "EHLO"), strings.HasPrefix(up, "HELO"):
			say("250-fake")
			if f.startTLS && !secure {
				say("250-STARTTLS")
			}
			if user != "" {
				say("250-AUTH PLAIN")
			}
			say("250 8BITMIME")
		case up == "STARTTLS":
			say("220 go ahead")
			tc := tls.Server(c, f.tlsConf)
			if err := tc.Handshake(); err != nil {
				return
			}
			r, w, secure = bufio.NewReader(tc), tc, true
			say = func(s string) { _, _ = w.Write([]byte(s + "\r\n")) }
		case strings.HasPrefix(up, "AUTH PLAIN"):
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(cmd[len("AUTH PLAIN"):]))
			if string(raw) == "\x00"+user+"\x00"+pass {
				authed = true
				say("235 ok")
			} else {
				say("535 bad credentials")
			}
		case strings.HasPrefix(up, "MAIL FROM:"):
			if !authed {
				say("530 auth required")
				continue
			}
			from = strings.Trim(strings.Fields(cmd[len("MAIL FROM:"):])[0], "<> ")
			say("250 ok")
		case strings.HasPrefix(up, "RCPT TO:"):
			to = strings.Trim(cmd[len("RCPT TO:"):], "<> ")
			say("250 ok")
		case up == "DATA":
			say("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			f.mu.Lock()
			f.msgs = append(f.msgs, fakeMsg{from, to, b.String()})
			f.mu.Unlock()
			say("250 queued")
		case up == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (f *fakeSMTP) messages() []fakeMsg {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeMsg(nil), f.msgs...)
}

func TestSMTPSendPlainWithAuth(t *testing.T) {
	f, st, _ := newFakeSMTP(t, false, false)
	f.requireAuth("kancil", "rahasia")
	// PlainAuth menolak koneksi tanpa enkripsi kecuali ke localhost; 127.0.0.1 termasuk.
	st.Host = "localhost"
	m := &SMTP{Creds: Credentials{Username: "kancil", Password: "rahasia"}}
	err := m.Send(context.Background(), st, Message{To: "rani@contoh.id", Subject: "Verifikasi é", Text: "Halo — tautan: https://x.id/a?b=1&c=2\n"})
	if err != nil {
		t.Fatal(err)
	}
	msgs := f.messages()
	if len(msgs) != 1 || msgs[0].from != "no-reply@contoh.id" || msgs[0].to != "rani@contoh.id" {
		t.Fatalf("pesan: %+v", msgs)
	}
	parsed, err := mail.ReadMessage(strings.NewReader(msgs[0].data))
	if err != nil {
		t.Fatal(err)
	}
	subj, _ := (&mime.WordDecoder{}).DecodeHeader(parsed.Header.Get("Subject"))
	if subj != "Verifikasi é" {
		t.Errorf("subjek: %q", subj)
	}
	if !strings.Contains(parsed.Header.Get("From"), "no-reply@contoh.id") || parsed.Header.Get("Message-Id") == "" {
		t.Errorf("header: %v", parsed.Header)
	}
	body := new(strings.Builder)
	buf := make([]byte, 4096)
	qr := quotedprintable.NewReader(parsed.Body)
	n, _ := qr.Read(buf)
	body.Write(buf[:n])
	if !strings.Contains(body.String(), "https://x.id/a?b=1&c=2") || !strings.Contains(body.String(), "—") {
		t.Errorf("isi: %q", body.String())
	}
}

func TestSMTPAuthFailureHidesCredentials(t *testing.T) {
	f, st, _ := newFakeSMTP(t, false, false)
	f.requireAuth("kancil", "rahasia")
	st.Host = "localhost"
	m := &SMTP{Creds: Credentials{Username: "kancil", Password: "salah-total"}}
	err := m.Send(context.Background(), st, Message{To: "rani@contoh.id", Subject: "x", Text: "y"})
	var se *SendError
	if !errors.As(err, &se) || se.Stage != "auth" {
		t.Fatalf("seharusnya gagal di auth: %v", err)
	}
	if strings.Contains(se.Message, "salah-total") || strings.Contains(se.Message, "rahasia") {
		t.Fatalf("pesan membocorkan kredensial: %q", se.Message)
	}
	if len(f.messages()) != 0 {
		t.Fatal("pesan terkirim meski auth gagal")
	}
}

func TestSMTPImplicitTLSAndSTARTTLS(t *testing.T) {
	for name, c := range map[string]struct{ start, implicit bool }{"tls": {false, true}, "starttls": {true, false}} {
		t.Run(name, func(t *testing.T) {
			f, st, pool := newFakeSMTP(t, c.start, c.implicit)
			st.Host = "127.0.0.1"
			m := &SMTP{TLSConfig: &tls.Config{RootCAs: pool, ServerName: "example.com"}}
			if err := m.Send(context.Background(), st, Message{To: "rani@contoh.id", Subject: "x", Text: "y"}); err != nil {
				t.Fatal(err)
			}
			if len(f.messages()) != 1 {
				t.Fatalf("pesan: %d", len(f.messages()))
			}
		})
	}
}

func TestSMTPStartTLSRequiredButMissing(t *testing.T) {
	_, st, _ := newFakeSMTP(t, false, false)
	st.TLS = TLSStartTLS // server tidak menawarkan STARTTLS: jangan turun ke teks polos
	err := (&SMTP{}).Send(context.Background(), st, Message{To: "rani@contoh.id", Subject: "x", Text: "y"})
	var se *SendError
	if !errors.As(err, &se) || se.Stage != "starttls" {
		t.Fatalf("err: %v", err)
	}
}

func TestSMTPRejectsHeaderInjectionAndBadTarget(t *testing.T) {
	f, st, _ := newFakeSMTP(t, false, false)
	m := &SMTP{}
	for name, msg := range map[string]Message{
		"subjek baris baru": {To: "rani@contoh.id", Subject: "x\r\nBcc: jahat@contoh.id", Text: "y"},
		"tujuan baris baru": {To: "rani@contoh.id\r\nBcc: jahat@contoh.id", Subject: "x", Text: "y"},
		"tujuan ngawur":     {To: "bukan-email", Subject: "x", Text: "y"},
	} {
		if err := m.Send(context.Background(), st, msg); err == nil {
			t.Errorf("%s: seharusnya ditolak", name)
		}
	}
	if len(f.messages()) != 0 {
		t.Fatal("ada pesan terkirim")
	}
}

func TestSMTPConnectFailureAndNotConfigured(t *testing.T) {
	st := Settings{AppURL: "https://a.id", Host: "127.0.0.1", Port: 1, TLS: TLSNone, From: "a@b.id"}
	err := (&SMTP{Timeout: 2 * time.Second}).Send(context.Background(), st, Message{To: "rani@contoh.id", Subject: "x", Text: "y"})
	var se *SendError
	if !errors.As(err, &se) || se.Stage != "connect" {
		t.Fatalf("err: %v", err)
	}
	if err := (&SMTP{}).Send(context.Background(), Settings{}, Message{To: "rani@contoh.id"}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err: %v", err)
	}
}
