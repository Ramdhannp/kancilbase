package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

// adapter menyembunyikan perbedaan API tiap produk di balik skenario yang sama. Collection/tabel
// bersama bernama "items" dengan field: title (teks), body (teks), n (angka), published (bool).
type adapter interface {
	// Setup menyiapkan skema, aturan akses ("hanya pengguna login yang boleh list/create"), akun uji, dan seed.
	Setup(ctx context.Context) error
	// Login menukar email+password akun uji dengan token (juga dipakai sebagai skenario auth).
	Login(ctx context.Context) (string, error)
	List(ctx context.Context, tok string) error
	Create(ctx context.Context, tok string, i int) error
	// Subscribe membuka aliran event realtime koleksi "items" dan mengirim isi baris data: sampai ctx selesai.
	Subscribe(ctx context.Context, tok string) (<-chan string, error)
}

var errUnsupported = errors.New("tidak didukung oleh adapter ini")

func newAdapter(c *config) (adapter, error) {
	trim := func(s string) string { return strings.TrimRight(s, "/") }
	c.base = trim(c.base)
	switch c.target {
	case "kancilbase":
		if c.base == "" {
			return nil, errors.New("-base wajib")
		}
		return &pbLike{c: c, kind: "kancilbase"}, nil
	case "pocketbase":
		if c.base == "" {
			return nil, errors.New("-base wajib")
		}
		return &pbLike{c: c, kind: "pocketbase"}, nil
	case "supabase":
		if c.pgDSN == "" {
			return nil, errors.New("-pg-dsn wajib untuk supabase (membuat tabel + RLS)")
		}
		a := trim(c.authBase)
		r := trim(c.restBase)
		if a == "" {
			a = c.base + "/auth/v1"
		}
		if r == "" {
			r = c.base + "/rest/v1"
		}
		return &supabase{c: c, auth: a, rest: r}, nil
	}
	return nil, fmt.Errorf("-target harus kancilbase, pocketbase, atau supabase (dapat %q)", c.target)
}

