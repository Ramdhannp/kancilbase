// Command e2e menjalankan skenario multi-instance KancilBase (P3-D3) terhadap dua instance sungguhan di belakang
// load balancer, berbagi satu Postgres (dan, bila -s3, satu bucket S3).
//
// Instance A dan B dialamatkan langsung (-a, -b) untuk operasi yang harus terjadi di instance tertentu; -lb adalah alamat
// load balancer (nginx round-robin di compose; boleh sama dengan -a untuk percobaan lokal tanpa Docker).
//
//	go run ./deploy/multi/e2e -a http://127.0.0.1:8091 -b http://127.0.0.1:8092 -lb http://127.0.0.1:8080 \
//	    -db postgres://… -mock-listen :9999 -mock-host host.docker.internal -s3
//
// Skenario `migrate up` bersamaan dijalankan oleh deploy/multi/run.sh (butuh docker compose), bukan di sini.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

const (
	adminEmail = "multi-admin@example.com"
	adminPass  = "multi-correct-horse-battery-9"
	userEmail  = "multi-user@example.com"
	userPass   = "correct-battery-staple-41"
)

type cfg struct {
	lb, a, b   string
	dbURL      string
	s3         bool
	s3Admin    string
	s3Endpoint string
	mockListen string
	mockHost   string
	skip       map[string]bool
	cronWait   time.Duration
}

type result struct {
	name   string
	ok     bool
	skip   bool
	detail string
	dur    time.Duration
}

type runner struct {
	c       cfg
	db      *pgx.Conn
	results []result
	admin   string // token superuser
	noRedir *http.Client
	hc      *http.Client
}

func main() {
	var c cfg
	var skip string
	flag.StringVar(&c.a, "a", "http://127.0.0.1:8091", "alamat instance A")
	flag.StringVar(&c.b, "b", "http://127.0.0.1:8092", "alamat instance B")
	flag.StringVar(&c.lb, "lb", "", "alamat load balancer (bawaan: sama dengan -a)")
	flag.StringVar(&c.dbURL, "db", os.Getenv("MULTI_DATABASE_URL"), "DATABASE_URL Postgres bersama (untuk cron, setelan OAuth2 tiruan)")
	flag.BoolVar(&c.s3, "s3", false, "uji juga driver S3 (butuh server S3 yang sudah dikonfigurasi di kedua instance)")
	flag.StringVar(&c.s3Admin, "s3-admin", "127.0.0.1:9090", "alamat server S3 dari host uji (untuk memastikan bucket ada) bila -s3")
	flag.StringVar(&c.s3Endpoint, "s3-endpoint", "http://s3:9090", "endpoint S3 yang dilihat instance (disimpan di setelan penyimpanan)")
	flag.StringVar(&c.mockListen, "mock-listen", "127.0.0.1:9999", "alamat server OAuth2 tiruan")
	flag.StringVar(&c.mockHost, "mock-host", "127.0.0.1", "host server OAuth2 tiruan yang terlihat dari instance (di Docker: host.docker.internal)")
	flag.StringVar(&skip, "skip", "", "lewati skenario, dipisah koma: lb,session,rules,realtime,files,cron,oauth,ratelimit")
	flag.DurationVar(&c.cronWait, "cron-wait", 170*time.Second, "batas menunggu dua menit cron berbeda")
	out := flag.String("out", "", "tulis laporan Markdown ke berkas ini")
	flag.Parse()
	if c.lb == "" {
		c.lb = c.a
	}
	c.skip = map[string]bool{}
	for _, s := range strings.Split(skip, ",") {
		c.skip[strings.TrimSpace(s)] = true
	}
	r := &runner{c: c, hc: &http.Client{Timeout: 30 * time.Second}}
	r.noRedir = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ctx := context.Background()
	if c.dbURL != "" {
		conn, err := pgx.Connect(ctx, c.dbURL)
		if err != nil {
			fmt.Fprintln(os.Stderr, "e2e: database tidak bisa dihubungi:", err)
			os.Exit(2)
		}
		r.db = conn
		defer conn.Close(ctx)
	}
	if err := r.setup(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: setup gagal:", err)
		os.Exit(2)
	}
	r.run("lb", "Load balancer membagi trafik ke dua instance", r.lbSpread)
	r.run("session", "Login di A, refresh di B, logout di B mencabut sesi di A", r.sessions)
	r.run("rules", "Rule, 404 dan 403 konsisten di A, B, dan LB", r.rules)
	r.run("realtime", "Realtime: tulis di A diterima subscriber di B (dan sebaliknya)", r.realtime)
	r.run("files", "Berkas: unggah di A diambil di B (driver postgres, dan s3 bila diaktifkan)", r.files)
	r.run("oauth", "OAuth2: state dibuat di A, callback di B, kode ditukar di A", r.oauth)
	r.run("ratelimit", "Rate limit login per instance (terdokumentasi, bukan global)", r.rateLimit)
	r.run("cron", "Cron hooks: tiap jadwal dijalankan tepat sekali di dua instance", r.cron)

	md := r.report()
	fmt.Println(md)
	if *out != "" {
		_ = os.WriteFile(*out, []byte(md), 0o644)
	}
	for _, x := range r.results {
		if !x.ok && !x.skip {
			os.Exit(1)
		}
	}
}

