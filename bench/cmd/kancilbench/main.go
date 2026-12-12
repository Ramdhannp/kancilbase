// Command kancilbench menjalankan benchmark KancilBase yang bisa direproduksi (P3-D1): ukuran binary, startup,
// RAM idle, latency list 1.000 record, throughput endpoint baca, dan unggah berkas berulang (lonjakan heap).
//
// Pemakaian lewat Makefile di folder bench/ (make -C bench all). Langsung:
//
//	go run ./bench/cmd/kancilbench -binary ./kancil -database-url postgres://… -reset -out bench/out
//
// Semua angka diukur dari proses kancil sungguhan (binary rilis, mode production, Postgres sungguhan);
// penggerak beban ini berjalan sebagai proses terpisah supaya RSS yang diukur milik server saja.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	adminEmail    = "bench-admin@example.com"
	adminPassword = "bench-correct-horse-battery-9"
	metricsToken  = "bench-metrics-token-0123456789"
	itemsColl     = "bench_items"
	filesColl     = "bench_files"
)

type config struct {
	binary      string
	databaseURL string
	reset       bool
	out         string
	idle        time.Duration
	items       int
	startupRuns int
	listReqs    int
	readConc    int
	readDur     time.Duration
	uploads     int
	uploadMB    int
	skip        string
	scenario    string
	rt          rtConfig
}

func main() {
	var c config
	flag.StringVar(&c.binary, "binary", "./kancil", "binary kancil hasil scripts/build.sh (dengan UI tertanam)")
	flag.StringVar(&c.databaseURL, "database-url", os.Getenv("BENCH_DATABASE_URL"), "Postgres KOSONG milik benchmark (bawaan: BENCH_DATABASE_URL); isinya dihapus bila -reset")
	flag.BoolVar(&c.reset, "reset", false, "kosongkan schema public sebelum mulai (wajib bila database tidak kosong)")
	flag.StringVar(&c.out, "out", "bench/out", "folder hasil (results.json, results.md, log server)")
	flag.DurationVar(&c.idle, "idle", 5*time.Minute, "jeda sebelum RSS idle dibaca (angka resmi PRD: 5m)")
	flag.IntVar(&c.items, "items", 1000, "jumlah record seed untuk collection bench_items")
	flag.IntVar(&c.startupRuns, "startup-runs", 10, "jumlah start berulang untuk waktu startup")
	flag.IntVar(&c.listReqs, "list-requests", 200, "jumlah request per skenario latency list")
	flag.IntVar(&c.readConc, "read-concurrency", 32, "koneksi bersamaan untuk throughput baca")
	flag.DurationVar(&c.readDur, "read-duration", 15*time.Second, "lama tiap skenario throughput baca")
	flag.IntVar(&c.uploads, "uploads", 20, "jumlah unggahan berulang (batas laju upload: 30/menit per pengguna)")
	flag.IntVar(&c.uploadMB, "upload-mb", 5, "ukuran tiap berkas unggahan (MB)")
	flag.StringVar(&c.skip, "skip", "", "lewati bagian, dipisah koma. baseline: idle,startup,list,read,upload; realtime: write,load")
	flag.StringVar(&c.scenario, "scenario", "baseline", "baseline (ukuran, startup, RAM idle, list, baca, unggah) atau realtime (P3-D2)")
	registerRealtimeFlags(&c)
	flag.Parse()
	run := run
	if c.scenario == "realtime" {
		run = runRealtime
	} else if c.scenario != "baseline" {
		fmt.Fprintln(os.Stderr, "kancilbench: -scenario harus baseline atau realtime")
		os.Exit(2)
	}
	if err := run(c); err != nil {
		fmt.Fprintln(os.Stderr, "kancilbench:", err)
		os.Exit(1)
	}
}

