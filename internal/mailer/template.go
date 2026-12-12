package mailer

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"
	"time"
)

// Jenis email.
const (
	KindVerification = "verification"
	KindReset        = "password_reset"
	KindTest         = "test"
)

// Data variabel template: {{.Email}}, {{.Link}}, {{.ExpiresIn}}.
type Data struct {
	Email     string
	Link      string
	ExpiresIn string
}

const (
	defaultVerificationSubject = "Verifikasi email KancilBase"
	defaultVerificationBody    = "Halo,\n\nKlik tautan berikut untuk memverifikasi email {{.Email}}:\n\n{{.Link}}\n\nTautan berlaku {{.ExpiresIn}}. Jika Anda tidak merasa mendaftar, abaikan email ini.\n"
	defaultResetSubject        = "Reset password KancilBase"
	defaultResetBody           = "Halo,\n\nKami menerima permintaan reset password untuk {{.Email}}. Buka tautan berikut untuk memilih password baru:\n\n{{.Link}}\n\nTautan berlaku {{.ExpiresIn}} dan hanya bisa dipakai sekali. Jika Anda tidak memintanya, abaikan email ini; password Anda tidak berubah.\n"
	testSubject                = "Email tes KancilBase"
	testBody                   = "Ini email tes dari KancilBase. Jika Anda membacanya, pengaturan SMTP sudah benar.\n"
)

// Defaults template bawaan, untuk ditampilkan di admin.
func Defaults() Templates {
	return Templates{VerificationSubject: defaultVerificationSubject, VerificationBody: defaultVerificationBody,
		ResetSubject: defaultResetSubject, ResetBody: defaultResetBody}
}

// Render menyusun subjek dan isi email jenis kind dari setelan (template kustom bila ada).
func Render(s Settings, kind string, d Data) (subject, body string, err error) {
	var subj, text string
	switch kind {
	case KindVerification:
		subj, text = pick(s.Templates.VerificationSubject, defaultVerificationSubject), pick(s.Templates.VerificationBody, defaultVerificationBody)
	case KindReset:
		subj, text = pick(s.Templates.ResetSubject, defaultResetSubject), pick(s.Templates.ResetBody, defaultResetBody)
	case KindTest:
		return testSubject, testBody, nil
	default:
		return "", "", fmt.Errorf("mailer: jenis email %q tidak dikenal", kind)
	}
	if subject, err = execute(subj, d); err != nil {
		return "", "", err
	}
	// Subjek satu baris: pemisah baris dibuang agar tidak bisa menyisipkan header.
	subject = strings.Join(strings.Fields(subject), " ")
	body, err = execute(text, d)
	return subject, body, err
}

func pick(custom, def string) string {
	if strings.TrimSpace(custom) != "" {
		return custom
	}
	return def
}

func execute(src string, d Data) (string, error) {
	t, err := template.New("mail").Option("missingkey=error").Parse(src)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	if err := t.Execute(&b, d); err != nil {
		return "", err
	}
	return b.String(), nil
}

// HumanDuration "24 jam" / "1 jam" / "15 menit" untuk {{.ExpiresIn}}.
func HumanDuration(d time.Duration) string {
	if d >= time.Hour && d%time.Hour == 0 {
		return fmt.Sprintf("%d jam", int(d/time.Hour))
	}
	return fmt.Sprintf("%d menit", int(d.Round(time.Minute)/time.Minute))
}