func (r *runner) run(key, name string, fn func(context.Context) (string, error)) {
	if r.c.skip[key] {
		r.results = append(r.results, result{name: name, ok: true, skip: true, detail: "dilewati (-skip)"})
		return
	}
	t0 := time.Now()
	detail, err := fn(context.Background())
	res := result{name: name, ok: err == nil, detail: detail, dur: time.Since(t0)}
	if err != nil {
		res.detail = strings.TrimSpace(detail + " GAGAL: " + err.Error())
	}
	fmt.Fprintf(os.Stderr, "%-8s %s (%.1fs) %s\n", key, map[bool]string{true: "ok", false: "GAGAL"}[res.ok], res.dur.Seconds(), res.detail)
	r.results = append(r.results, res)
}

func (r *runner) report() string {
	var b strings.Builder
	b.WriteString("| Skenario | Hasil | Waktu | Catatan |\n|---|---|---|---|\n")
	for _, x := range r.results {
		st := "lulus"
		switch {
		case x.skip:
			st = "dilewati"
		case !x.ok:
			st = "**GAGAL**"
		}
		fmt.Fprintf(&b, "| %s | %s | %.1f s | %s |\n", x.name, st, x.dur.Seconds(), strings.ReplaceAll(x.detail, "|", "/"))
	}
	return b.String()
}

// ---- HTTP ----

type resp struct {
	status int
	body   []byte
	hdr    http.Header
}

func (r *runner) call(ctx context.Context, cl *http.Client, method, base, path, token string, body any) (*resp, error) {
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return &resp{res.StatusCode, raw, res.Header}, nil
}

func (r *runner) do(ctx context.Context, method, base, path, token string, body any) (*resp, error) {
	return r.call(ctx, r.hc, method, base, path, token, body)
}

func (r *runner) want(ctx context.Context, wantStatus int, method, base, path, token string, body any) (*resp, error) {
	res, err := r.do(ctx, method, base, path, token, body)
	if err != nil {
		return nil, err
	}
	if res.status != wantStatus {
		return res, fmt.Errorf("%s %s%s: status %d (ingin %d): %s", method, base, path, res.status, wantStatus, trunc(res.body))
	}
	return res, nil
}

func trunc(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

func jsonField(b []byte, path ...string) string {
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = mm[p]
	}
	s, _ := cur.(string)
	return s
}

// ---- setup ----