// Results adalah isi results.json.
type Results struct {
	Env       Env            `json:"env"`
	Size      *SizeResult    `json:"size,omitempty"`
	Startup   *StartupResult `json:"startup,omitempty"`
	Idle      *IdleResult    `json:"idle,omitempty"`
	List      []LatencyRes   `json:"list,omitempty"`
	Read      []ThroughRes   `json:"read,omitempty"`
	Upload    *UploadResult  `json:"upload,omitempty"`
	StartedAt string         `json:"startedAt"`
}

// Env mencatat mesin dan versi yang dipakai (angka tanpa konteks tidak berarti).
type Env struct {
	Commit     string `json:"commit"`
	Version    string `json:"version"`
	Go         string `json:"go"`
	Postgres   string `json:"postgres"`
	CPU        string `json:"cpu"`
	Cores      int    `json:"cores"`
	MemTotalMB int    `json:"memTotalMB"`
	Kernel     string `json:"kernel"`
	OS         string `json:"os"`
}

type SizeResult struct {
	Bytes int64 `json:"bytes"`
}

type StartupResult struct {
	ColdMs  float64   `json:"coldMs"` // database kosong (migrasi sistem ikut berjalan)
	WarmMs  []float64 `json:"warmMs"`
	WarmMed float64   `json:"warmMedianMs"`
	WarmP95 float64   `json:"warmP95Ms"`
	WarmMax float64   `json:"warmMaxMs"`
}

type IdleResult struct {
	WaitSeconds   float64 `json:"waitSeconds"`
	RSSAfterStart float64 `json:"rssAfterStartMB"`
	RSSIdleMB     float64 `json:"rssIdleMB"`
	RSSPeakMB     float64 `json:"rssPeakMB"` // VmHWM
	PSSIdleMB     float64 `json:"pssIdleMB"`
	HeapInuseMB   float64 `json:"heapInuseMB"`
	Samples       int     `json:"samples"`
	SeedRecords   int     `json:"seedRecords"`
}

type LatencyRes struct {
	Name     string  `json:"name"`
	Requests int     `json:"requests"`
	Errors   int     `json:"errors"`
	P50      float64 `json:"p50Ms"`
	P95      float64 `json:"p95Ms"`
	P99      float64 `json:"p99Ms"`
	Max      float64 `json:"maxMs"`
	Bytes    int     `json:"responseBytes"`
}

type ThroughRes struct {
	Name        string  `json:"name"`
	Concurrency int     `json:"concurrency"`
	Seconds     float64 `json:"seconds"`
	Requests    int     `json:"requests"`
	Errors      int     `json:"errors"`
	RPS         float64 `json:"rps"`
	P50         float64 `json:"p50Ms"`
	P95         float64 `json:"p95Ms"`
	P99         float64 `json:"p99Ms"`
	RSSMB       float64 `json:"rssAfterMB"`
}

type UploadResult struct {
	Count         int     `json:"count"`
	SizeMB        int     `json:"sizeMB"`
	Failed        int     `json:"failed"`
	P50           float64 `json:"p50Ms"`
	P95           float64 `json:"p95Ms"`
	MBps          float64 `json:"throughputMBps"`
	HeapBeforeMB  float64 `json:"heapInuseBeforeMB"`
	HeapPeakMB    float64 `json:"heapInusePeakMB"`
	HeapAfterMB   float64 `json:"heapInuseAfterMB"`
	RSSBeforeMB   float64 `json:"rssBeforeMB"`
	RSSPeakMB     float64 `json:"rssPeakMB"`
	RSSAfterMB    float64 `json:"rssAfterMB"`
	HeapSpikeMB   float64 `json:"heapSpikeMB"`
	RSSSpikeMB    float64 `json:"rssSpikeMB"`
	AttachedCount int     `json:"attached"`
}

