package otpwhatsapp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ProviderConfig pengaturan yang diteruskan ke adapter provider.
type ProviderConfig struct {
	// APIKey kunci dari dashboard provider (Twilio: "AccountSID:AuthToken").
	APIKey string
	// Sender nomor/pengirim terdaftar (Twilio WhatsApp wajib; lainnya diabaikan).
	Sender string
	// BaseURL alamat dasar API, bila provider punya server per akun (Wablas). Kosong = bawaan adapter.
	BaseURL string
}

// Provider adalah adapter gateway WhatsApp. Adapter bawaan: fonnte, wablas, twilio. Adapter baru
// dipasang lewat Options.Providers tanpa mengubah plugin.
//
// Send mengirim teks ke nomor E.164 (mis. +628123456789). Galat yang dikembalikan disimpan di log
// dan dicatat server, jadi TIDAK BOLEH memuat kunci API, nomor, atau isi pesan (kode OTP).
type Provider interface {
	Send(ctx context.Context, cfg ProviderConfig, to, message string) error
}

const maxProviderBody = 1 << 20

func noRedirectClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		// Header Authorization membawa kunci API: jangan pernah diikutkan ke alamat lain.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// do mengirim request dan mengembalikan status + isi (dibatasi). Galat transport diganti pesan
// generik karena url.Error memuat URL lengkap (bisa memuat SID akun).
func do(client *http.Client, req *http.Request, who string) (int, []byte, error) {
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%s: tidak dapat menghubungi provider", who)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, maxProviderBody))
	return resp.StatusCode, b, nil
}

func digits(e164 string) string { return strings.TrimPrefix(e164, "+") }

// ---- Fonnte ----

// Fonnte adapter https://fonnte.com: POST /send, kunci di header Authorization.
type Fonnte struct {
	Client  *http.Client
	BaseURL string // kosong = https://api.fonnte.com
}

func (f Fonnte) Send(ctx context.Context, cfg ProviderConfig, to, message string) error {
	base := f.BaseURL
	if base == "" {
		base = "https://api.fonnte.com"
	}
	form := url.Values{"target": {digits(to)}, "message": {message}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/send", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", cfg.APIKey)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := f.Client
	if client == nil {
		client = noRedirectClient()
	}
	status, body, err := do(client, req, "fonnte")
	if err != nil {
		return err
	}
	return statusFlag("fonnte", status, body)
}

// statusFlag Fonnte dan Wablas membalas 200 dengan {"status": true|false}; false = ditolak.
func statusFlag(who string, status int, body []byte) error {
	if status < 200 || status >= 300 {
		return fmt.Errorf("%s: provider membalas status %d", who, status)
	}
	var r struct {
		Status json.RawMessage `json:"status"`
	}
	if err := json.Unmarshal(body, &r); err != nil || string(bytes.TrimSpace(r.Status)) != "true" {
		return fmt.Errorf("%s: provider menolak pesan", who)
	}
	return nil
}

// ---- Wablas ----

// Wablas adapter https://wablas.com: POST /api/send-message; server berbeda per akun (BaseURL).
type Wablas struct {
	Client *http.Client
}

const wablasDefaultBase = "https://console.wablas.com"

func (w Wablas) Send(ctx context.Context, cfg ProviderConfig, to, message string) error {
	base := cfg.BaseURL
	if base == "" {
		base = wablasDefaultBase
	}
	payload, _ := json.Marshal(map[string]string{"phone": digits(to), "message": message})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/api/send-message", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	client := w.Client
	if client == nil {
		client = noRedirectClient()
	}
	status, body, err := do(client, req, "wablas")
	if err != nil {
		return err
	}
	return statusFlag("wablas", status, body)
}

// ---- Twilio ----

// Twilio adapter Twilio WhatsApp: POST /2010-04-01/Accounts/<SID>/Messages.json. APIKey berbentuk
// "AccountSID:AuthToken"; Sender nomor WhatsApp Twilio (E.164).
type Twilio struct {
	Client  *http.Client
	BaseURL string // kosong = https://api.twilio.com
}

func (t Twilio) Send(ctx context.Context, cfg ProviderConfig, to, message string) error {
	sid, token, ok := strings.Cut(cfg.APIKey, ":")
	if !ok || sid == "" || token == "" || cfg.Sender == "" {
		return fmt.Errorf("twilio: kunci API (SID:Token) atau pengirim belum lengkap")
	}
	base := t.BaseURL
	if base == "" {
		base = "https://api.twilio.com"
	}
	form := url.Values{"To": {"whatsapp:" + to}, "From": {"whatsapp:" + cfg.Sender}, "Body": {message}}
	u := strings.TrimRight(base, "/") + "/2010-04-01/Accounts/" + url.PathEscape(sid) + "/Messages.json"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.SetBasicAuth(sid, token)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := t.Client
	if client == nil {
		client = noRedirectClient()
	}
	status, body, err := do(client, req, "twilio")
	if err != nil {
		return err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return fmt.Errorf("twilio: provider membalas status %d", status)
	}
	var r struct {
		SID string `json:"sid"`
	}
	if err := json.Unmarshal(body, &r); err != nil || r.SID == "" {
		return fmt.Errorf("twilio: balasan provider tidak dikenali")
	}
	return nil
}