func (r *runner) setup(ctx context.Context) error {
	res, err := r.do(ctx, "POST", r.c.a, "/api/admin/setup", "", map[string]string{"email": adminEmail, "password": adminPass, "confirm": adminPass})
	if err != nil {
		return err
	}
	if res.status == 201 || res.status == 200 {
		r.admin = jsonField(res.body, "token")
	} else { // sudah ada superuser (jalan ulang): login
		res, err = r.want(ctx, 200, "POST", r.c.a, "/api/collections/_superusers/auth-with-password", "", map[string]string{"identity": adminEmail, "password": adminPass})
		if err != nil {
			return err
		}
		r.admin = jsonField(res.body, "token")
	}
	if r.admin == "" {
		return errors.New("token superuser kosong")
	}
	if _, err := r.want(ctx, 200, "PATCH", r.c.a, "/api/admin/settings/schema", r.admin, map[string]any{"allowSchemaChangesInProduction": true, "confirm": true, "reason": "e2e multi-instance"}); err != nil {
		return err
	}
	mk := func(name, typ string) (string, error) {
		res, err := r.do(ctx, "POST", r.c.a, "/api/admin/collections", r.admin, map[string]any{"name": name, "type": typ})
		if err != nil {
			return "", err
		}
		if res.status == 409 || res.status == 400 && strings.Contains(string(res.body), "sudah") { // jalan ulang
			g, err := r.want(ctx, 200, "GET", r.c.a, "/api/admin/collections/"+name, r.admin, nil)
			if err != nil {
				return "", err
			}
			return jsonField(g.body, "collection", "id"), nil
		}
		if res.status != 201 && res.status != 200 {
			return "", fmt.Errorf("buat collection %s: %d %s", name, res.status, trunc(res.body))
		}
		return jsonField(res.body, "collection", "id"), nil
	}
	rules := func(id string, m map[string]any) error {
		_, err := r.want(ctx, 200, "PATCH", r.c.a, "/api/admin/collections/"+id+"/rules", r.admin, map[string]any{"rules": m, "reason": "e2e"})
		return err
	}
	field := func(id string, f map[string]any) error {
		res, err := r.do(ctx, "POST", r.c.a, "/api/admin/collections/"+id+"/fields", r.admin, f)
		if err != nil {
			return err
		}
		if res.status != 201 && res.status != 200 && res.status != 409 && res.status != 400 {
			return fmt.Errorf("tambah field: %d %s", res.status, trunc(res.body))
		}
		return nil
	}
	mem, err := mk("members", "auth")
	if err != nil {
		return err
	}
	if err := rules(mem, map[string]any{"create": "@public"}); err != nil {
		return err
	}
	items, err := mk("mi_items", "base")
	if err != nil {
		return err
	}
	if err := field(items, map[string]any{"name": "title", "type": "text"}); err != nil {
		return err
	}
	if err := field(items, map[string]any{"name": "doc", "type": "file", "maxSizeMB": 5}); err != nil {
		return err
	}
	if err := rules(items, map[string]any{"list": "@public", "view": "@public"}); err != nil {
		return err
	}
	priv, err := mk("mi_private", "base")
	if err != nil {
		return err
	}
	if err := field(priv, map[string]any{"name": "title", "type": "text"}); err != nil {
		return err
	}
	if err := rules(priv, map[string]any{"list": `@request.auth.id != ""`, "view": `@request.auth.id != ""`}); err != nil {
		return err
	}
	// Pengguna biasa untuk skenario sesi.
	res, err = r.do(ctx, "POST", r.c.b, "/api/collections/members/records", "", map[string]any{"email": userEmail, "password": userPass, "passwordConfirm": userPass})
	if err != nil {
		return err
	}
	// 400 hanya dimaklumi bila pengguna sudah ada (jalan ulang); alasan lain (mis. kebijakan password) harus gagal.
	if res.status != 201 && res.status != 200 && !(res.status == 400 && strings.Contains(string(res.body), "email")) {
		return fmt.Errorf("buat pengguna di B: %d %s", res.status, trunc(res.body))
	}
	return nil
}

// ---- skenario ----