func run(c config) error {
	if c.databaseURL == "" {
		return errors.New("database-url (atau BENCH_DATABASE_URL) wajib diisi: Postgres KOSONG milik benchmark")
	}
	bin, err := filepath.Abs(c.binary)
	if err != nil {
		return err
	}
	if _, err := os.Stat(bin); err != nil {
		return fmt.Errorf("binary %s tidak ada (jalankan scripts/build.sh): %w", bin, err)
	}
	if err := os.MkdirAll(c.out, 0o755); err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "kancilbench-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }() // folder sementara: gagal dihapus tidak mengubah hasil
	skip := map[string]bool{}
	for _, s := range strings.Split(c.skip, ",") {
		skip[strings.TrimSpace(s)] = true
	}

	ctx, stop := notifyContext()
	defer stop()

	res := &Results{StartedAt: time.Now().UTC().Format(time.RFC3339), Env: collectEnv(ctx, c.databaseURL, bin)}
	if st, err := os.Stat(bin); err == nil {
		res.Size = &SizeResult{Bytes: st.Size()}
	}
	if err := prepareDatabase(ctx, c.databaseURL, c.reset); err != nil {
		return err
	}
	b := &bench{c: c, bin: bin, work: work, res: res}

	// 1. Start dingin (database kosong: migrasi sistem ikut berjalan) + superuser.
	cold, err := b.coldStart(ctx)
	if err != nil {
		return err
	}
	// 2. Seed lewat server mode dev (skema dikunci di production), lalu semua pengukuran di production.
	if err := b.seed(ctx); err != nil {
		return fmt.Errorf("seed: %w", err)
	}
	if !skip["startup"] {
		if err := b.warmStarts(ctx, cold); err != nil {
			return fmt.Errorf("startup: %w", err)
		}
	}

	srv, err := b.start(ctx, "production", "main")
	if err != nil {
		return err
	}
	defer srv.stop()
	if !skip["idle"] {
		if err := b.idle(ctx, srv); err != nil {
			return fmt.Errorf("idle: %w", err)
		}
	}
	tok, err := b.login(ctx, srv.base)
	if err != nil {
		return err
	}
	if !skip["list"] {
		b.listLatency(ctx, srv)
	}
	if !skip["read"] {
		b.readThroughput(ctx, srv)
	}
	if !skip["upload"] {
		if err := b.uploadLoop(ctx, srv, tok); err != nil {
			return fmt.Errorf("upload: %w", err)
		}
	}
	srv.stop()

	js, _ := json.MarshalIndent(res, "", "  ")
	if err := os.WriteFile(filepath.Join(c.out, "results.json"), js, 0o644); err != nil {
		return err
	}
	md := renderMarkdown(res)
	if err := os.WriteFile(filepath.Join(c.out, "results.md"), []byte(md), 0o644); err != nil {
		return err
	}
	fmt.Println(md)
	return nil
}

type bench struct {
	c    config
	bin  string
	work string
	res  *Results
	seq  int
}

// ---- proses server ----

type server struct {
	cmd     *exec.Cmd
	base    string
	pid     int
	started time.Time
	done    chan struct{}
	once    sync.Once
	logf    *os.File
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// spawn menjalankan "kancil serve" dan mengembalikan tanpa menunggu siap.
func (b *bench) spawn(env, label string) (*server, error) { return b.spawnBin(b.bin, env, label) }

// spawnBin seperti spawn dengan binary tertentu dan variabel lingkungan tambahan ("KEY=value").
func (b *bench) spawnBin(bin, env, label string, extra ...string) (*server, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	b.seq++
	logf, err := os.Create(filepath.Join(b.c.out, fmt.Sprintf("server-%02d-%s.log", b.seq, label)))
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(b.work, "run")
	_ = os.MkdirAll(dir, 0o755)
	cmd := exec.Command(bin, "serve", "--http", "127.0.0.1:"+strconv.Itoa(port))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"DATABASE_URL="+b.c.databaseURL,
		"KANCIL_ENV="+env,
		"KANCIL_WRITE_MIGRATIONS=false",
		"KANCIL_METRICS_TOKEN="+metricsToken,
		"KANCIL_STORAGE_DIR="+filepath.Join(b.work, "storage"),
		"KANCIL_PUBLIC_URL=http://127.0.0.1:"+strconv.Itoa(port),
	)
	cmd.Env = append(cmd.Env, extra...)
	cmd.Stdout, cmd.Stderr = logf, logf
	s := &server{cmd: cmd, base: "http://127.0.0.1:" + strconv.Itoa(port), done: make(chan struct{}), logf: logf}
	s.started = time.Now()
	if err := cmd.Start(); err != nil {
		logf.Close()
		return nil, err
	}
	s.pid = cmd.Process.Pid
	go func() { _ = cmd.Wait(); close(s.done) }()
	return s, nil
}