// call mengirim JSON dan memeriksa status 2xx; body respons dikuras supaya koneksi dipakai ulang.
func call(ctx context.Context, method, url string, hdr map[string]string, body any, out any) (int, error) {
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil {
		_ = json.Unmarshal(raw, out)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, fmt.Errorf("%s %s → %d %s", method, url, resp.StatusCode, truncate(string(raw), 200))
	}
	return resp.StatusCode, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func recordBody(i int) map[string]any {
	return map[string]any{"title": fmt.Sprintf("Item %d", i), "body": strings.Repeat("Lorem ipsum dolor sit amet. ", 8), "n": i % 997, "published": i%3 != 0}
}

// seedRecords membuat n record lewat fungsi create dengan beberapa pekerja paralel.
func seedRecords(ctx context.Context, n int, create func(ctx context.Context, i int) error) error {
	errc := make(chan error, 8)
	next := make(chan int)
	go func() {
		for i := 1; i <= n; i++ {
			next <- i
		}
		close(next)
	}()
	for w := 0; w < 8; w++ {
		go func() {
			var err error
			for i := range next {
				if e := create(ctx, i); e != nil && err == nil {
					err = e
				}
			}
			errc <- err
		}()
	}
	var first error
	for w := 0; w < 8; w++ {
		if e := <-errc; e != nil && first == nil {
			first = e
		}
	}
	return first
}

// ---- KancilBase dan PocketBase: API-nya sangat mirip (login superuser, /api/collections/{nama}/…) ----

type pbLike struct {
	c    *config
	kind string
	su   string // token superuser
}

func (p *pbLike) hdr(tok string) map[string]string {
	if tok == "" {
		return nil
	}
	if p.kind == "kancilbase" {
		return map[string]string{"Authorization": "Bearer " + tok}
	}
	return map[string]string{"Authorization": tok}
}

func (p *pbLike) Setup(ctx context.Context) error {
	c := p.c
	if p.kind == "kancilbase" {
		// Pemasangan pertama; bila superuser sudah ada, lanjut ke login.
		_, _ = call(ctx, "POST", c.base+"/api/admin/setup", nil, map[string]string{"email": c.adminEmail, "password": c.adminPass, "confirm": c.adminPass}, nil)
	}
	var out struct {
		Token string `json:"token"`
	}
	if _, err := call(ctx, "POST", c.base+"/api/collections/_superusers/auth-with-password", nil, map[string]string{"identity": c.adminEmail, "password": c.adminPass}, &out); err != nil {
		return fmt.Errorf("login superuser (%w); PocketBase: buat dulu dengan `pocketbase superuser upsert`", err)
	}
	p.su = out.Token
	su := p.hdr(p.su)
	const rule = `@request.auth.id != ""`
	if p.kind == "kancilbase" {
		var col struct {
			Collection struct{ ID string } `json:"collection"`
		}
		if _, err := call(ctx, "POST", c.base+"/api/admin/collections", su, map[string]any{"name": "items", "type": "base"}, &col); err != nil {
			return err
		}
		base := c.base + "/api/admin/collections/" + col.Collection.ID
		for _, f := range []map[string]any{{"name": "title", "type": "text", "required": true}, {"name": "body", "type": "text"}, {"name": "n", "type": "number"}, {"name": "published", "type": "bool"}} {
			if _, err := call(ctx, "POST", base+"/fields", su, f, nil); err != nil {
				return err
			}
		}
		if _, err := call(ctx, "PATCH", base+"/rules", su, map[string]any{"rules": map[string]any{"list": rule, "view": rule, "create": rule}, "reason": "bench"}, nil); err != nil {
			return err
		}
		// Pendaftaran terbuka supaya akun uji dibuat lewat API publik (sama dengan PocketBase).
		if _, err := call(ctx, "PATCH", c.base+"/api/admin/collections/users/rules", su, map[string]any{"rules": map[string]any{"create": "@public"}, "reason": "bench"}, nil); err != nil {
			return err
		}
	} else {
		body := map[string]any{"name": "items", "type": "base", "listRule": rule, "viewRule": rule, "createRule": rule,
			"fields": []map[string]any{{"name": "title", "type": "text", "required": true}, {"name": "body", "type": "text"}, {"name": "n", "type": "number"}, {"name": "published", "type": "bool"}}}
		if _, err := call(ctx, "POST", c.base+"/api/collections", su, body, nil); err != nil {
			return err
		}
	}
	if _, err := call(ctx, "POST", c.base+"/api/collections/users/records", nil, map[string]any{"email": c.userEmail, "password": c.userPass, "passwordConfirm": c.userPass}, nil); err != nil {
		return fmt.Errorf("buat akun uji: %w", err)
	}
	return seedRecords(ctx, c.seed, func(ctx context.Context, i int) error {
		_, err := call(ctx, "POST", c.base+"/api/collections/items/records", su, recordBody(i), nil)
		return err
	})
}

func (p *pbLike) Login(ctx context.Context) (string, error) {
	var out struct {
		Token string `json:"token"`
	}
	body := map[string]string{"identity": p.c.userEmail, "email": p.c.userEmail, "password": p.c.userPass}
	if _, err := call(ctx, "POST", p.c.base+"/api/collections/users/auth-with-password", nil, body, &out); err != nil {
		return "", err
	}
	if out.Token == "" {
		return "", errors.New("respons login tanpa token")
	}
	return out.Token, nil
}

func (p *pbLike) List(ctx context.Context, tok string) error {
	_, err := call(ctx, "GET", p.c.base+"/api/collections/items/records?page=1&perPage=30", p.hdr(tok), nil, nil)
	return err
}

func (p *pbLike) Create(ctx context.Context, tok string, i int) error {
	_, err := call(ctx, "POST", p.c.base+"/api/collections/items/records", p.hdr(tok), recordBody(i), nil)
	return err
}

func (p *pbLike) Subscribe(ctx context.Context, tok string) (<-chan string, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", p.c.base+"/api/realtime", nil)
	if p.kind == "kancilbase" {
		req.URL.RawQuery = "topics=items"
	}
	for k, v := range p.hdr(tok) {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := sseClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("realtime → %d", resp.StatusCode)
	}
	ch := sseLines(ctx, resp.Body)
	if p.kind == "pocketbase" {
		// PocketBase: event PB_CONNECT membawa clientId; langganan didaftarkan lewat POST terpisah.
		select {
		case first, ok := <-ch:
			if !ok {
				return nil, errors.New("aliran ditutup sebelum PB_CONNECT")
			}
			var cid struct {
				ClientID string `json:"clientId"`
			}
			if json.Unmarshal([]byte(first), &cid) != nil || cid.ClientID == "" {
				return nil, fmt.Errorf("PB_CONNECT tak terduga: %s", truncate(first, 100))
			}
			if _, err := call(ctx, "POST", p.c.base+"/api/realtime", p.hdr(tok), map[string]any{"clientId": cid.ClientID, "subscriptions": []string{"items"}}, nil); err != nil {
				return nil, err
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return ch, nil
}

// ---- Supabase: GoTrue (auth) + PostgREST (rest); tabel dibuat lewat SQL langsung ----

type supabase struct {
	c          *config
	auth, rest string
}

func (s *supabase) hdr(tok string) map[string]string {
	h := map[string]string{}
	if s.c.apikey != "" {
		h["apikey"] = s.c.apikey
	}
	if tok != "" {
		h["Authorization"] = "Bearer " + tok
	}
	return h
}

func (s *supabase) Setup(ctx context.Context) error {
	conn, err := pgx.Connect(ctx, s.c.pgDSN)
	if err != nil {
		return fmt.Errorf("pg-dsn: %w", err)
	}
	defer conn.Close(ctx)
	// Tabel yang sama dengan produk lain; RLS: hanya peran authenticated yang boleh membaca/menulis.
	for _, q := range []string{
		`DROP TABLE IF EXISTS public.items`,
		`CREATE TABLE public.items (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), title text NOT NULL, body text, n integer, published boolean, created_at timestamptz NOT NULL DEFAULT now())`,
		`ALTER TABLE public.items ENABLE ROW LEVEL SECURITY`,
		`CREATE POLICY items_select ON public.items FOR SELECT TO authenticated USING (auth.uid() IS NOT NULL)`,
		`CREATE POLICY items_insert ON public.items FOR INSERT TO authenticated WITH CHECK (auth.uid() IS NOT NULL)`,
		`GRANT SELECT, INSERT ON public.items TO authenticated`,
		`DO $$ BEGIN IF EXISTS (SELECT 1 FROM pg_publication WHERE pubname = 'supabase_realtime') THEN ALTER PUBLICATION supabase_realtime ADD TABLE public.items; END IF; END $$`,
		`NOTIFY pgrst, 'reload schema'`,
	} {
		if _, err := conn.Exec(ctx, q); err != nil {
			return fmt.Errorf("sql %q: %w", truncate(q, 60), err)
		}
	}
	// Akun uji lewat endpoint signup publik GoTrue (autoconfirm harus aktif).
	if _, err := call(ctx, "POST", s.auth+"/signup", s.hdr(""), map[string]string{"email": s.c.userEmail, "password": s.c.userPass}, nil); err != nil {
		return fmt.Errorf("signup akun uji (GOTRUE_MAILER_AUTOCONFIRM=true?): %w", err)
	}
	tok, err := s.Login(ctx)
	if err != nil {
		return err
	}
	// PostgREST perlu waktu memuat ulang skema setelah NOTIFY.
	for i := 0; i < 50; i++ {
		if _, err := call(ctx, "GET", s.rest+"/items?limit=1", s.hdr(tok), nil, nil); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-after(100):
		}
	}
	return seedRecords(ctx, s.c.seed, func(ctx context.Context, i int) error { return s.Create(ctx, tok, i) })
}

func (s *supabase) Login(ctx context.Context) (string, error) {
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if _, err := call(ctx, "POST", s.auth+"/token?grant_type=password", s.hdr(""), map[string]string{"email": s.c.userEmail, "password": s.c.userPass}, &out); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", errors.New("respons login tanpa access_token")
	}
	return out.AccessToken, nil
}

func (s *supabase) List(ctx context.Context, tok string) error {
	_, err := call(ctx, "GET", s.rest+"/items?select=*&limit=30&offset=0", s.hdr(tok), nil, nil)
	return err
}

func (s *supabase) Create(ctx context.Context, tok string, i int) error {
	h := s.hdr(tok)
	h["Prefer"] = "return=representation"
	_, err := call(ctx, "POST", s.rest+"/items", h, recordBody(i), nil)
	return err
}

// Subscribe: Supabase Realtime memakai WebSocket (protokol Phoenix) dan butuh layanan Realtime (Elixir)
// yang tidak dijalankan pada mode native; belum ada klien WebSocket di penggerak ini.
func (s *supabase) Subscribe(context.Context, string) (<-chan string, error) {
	return nil, fmt.Errorf("%w: Supabase Realtime memakai WebSocket (Phoenix) dan butuh layanan Realtime; belum diukur", errUnsupported)
}