func (r *runner) lbSpread(ctx context.Context) (string, error) {
	seen := map[string]int{}
	for i := 0; i < 20; i++ {
		res, err := r.want(ctx, 200, "GET", r.c.lb, "/api/health", "", nil)
		if err != nil {
			return "", err
		}
		if up := res.hdr.Get("X-Upstream"); up != "" {
			seen[up]++
		}
	}
	if len(seen) == 0 {
		return "header X-Upstream tidak ada (LB tidak dipakai); dilewati", nil
	}
	if len(seen) < 2 {
		return fmt.Sprint(seen), fmt.Errorf("hanya %d upstream menerima trafik", len(seen))
	}
	return fmt.Sprintf("20 request terbagi ke %d upstream: %v", len(seen), seen), nil
}

func (r *runner) login(ctx context.Context, base string) (token, refresh string, err error) {
	res, err := r.want(ctx, 200, "POST", base, "/api/collections/members/auth-with-password", "", map[string]string{"identity": userEmail, "password": userPass})
	if err != nil {
		return "", "", err
	}
	return jsonField(res.body, "token"), jsonField(res.body, "refreshToken"), nil
}

func (r *runner) sessions(ctx context.Context) (string, error) {
	tok, rt, err := r.login(ctx, r.c.a)
	if err != nil {
		return "", err
	}
	if _, err := r.want(ctx, 200, "GET", r.c.b, "/api/collections/mi_private/records", tok, nil); err != nil {
		return "token dari A ditolak di B", err
	}
	res, err := r.want(ctx, 200, "POST", r.c.b, "/api/collections/members/auth-refresh", "", map[string]string{"refreshToken": rt})
	if err != nil {
		return "refresh token dari A ditolak di B", err
	}
	tok2, rt2 := jsonField(res.body, "token"), jsonField(res.body, "refreshToken")
	if tok2 == "" || rt2 == "" || rt2 == rt {
		return "", errors.New("refresh di B tidak mengembalikan token baru dan refresh token berotasi")
	}
	// Rotasi: refresh token lama tidak boleh dipakai lagi, di instance mana pun.
	if old, err := r.do(ctx, "POST", r.c.a, "/api/collections/members/auth-refresh", "", map[string]string{"refreshToken": rt}); err != nil {
		return "", err
	} else if old.status == 200 {
		return "", errors.New("refresh token lama masih berlaku di A setelah dirotasi di B")
	}
	if _, err := r.want(ctx, 200, "GET", r.c.a, "/api/collections/mi_private/records", tok2, nil); err != nil {
		return "token hasil refresh di B ditolak di A", err
	}
	// Logout di B mencabut sesi: A harus menolak token itu.
	if _, err := r.want(ctx, 200, "POST", r.c.b, "/api/collections/members/auth-logout", tok2, map[string]string{"refreshToken": rt2}); err != nil {
		if _, err2 := r.want(ctx, 204, "POST", r.c.b, "/api/collections/members/auth-logout", tok2, map[string]string{"refreshToken": rt2}); err2 != nil {
			return "", err
		}
	}
	after, err := r.do(ctx, "GET", r.c.a, "/api/collections/mi_private/records", tok2, nil)
	if err != nil {
		return "", err
	}
	if after.status != 401 {
		return fmt.Sprintf("status %d", after.status), errors.New("A masih menerima token setelah logout di B (ingin 401)")
	}
	return "login A → refresh B (token berotasi) → pakai di A → logout B → A menolak (401)", nil
}