// waitHealth polling /api/health sampai 200; mengembalikan waktu sejak proses dijalankan.
func (s *server) waitHealth(ctx context.Context, limit time.Duration) (time.Duration, error) {
	cl := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		select {
		case <-s.done:
			return 0, errors.New("server berhenti sebelum siap (lihat log server)")
		case <-ctx.Done():
			return 0, ctx.Err()
		default:
		}
		resp, err := cl.Get(s.base + "/api/health")
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body) // menguras body untuk memakai ulang koneksi
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return time.Since(s.started), nil
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	return 0, errors.New("server tidak siap dalam batas waktu")
}

func (s *server) stop() {
	s.once.Do(func() {
		_ = s.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-s.done:
		case <-time.After(15 * time.Second):
			_ = s.cmd.Process.Kill()
			<-s.done
		}
		s.logf.Close()
	})
}

func (b *bench) start(ctx context.Context, env, label string) (*server, error) {
	return b.startBin(ctx, b.bin, env, label)
}

func (b *bench) startBin(ctx context.Context, bin, env, label string, extra ...string) (*server, error) {
	s, err := b.spawnBin(bin, env, label, extra...)
	if err != nil {
		return nil, err
	}
	if _, err := s.waitHealth(ctx, 30*time.Second); err != nil {
		s.stop()
		return nil, err
	}
	return s, nil
}

func (b *bench) coldStart(ctx context.Context) (time.Duration, error) {
	s, err := b.spawn("production", "cold")
	if err != nil {
		return 0, err
	}
	d, err := s.waitHealth(ctx, 60*time.Second)
	if err != nil {
		s.stop()
		return 0, err
	}
	defer s.stop()
	var out map[string]any
	code, err := doJSON(ctx, http.MethodPost, s.base+"/api/admin/setup", "", map[string]string{
		"email": adminEmail, "password": adminPassword, "confirm": adminPassword,
	}, &out)
	if err != nil || code != 200 && code != 201 {
		return 0, fmt.Errorf("setup superuser: %d %v", code, err)
	}
	return d, nil
}

func (b *bench) warmStarts(ctx context.Context, cold time.Duration) error {
	r := &StartupResult{ColdMs: ms(cold)}
	for i := 0; i < b.c.startupRuns; i++ {
		s, err := b.spawn("production", "warm")
		if err != nil {
			return err
		}
		d, err := s.waitHealth(ctx, 30*time.Second)
		s.stop()
		if err != nil {
			return err
		}
		r.WarmMs = append(r.WarmMs, ms(d))
	}
	sorted := append([]float64(nil), r.WarmMs...)
	sort.Float64s(sorted)
	r.WarmMed, r.WarmP95, r.WarmMax = pct(sorted, 50), pct(sorted, 95), sorted[len(sorted)-1]
	b.res.Startup = r
	return nil
}

// ---- RAM idle ----

