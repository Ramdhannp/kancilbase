package mailer

import (
	"strings"
	"testing"
	"time"
)

func TestRenderDefaultsAndCustom(t *testing.T) {
	d := Data{Email: "rani@contoh.id", Link: "https://app.contoh.id/_/#/auth/reset?token=tk_x", ExpiresIn: "1 jam"}
	subj, body, err := Render(Default(), KindReset, d)
	if err != nil || !strings.Contains(body, d.Link) || !strings.Contains(body, "rani@contoh.id") || !strings.Contains(body, "1 jam") || subj == "" {
		t.Fatalf("bawaan: %q %q %v", subj, body, err)
	}
	s := Default()
	s.Templates.ResetSubject = "Halo {{.Email}}\r\nBcc: jahat@contoh.id"
	s.Templates.ResetBody = "Buka {{ .Link }}"
	subj, body, err = Render(s, KindReset, d)
	if err != nil || strings.ContainsAny(subj, "\r\n") || body != "Buka "+d.Link {
		t.Fatalf("kustom: %q %q %v", subj, body, err)
	}
	if _, _, err := Render(Default(), "ngawur", d); err == nil {
		t.Fatal("jenis tak dikenal seharusnya galat")
	}
}

func TestValidate(t *testing.T) {
	ok := Settings{AppURL: "https://app.contoh.id", Host: "smtp.contoh.id", Port: 587, TLS: TLSStartTLS, From: "no-reply@contoh.id"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := Default().Validate(); err != nil {
		t.Fatalf("kosong harus sah (email dimatikan): %v", err)
	}
	cases := map[string]func(*Settings){
		"host":             func(s *Settings) { s.Host = "smtp://x.id:25" },
		"port":             func(s *Settings) { s.Port = 70000 },
		"tls":              func(s *Settings) { s.TLS = "ssl" },
		"from":             func(s *Settings) { s.From = "Kancil <a@b.id>" },
		"fromName":         func(s *Settings) { s.FromName = "a\nb" },
		"appUrl":           func(s *Settings) { s.AppURL = "javascript:alert(1)" },
		"verificationBody": func(s *Settings) { s.Templates.VerificationBody = "tanpa tautan" },
		"resetBody":        func(s *Settings) { s.Templates.ResetBody = "{{.Link" },
		"resetSubject":     func(s *Settings) { s.Templates.ResetSubject = "{{.Tidak}}" },
	}
	for field, mut := range cases {
		s := ok
		mut(&s)
		err := s.Validate()
		ve, isVE := err.(*ValidationError)
		if !isVE || ve.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
	creds := ok
	creds.AppURL = "https://user:pw@app.contoh.id"
	if err := creds.Validate(); err == nil {
		t.Error("app.url dengan kredensial seharusnya ditolak")
	}
}

func TestConfiguredAndMissing(t *testing.T) {
	s := Default()
	if s.Configured() || len(s.Missing()) != 3 {
		t.Fatalf("%v %v", s.Configured(), s.Missing())
	}
	s.Host, s.From, s.AppURL = "h", "a@b.id", "https://a.id"
	if !s.Configured() || len(s.Missing()) != 0 {
		t.Fatal("seharusnya lengkap")
	}
}

func TestHumanDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{24 * time.Hour: "24 jam", time.Hour: "1 jam", 15 * time.Minute: "15 menit"} {
		if got := HumanDuration(d); got != want {
			t.Errorf("%v: %q", d, got)
		}
	}
}