func (r *runner) rules(ctx context.Context) (string, error) {
	tok, _, err := r.login(ctx, r.c.a)
	if err != nil {
		return "", err
	}
	cases := []struct {
		name, path, token string
	}{
		{"list publik tanpa token", "/api/collections/mi_items/records", ""},
		{"list butuh login, tanpa token", "/api/collections/mi_private/records", ""},
		{"list butuh login, dengan token", "/api/collections/mi_private/records", tok},
		{"collection tidak ada", "/api/collections/tidak_ada/records", ""},
		{"collection internal", "/api/collections/_settings/records", ""},
		{"record tidak ada", "/api/collections/mi_items/records/00000000-0000-4000-8000-000000000000", ""},
		{"admin tanpa token", "/api/admin/collections", ""},
		{"admin dengan token pengguna", "/api/admin/collections", tok},
	}
	var parts []string
	for _, c := range cases {
		var got [3]int
		var bodies [3]string
		for i, base := range []string{r.c.a, r.c.b, r.c.lb} {
			res, err := r.do(ctx, "GET", base, c.path, c.token, nil)
			if err != nil {
				return "", err
			}
			got[i] = res.status
			bodies[i] = fmt.Sprintf("%d/%s", res.status, jsonField(res.body, "message"))
		}
		if got[0] != got[1] || got[0] != got[2] || bodies[0] != bodies[1] {
			return "", fmt.Errorf("%s: A=%s B=%s LB=%d berbeda", c.name, bodies[0], bodies[1], got[2])
		}
		parts = append(parts, fmt.Sprintf("%d", got[0]))
	}
	return "8 kasus identik di A, B, LB (status: " + strings.Join(parts, ",") + ")", nil
}

// sse membuka stream dan mengirim kejadian yang namanya == event lewat channel.
func (r *runner) sse(ctx context.Context, base, topic string) (<-chan string, func(), error) {
	cctx, cancel := context.WithCancel(ctx)
	req, _ := http.NewRequestWithContext(cctx, "GET", base+"/api/realtime?topics="+url.QueryEscape(topic), nil)
	req.Header.Set("Accept", "text/event-stream")
	res, err := (&http.Client{}).Do(req)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	if res.StatusCode != 200 {
		cancel()
		res.Body.Close()
		return nil, nil, fmt.Errorf("realtime %s: status %d", base, res.StatusCode)
	}
	out := make(chan string, 64)
	ready := make(chan struct{})
	go func() {
		defer res.Body.Close()
		defer close(out)
		br := bufio.NewReader(res.Body)
		var event string
		once := false
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				if event == "connect" && !once {
					once = true
					close(ready)
				} else if event == topic {
					out <- strings.TrimPrefix(line, "data: ")
				}
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(10 * time.Second):
		cancel()
		return nil, nil, errors.New("tidak menerima event connect")
	}
	return out, cancel, nil
}

func (r *runner) realtime(ctx context.Context) (string, error) {
	pairs := [][2]string{{r.c.a, r.c.b}, {r.c.b, r.c.a}} // {tulis, langgan}
	var parts []string
	for _, p := range pairs {
		ch, stop, err := r.sse(ctx, p[1], "mi_items")
		if err != nil {
			return "", err
		}
		title := fmt.Sprintf("rt-%d", time.Now().UnixNano())
		t0 := time.Now()
		res, err := r.do(ctx, "POST", p[0], "/api/collections/mi_items/records", r.admin, map[string]any{"title": title})
		if err != nil || res.status != 201 && res.status != 200 {
			stop()
			return "", fmt.Errorf("buat record di %s: %v %v", p[0], err, res)
		}
		id := jsonField(res.body, "id")
		deadline := time.After(10 * time.Second)
		got := false
		for !got {
			select {
			case data, ok := <-ch:
				if !ok {
					stop()
					return "", errors.New("stream tertutup sebelum event datang")
				}
				if strings.Contains(data, id) {
					got = true
				}
			case <-deadline:
				stop()
				return "", fmt.Errorf("event record %s dari %s tidak sampai ke %s dalam 10 detik", id, p[0], p[1])
			}
		}
		stop()
		parts = append(parts, fmt.Sprintf("%s→%s %.0f ms", short(p[0], r), short(p[1], r), float64(time.Since(t0).Milliseconds())))
	}
	return strings.Join(parts, "; "), nil
}

func short(base string, r *runner) string {
	switch base {
	case r.c.a:
		return "A"
	case r.c.b:
		return "B"
	}
	return base
}