func (b *bench) idle(ctx context.Context, s *server) error {
	r := &IdleResult{WaitSeconds: b.c.idle.Seconds(), SeedRecords: b.c.items}
	r.RSSAfterStart = mb(readStatus(s.pid, "VmRSS"))
	deadline := time.Now().Add(b.c.idle)
	last := time.Now()
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.done:
			return errors.New("server berhenti saat idle")
		case <-time.After(250 * time.Millisecond):
		}
		if time.Since(last) >= 10*time.Second {
			r.Samples++
			last = time.Now()
			fmt.Fprintf(os.Stderr, "idle: RSS %.1f MB (%s tersisa)\n", mb(readStatus(s.pid, "VmRSS")), time.Until(deadline).Round(time.Second))
		}
	}
	r.RSSIdleMB = mb(readStatus(s.pid, "VmRSS"))
	r.RSSPeakMB = mb(readStatus(s.pid, "VmHWM"))
	r.PSSIdleMB = mb(readSmaps(s.pid, "Pss"))
	r.HeapInuseMB = mb(int64(heapInuse(ctx, s.base)))
	b.res.Idle = r
	return nil
}

// ---- auth + seed ----

func (b *bench) login(ctx context.Context, base string) (string, error) {
	var out struct {
		Token string `json:"token"`
	}
	code, err := doJSON(ctx, http.MethodPost, base+"/api/collections/_superusers/auth-with-password", "",
		map[string]string{"identity": adminEmail, "password": adminPassword}, &out)
	if err != nil || code != 200 || out.Token == "" {
		return "", fmt.Errorf("login superuser: %d %v", code, err)
	}
	return out.Token, nil
}

func (b *bench) seed(ctx context.Context) error {
	s, err := b.start(ctx, "dev", "seed")
	if err != nil {
		return err
	}
	defer s.stop()
	tok, err := b.login(ctx, s.base)
	if err != nil {
		return err
	}
	admin := func(method, path string, body any) (map[string]any, error) {
		var out map[string]any
		code, err := doJSON(ctx, method, s.base+path, tok, body, &out)
		if err != nil {
			return nil, err
		}
		if code >= 300 {
			return nil, fmt.Errorf("%s %s: %d %v", method, path, code, out["message"])
		}
		return out, nil
	}
	mk := func(name string) (string, error) {
		out, err := admin("POST", "/api/admin/collections", map[string]any{"name": name, "type": "base"})
		if err != nil {
			return "", err
		}
		return out["collection"].(map[string]any)["id"].(string), nil
	}
	itemsID, err := mk(itemsColl)
	if err != nil {
		return err
	}
	for _, f := range []map[string]any{
		{"name": "title", "type": "text", "required": true},
		{"name": "body", "type": "text"},
		{"name": "views", "type": "number"},
		{"name": "published", "type": "bool"},
	} {
		if _, err := admin("POST", "/api/admin/collections/"+itemsID+"/fields", f); err != nil {
			return err
		}
	}
	if _, err := admin("PATCH", "/api/admin/collections/"+itemsID+"/rules", map[string]any{"rules": map[string]any{"list": "@public", "view": "@public"}, "reason": "bench"}); err != nil {
		return err
	}
	filesID, err := mk(filesColl)
	if err != nil {
		return err
	}
	if _, err := admin("POST", "/api/admin/collections/"+filesID+"/fields", map[string]any{"name": "title", "type": "text"}); err != nil {
		return err
	}
	if _, err := admin("POST", "/api/admin/collections/"+filesID+"/fields", map[string]any{"name": "doc", "type": "file", "maxSizeMB": 20}); err != nil {
		return err
	}
	// Seed record: paralel dengan beberapa worker supaya cepat.
	var wg sync.WaitGroup
	var failed atomic.Int64
	next := atomic.Int64{}
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1))
				if i > b.c.items {
					return
				}
				code, err := doJSON(ctx, "POST", s.base+"/api/collections/"+itemsColl+"/records", tok, map[string]any{
					"title": fmt.Sprintf("Item %04d", i), "body": strings.Repeat("Lorem ipsum dolor sit amet. ", 8),
					"views": i % 997, "published": i%3 != 0,
				}, nil)
				if err != nil || code != 201 && code != 200 {
					failed.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	if f := failed.Load(); f > 0 {
		return fmt.Errorf("%d dari %d record seed gagal dibuat", f, b.c.items)
	}
	return nil
}