func (r *runner) files(ctx context.Context) (string, error) {
	drivers := []string{"postgres"}
	if r.c.s3 {
		drivers = []string{"s3", "postgres"} // bergantian
		if err := r.ensureBucket(ctx); err != nil {
			return "", fmt.Errorf("buat bucket S3: %w", err)
		}
	}
	var parts []string
	for _, drv := range drivers {
		patch := map[string]any{"driver": drv}
		if drv == "s3" {
			patch["s3"] = map[string]any{"endpoint": r.c.s3Endpoint, "region": "us-east-1", "bucket": "kancil", "pathStyle": true}
		}
		if _, err := r.want(ctx, 200, "PATCH", r.c.a, "/api/admin/settings/storage", r.admin, patch); err != nil {
			return "", err
		}
		// Setelan dibaca instance lain dari database; tunggu sampai B melihatnya.
		deadline := time.Now().Add(15 * time.Second)
		for {
			res, err := r.want(ctx, 200, "GET", r.c.b, "/api/admin/settings/storage", r.admin, nil)
			if err != nil {
				return "", err
			}
			if jsonField(res.body, "driver") == drv || jsonField(res.body, "settings", "driver") == drv {
				break
			}
			if time.Now().After(deadline) {
				return "", fmt.Errorf("B tidak melihat driver %s dalam 15 detik: %s", drv, trunc(res.body))
			}
			time.Sleep(500 * time.Millisecond)
		}
		payload := make([]byte, 300<<10)
		_, _ = rand.Read(payload)
		sum := sha256.Sum256(payload)
		id, err := r.upload(ctx, r.c.a, payload)
		if err != nil {
			return "", fmt.Errorf("driver %s: unggah di A: %w", drv, err)
		}
		got, err := r.fetchFile(ctx, r.c.b, id)
		if err != nil {
			return "", fmt.Errorf("driver %s: ambil di B: %w", drv, err)
		}
		if sha256.Sum256(got) != sum {
			return "", fmt.Errorf("driver %s: isi berkas di B berbeda dari yang diunggah di A", drv)
		}
		rec, err := r.do(ctx, "POST", r.c.a, "/api/collections/mi_items/records", r.admin, map[string]any{"title": "file-" + drv, "doc": id})
		if err != nil || rec.status != 201 && rec.status != 200 {
			return "", fmt.Errorf("driver %s: pasang berkas ke record di A: %v %v", drv, err, rec)
		}
		view, err := r.want(ctx, 200, "GET", r.c.b, "/api/collections/mi_items/records/"+jsonField(rec.body, "id"), "", nil)
		if err != nil {
			return "", err
		}
		if jsonField(view.body, "doc") == "" {
			return "", fmt.Errorf("driver %s: record di B tidak menyertakan field doc: %s", drv, trunc(view.body))
		}
		parts = append(parts, fmt.Sprintf("%s: 300 KB A→B sha256 sama (%s…)", drv, hex.EncodeToString(sum[:4])))
	}
	if !r.c.s3 {
		parts = append(parts, "s3 dilewati (-s3 tidak diisi)")
	}
	return strings.Join(parts, "; "), nil
}

// ensureBucket memastikan bucket "kancil" ada di server S3 lewat minio-go (klien S3 generik; s3mock mengabaikan kredensial).
func (r *runner) ensureBucket(ctx context.Context) error {
	cl, err := minio.New(r.c.s3Admin, &minio.Options{Creds: credentials.NewStaticV4("kancilminio", "kancilminio-secret", ""), Secure: false})
	if err != nil {
		return err
	}
	ok, err := cl.BucketExists(ctx, "kancil")
	if err != nil || ok {
		return err
	}
	return cl.MakeBucket(ctx, "kancil", minio.MakeBucketOptions{Region: "us-east-1"})
}