// ---- latency list ----

func (b *bench) listLatency(ctx context.Context, s *server) {
	url := s.base + "/api/collections/" + itemsColl + "/records"
	scenarios := []struct {
		name string
		urls []string
	}{
		{"list perPage=30 (bawaan)", []string{url}},
		{"list perPage=100", []string{url + "?perPage=100"}},
		{"list perPage=500 (maks)", []string{url + "?perPage=500"}},
		{"list 1.000 record (2 halaman × perPage=500)", []string{url + "?perPage=500&page=1", url + "?perPage=500&page=2"}},
		{"list 1.000 record, skipTotal=1", []string{url + "?perPage=500&page=1&skipTotal=1", url + "?perPage=500&page=2&skipTotal=1"}},
	}
	for _, sc := range scenarios {
		var lat []float64
		var errs, size int
		// pemanasan
		for i := 0; i < 10; i++ {
			for _, u := range sc.urls {
				get(u, "")
			}
		}
		for i := 0; i < b.c.listReqs; i++ {
			t0 := time.Now()
			ok := true
			size = 0
			for _, u := range sc.urls {
				n, code := get(u, "")
				size += n
				if code != 200 {
					ok = false
				}
			}
			if !ok {
				errs++
				continue
			}
			lat = append(lat, ms(time.Since(t0)))
		}
		sort.Float64s(lat)
		r := LatencyRes{Name: sc.name, Requests: b.c.listReqs, Errors: errs, Bytes: size}
		if len(lat) > 0 {
			r.P50, r.P95, r.P99, r.Max = pct(lat, 50), pct(lat, 95), pct(lat, 99), lat[len(lat)-1]
		}
		b.res.List = append(b.res.List, r)
	}
}

// ---- throughput baca ----

func (b *bench) readThroughput(ctx context.Context, s *server) {
	// id satu record untuk view
	var list struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	_, _ = doJSON(ctx, "GET", s.base+"/api/collections/"+itemsColl+"/records?perPage=1", "", nil, &list)
	targets := []struct{ name, url string }{
		{"GET /api/health", s.base + "/api/health"},
	}
	if len(list.Items) > 0 {
		targets = append(targets, struct{ name, url string }{"GET record tunggal (view)", s.base + "/api/collections/" + itemsColl + "/records/" + list.Items[0].ID})
	}
	targets = append(targets, struct{ name, url string }{"GET list perPage=30", s.base + "/api/collections/" + itemsColl + "/records"})
	for _, t := range targets {
		var mu sync.Mutex
		var lat []float64
		var errs int
		stop := time.Now().Add(b.c.readDur)
		var wg sync.WaitGroup
		cl := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: b.c.readConc}}
		t0 := time.Now()
		for w := 0; w < b.c.readConc; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				var local []float64
				var e int
				for time.Now().Before(stop) {
					st := time.Now()
					resp, err := cl.Get(t.url)
					if err != nil {
						e++
						continue
					}
					_, _ = io.Copy(io.Discard, resp.Body) // menguras body untuk memakai ulang koneksi
					resp.Body.Close()
					if resp.StatusCode != 200 {
						e++
						continue
					}
					local = append(local, ms(time.Since(st)))
				}
				mu.Lock()
				lat = append(lat, local...)
				errs += e
				mu.Unlock()
			}()
		}
		wg.Wait()
		el := time.Since(t0).Seconds()
		sort.Float64s(lat)
		b.res.Read = append(b.res.Read, ThroughRes{
			Name: t.name, Concurrency: b.c.readConc, Seconds: el, Requests: len(lat), Errors: errs,
			RPS: float64(len(lat)) / el, P50: pct(lat, 50), P95: pct(lat, 95), P99: pct(lat, 99),
			RSSMB: mb(readStatus(s.pid, "VmRSS")),
		})
	}
}

// ---- upload ----

func (b *bench) uploadLoop(ctx context.Context, s *server, tok string) error {
	size := b.c.uploadMB << 20
	r := &UploadResult{Count: b.c.uploads, SizeMB: b.c.uploadMB}
	r.HeapBeforeMB = mb(int64(heapInuse(ctx, s.base)))
	r.RSSBeforeMB = mb(readStatus(s.pid, "VmRSS"))
	var peakHeap, peakRSS atomic.Int64
	stopPoll := make(chan struct{})
	pollDone := make(chan struct{})
	go func() {
		defer close(pollDone)
		for {
			select {
			case <-stopPoll:
				return
			case <-time.After(20 * time.Millisecond):
			}
			if v := readStatus(s.pid, "VmRSS"); v > peakRSS.Load() {
				peakRSS.Store(v)
			}
			if v := int64(heapInuse(ctx, s.base)); v > peakHeap.Load() {
				peakHeap.Store(v)
			}
		}
	}()
	payload := make([]byte, size)
	var lat []float64
	t0 := time.Now()
	for i := 0; i < b.c.uploads; i++ {
		if _, err := rand.Read(payload); err != nil { // acak: tidak bisa dikompres, magic bytes = octet-stream
			return err
		}
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="bench-%02d.bin"`, i))
		h.Set("Content-Type", "application/octet-stream")
		pw, err := mw.CreatePart(h)
		if err != nil {
			return err
		}
		if _, err := pw.Write(payload); err != nil {
			return err
		}
		if err := mw.Close(); err != nil {
			return err
		}
		st := time.Now()
		req, _ := http.NewRequestWithContext(ctx, "POST", s.base+"/api/files?collection="+filesColl+"&field=doc", &body)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			r.Failed++
			continue
		}
		var f struct {
			ID string `json:"id"`
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			fmt.Fprintf(os.Stderr, "upload %d: %d %s\n", i, resp.StatusCode, strings.TrimSpace(string(raw)))
			r.Failed++
			continue
		}
		_ = json.Unmarshal(raw, &f)
		lat = append(lat, ms(time.Since(st)))
		// Pasang ke record supaya kuota pending (10 per pengguna) tidak tercapai: unggahan nyata = berkas terpasang.
		code, _ := doJSON(ctx, "POST", s.base+"/api/collections/"+filesColl+"/records", tok, map[string]any{"title": fmt.Sprintf("upload %d", i), "doc": f.ID}, nil)
		if code == 200 || code == 201 {
			r.AttachedCount++
		}
	}
	el := time.Since(t0).Seconds()
	close(stopPoll)
	<-pollDone
	sort.Float64s(lat)
	if len(lat) > 0 {
		r.P50, r.P95 = pct(lat, 50), pct(lat, 95)
		r.MBps = float64(len(lat)*b.c.uploadMB) / el
	}
	r.HeapPeakMB, r.RSSPeakMB = mb(peakHeap.Load()), mb(peakRSS.Load())
	r.HeapAfterMB = mb(int64(heapInuse(ctx, s.base)))
	r.RSSAfterMB = mb(readStatus(s.pid, "VmRSS"))
	r.HeapSpikeMB = r.HeapPeakMB - r.HeapBeforeMB
	r.RSSSpikeMB = r.RSSPeakMB - r.RSSBeforeMB
	b.res.Upload = r
	return nil
}

// ---- util ----

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// mb: megabyte DESIMAL (1 MB = 1.000.000 byte), satuan yang sama dengan gerbang ukuran di CI.
func mb(b int64) float64 { return float64(b) / 1e6 }

// pct persentil nearest-rank dari slice terurut.
func pct(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted))*p/100+0.9999999) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func doJSON(ctx context.Context, method, url, token string, body, out any) (int, error) {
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
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil {
		_ = json.Unmarshal(raw, out)
	}
	return resp.StatusCode, nil
}

var plainClient = &http.Client{Timeout: 30 * time.Second}

// get mengembalikan ukuran body dan status.
func get(url, token string) (int, int) {
	req, _ := http.NewRequest("GET", url, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := plainClient.Do(req)
	if err != nil {
		return 0, 0
	}
	n, _ := io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return int(n), resp.StatusCode
}

// readStatus nilai baris /proc/<pid>/status (kB) dalam byte; 0 bila tidak terbaca.
func readStatus(pid int, key string) int64 {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0
	}
	for _, ln := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(ln, key+":") {
			f := strings.Fields(ln)
			if len(f) >= 2 {
				n, _ := strconv.ParseInt(f[1], 10, 64)
				return n << 10
			}
		}
	}
	return 0
}

func readSmaps(pid int, key string) int64 {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/smaps_rollup", pid))
	if err != nil {
		return 0
	}
	for _, ln := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(ln, key+":") {
			f := strings.Fields(ln)
			if len(f) >= 2 {
				n, _ := strconv.ParseInt(f[1], 10, 64)
				return n << 10
			}
		}
	}
	return 0
}

// heapInuse membaca go_memstats_bytes{kind="heap_inuse"} dari /api/metrics.
func heapInuse(ctx context.Context, base string) float64 {
	req, _ := http.NewRequestWithContext(ctx, "GET", base+"/api/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+metricsToken)
	resp, err := plainClient.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	for _, ln := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(ln, `go_memstats_bytes{kind="heap_inuse"}`) {
			f := strings.Fields(ln)
			v, _ := strconv.ParseFloat(f[len(f)-1], 64)
			return v
		}
	}
	return 0
}

func prepareDatabase(ctx context.Context, url string, reset bool) error {
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return fmt.Errorf("database-url tidak bisa dihubungi: %w", err)
	}
	defer conn.Close(ctx)
	var n int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public'`).Scan(&n); err != nil {
		return err
	}
	if n > 0 && !reset {
		return fmt.Errorf("database tidak kosong (%d tabel di schema public): pakai database khusus benchmark atau tambahkan -reset", n)
	}
	if n > 0 {
		if _, err := conn.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
			return err
		}
	}
	return nil
}