// fetchFile mengambil berkas lewat instance base. Berkas di driver S3 disajikan sebagai redirect ke URL bertanda tangan
// (hostnya alamat internal Docker, mis. s3:9090); host itu diganti dengan alamat yang terlihat dari mesin uji (-s3-admin).
// Driver postgres/local menjawab langsung 200.
func (r *runner) fetchFile(ctx context.Context, base, id string) ([]byte, error) {
	res, err := r.call(ctx, r.noRedir, "GET", base, "/api/files/"+id, r.admin, nil)
	if err != nil {
		return nil, err
	}
	switch res.status {
	case 200:
		return res.body, nil
	case 301, 302, 303, 307, 308:
		u, err := url.Parse(res.hdr.Get("Location"))
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("redirect tanpa Location valid: %q", res.hdr.Get("Location"))
		}
		u.Host = r.c.s3Admin
		req, _ := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
		o, err := r.hc.Do(req)
		if err != nil {
			return nil, err
		}
		defer o.Body.Close()
		b, _ := io.ReadAll(o.Body)
		if o.StatusCode != 200 {
			return nil, fmt.Errorf("objek S3: status %d: %s", o.StatusCode, trunc(b))
		}
		return b, nil
	}
	return nil, fmt.Errorf("GET /api/files/%s di %s: status %d: %s", id, base, res.status, trunc(res.body))
}

func (r *runner) upload(ctx context.Context, base string, data []byte) (string, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="file"; filename="multi.bin"`)
	h.Set("Content-Type", "application/octet-stream")
	pw, err := mw.CreatePart(h)
	if err != nil {
		return "", err
	}
	if _, err := pw.Write(data); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	req, _ := http.NewRequestWithContext(ctx, "POST", base+"/api/files?collection=mi_items&field=doc", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+r.admin)
	res, err := r.hc.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		return "", fmt.Errorf("status %d: %s", res.StatusCode, trunc(raw))
	}
	return jsonField(raw, "id"), nil
}

// ---- OAuth2 dengan provider tiruan ----

func (r *runner) oauth(ctx context.Context) (string, error) {
	if r.db == nil {
		return "-db tidak diisi; dilewati", nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"mock-token","token_type":"bearer"}`))
	})
	mux.HandleFunc("/user", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":4242,"login":"mockuser","name":"Mock User"}`))
	})
	mux.HandleFunc("/emails", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"email":"oauth-multi@example.com","primary":true,"verified":true}]`))
	})
	ln, err := net.Listen("tcp", r.c.mockListen)
	if err != nil {
		return "", err
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	mock := "http://" + net.JoinHostPort(r.c.mockHost, port)
	settings, _ := json.Marshal(map[string]any{"github": map[string]any{
		"enabled": true, "clientId": "cid", "clientSecret": "secret",
		"authUrl": mock + "/authorize", "tokenUrl": mock + "/token", "profileUrl": mock + "/user", "emailsUrl": mock + "/emails",
	}})
	if _, err := r.db.Exec(ctx, `INSERT INTO _settings (key, value, updated_at) VALUES ('oauth2', $1, now())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, settings); err != nil {
		return "", err
	}
	start, err := r.call(ctx, r.noRedir, "GET", r.c.a, "/api/collections/members/auth-with-oauth2/github?redirect=/cb", "", nil)
	if err != nil {
		return "", err
	}
	loc := start.hdr.Get("Location")
	if start.status != 302 || !strings.HasPrefix(loc, mock+"/authorize") {
		return "", fmt.Errorf("start di A: status %d Location %q (ingin 302 ke provider tiruan)", start.status, loc)
	}
	u, _ := url.Parse(loc)
	state := u.Query().Get("state")
	if state == "" {
		return "", errors.New("Location tanpa state")
	}
	cb, err := r.call(ctx, r.noRedir, "GET", r.c.b, "/api/oauth2-redirect?code=mock-code&state="+url.QueryEscape(state), "", nil)
	if err != nil {
		return "", err
	}
	cbLoc, _ := url.Parse(cb.hdr.Get("Location"))
	code := ""
	if cbLoc != nil {
		code = cbLoc.Query().Get("oauth_code")
	}
	if cb.status != 302 || code == "" {
		return "", fmt.Errorf("callback di B: status %d Location %q (ingin oauth_code)", cb.status, cb.hdr.Get("Location"))
	}
	if _, err := r.want(ctx, 200, "POST", r.c.a, "/api/collections/members/auth-with-oauth2-code", "", map[string]string{"code": code}); err != nil {
		return "kode dari B ditolak di A", err
	}
	// State sekali pakai: callback kedua (di A) harus gagal.
	again, err := r.call(ctx, r.noRedir, "GET", r.c.a, "/api/oauth2-redirect?code=mock-code&state="+url.QueryEscape(state), "", nil)
	if err != nil {
		return "", err
	}
	if strings.Contains(again.hdr.Get("Location"), "oauth_code=") {
		return "", errors.New("state dipakai dua kali: callback kedua di A menghasilkan oauth_code")
	}
	return "state dibuat di A, callback di B, kode ditukar di A; state tidak bisa dipakai ulang", nil
}