func collectEnv(ctx context.Context, dsn, bin string) Env {
	e := Env{Go: runtime.Version(), Cores: runtime.NumCPU(), OS: runtime.GOOS + "/" + runtime.GOARCH}
	e.Commit = strings.TrimSpace(out("git", "rev-parse", "--short", "HEAD"))
	if e.Commit != "" && strings.TrimSpace(out("git", "status", "--porcelain", "--untracked-files=no")) != "" {
		e.Commit += "+dirty"
	}
	e.Version = strings.TrimSpace(out(bin, "version"))
	e.Kernel = strings.TrimSpace(out("uname", "-sr"))
	if raw, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(ln, "model name") {
				if i := strings.Index(ln, ":"); i >= 0 {
					e.CPU = strings.TrimSpace(ln[i+1:])
				}
				break
			}
		}
	}
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(ln, "MemTotal:") {
				f := strings.Fields(ln)
				kb, _ := strconv.Atoi(f[1])
				e.MemTotalMB = kb / 1024
			}
		}
	}
	if conn, err := pgx.Connect(ctx, dsn); err == nil {
		defer conn.Close(ctx)
		var v string
		if conn.QueryRow(ctx, `SHOW server_version`).Scan(&v) == nil {
			e.Postgres = v
		}
	}
	return e
}

func out(name string, args ...string) string {
	b, _ := exec.Command(name, args...).Output()
	return string(b)
}