// ---- rate limit per instance ----

func (r *runner) rateLimit(ctx context.Context) (string, error) {
	ident := fmt.Sprintf("ratelimit-%d@example.com", time.Now().UnixNano())
	attempt := func(base string) (int, error) {
		res, err := r.do(ctx, "POST", base, "/api/collections/members/auth-with-password", "", map[string]string{"identity": ident, "password": "salah-salah-salah"})
		if err != nil {
			return 0, err
		}
		return res.status, nil
	}
	limited := 0
	for i := 1; i <= 60; i++ {
		st, err := attempt(r.c.a)
		if err != nil {
			return "", err
		}
		if st == 429 {
			limited = i
			break
		}
	}
	if limited == 0 {
		return "", errors.New("A tidak pernah membalas 429 dalam 60 percobaan gagal")
	}
	st, err := attempt(r.c.b)
	if err != nil {
		return "", err
	}
	if st == 429 {
		return "", errors.New("B ikut 429: pembatas ternyata dibagi lintas instance (dokumentasi perlu diperbarui)")
	}
	return fmt.Sprintf("A membatasi (429) pada percobaan ke-%d; B tetap melayani (status %d): batas dihitung per instance", limited, st), nil
}

// ---- cron ----

func (r *runner) cron(ctx context.Context) (string, error) {
	if r.db == nil {
		return "-db tidak diisi; dilewati", nil
	}
	// Tabel mi_ticks dan job mi_tick datang dari deploy/multi/project (migrasi + kb_hooks).
	deadline := time.Now().Add(r.c.cronWait)
	var perMinute map[string]int
	for {
		rows, err := r.db.Query(ctx, `SELECT scheduled_at, count(*) FROM mi_ticks GROUP BY scheduled_at`)
		if err != nil {
			return "", fmt.Errorf("baca mi_ticks (migrasi proyek belum jalan?): %w", err)
		}
		perMinute = map[string]int{}
		for rows.Next() {
			var at string
			var n int
			if err := rows.Scan(&at, &n); err != nil {
				rows.Close()
				return "", err
			}
			perMinute[at] = n
		}
		rows.Close()
		if len(perMinute) >= 2 {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Sprint(perMinute), fmt.Errorf("hanya %d jadwal cron tercatat dalam %s", len(perMinute), r.c.cronWait)
		}
		time.Sleep(3 * time.Second)
	}
	var keys []string
	for k := range perMinute {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if perMinute[k] != 1 {
			return fmt.Sprint(perMinute), fmt.Errorf("jadwal %s dijalankan %d kali (ingin tepat 1)", k, perMinute[k])
		}
	}
	var instances int
	_ = r.db.QueryRow(ctx, `SELECT count(DISTINCT instance) FROM _cron_runs WHERE job = 'mi_tick'`).Scan(&instances)
	return fmt.Sprintf("%d jadwal berurutan, masing-masing tepat 1 eksekusi; dieksekusi oleh %d instance berbeda", len(keys), instances), nil
}
