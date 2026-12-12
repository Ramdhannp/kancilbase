// Command comparebench membandingkan KancilBase dengan PocketBase dan Supabase (PostgREST + GoTrue)
// lewat skenario HTTP yang sama (P3-F6): list, create, login password, dan realtime ringan.
//
// Penggerak ini TIDAK menjalankan server; ia hanya memukul URL yang diberikan (skrip
// bench/compare/run.sh yang menyalakan produk dan mencatat versinya). Pemakaian:
//
//	go run ./bench/cmd/comparebench -target kancilbase -base http://127.0.0.1:8090 -out out/kancilbase.json
//
// Semua angka diukur dari respons nyata; skenario yang tidak didukung/tidak bisa dijalankan dilaporkan
// sebagai "tidak diukur" beserta alasannya, tidak pernah diisi tangan.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type config struct {
	target, base, out, label string
	adminEmail, adminPass    string
	userEmail, userPass      string
	pgDSN, apikey            string
	authBase, restBase       string
	seed, warmup             int
	phase, render            string
	seqReqs, conc            int
	dur                      time.Duration
	authReqs, authConc       int
	rtSubs, rtEvents, rtRate int
	procs                    multiFlag
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// Result adalah satu skenario. Skipped berisi alasan bila tidak diukur.
type Result struct {
	Name    string  `json:"name"`
	Skipped string  `json:"skipped,omitempty"`
	Seq     *Lat    `json:"sequential,omitempty"`
	Load    *Load   `json:"concurrent,omitempty"`
	RT      *RTRes  `json:"realtime,omitempty"`
	Notes   string  `json:"notes,omitempty"`
	Secs    float64 `json:"scenario_seconds,omitempty"`
}

// Lat memuat persentil nearest-rank dalam ms.
type Lat struct {
	N      int     `json:"n"`
	Errors int     `json:"errors"`
	P50    float64 `json:"p50_ms"`
	P95    float64 `json:"p95_ms"`
	P99    float64 `json:"p99_ms"`
	Max    float64 `json:"max_ms"`
}

type Load struct {
	Conc     int     `json:"connections"`
	Seconds  float64 `json:"seconds"`
	Requests int     `json:"requests"`
	Errors   int     `json:"errors"`
	RPS      float64 `json:"rps"`
	P50      float64 `json:"p50_ms"`
	P95      float64 `json:"p95_ms"`
	P99      float64 `json:"p99_ms"`
}

type ProcRes struct {
	Name     string  `json:"name"`
	Procs    int     `json:"processes"`
	RSSStart float64 `json:"rss_mb_before"`
	RSSEnd   float64 `json:"rss_mb_after"`
	PSSEnd   float64 `json:"pss_mb_after"`
}

type Report struct {
	Target  string    `json:"target"`
	Label   string    `json:"label"`
	Time    string    `json:"time"`
	Machine Machine   `json:"machine"`
	Seed    int       `json:"seed_records"`
	Params  string    `json:"params"`
	Results []Result  `json:"results"`
	Procs   []ProcRes `json:"processes,omitempty"`
}

func main() {
	var c config
	flag.StringVar(&c.target, "target", "", "kancilbase | pocketbase | supabase")
	flag.StringVar(&c.base, "base", "", "URL dasar API (kancilbase/pocketbase)")
	flag.StringVar(&c.authBase, "auth-base", "", "supabase: URL GoTrue, mis. http://127.0.0.1:9999 (bawaan: <base>/auth/v1)")
	flag.StringVar(&c.restBase, "rest-base", "", "supabase: URL PostgREST, mis. http://127.0.0.1:3000 (bawaan: <base>/rest/v1)")
	flag.StringVar(&c.apikey, "apikey", "", "supabase: nilai header apikey (anon key) bila lewat gateway")
	flag.StringVar(&c.pgDSN, "pg-dsn", "", "supabase: DSN Postgres (superuser) untuk membuat tabel + RLS")
	flag.StringVar(&c.out, "out", "", "berkas JSON hasil (bawaan: stdout)")
	flag.StringVar(&c.label, "label", "", "label bebas (mis. versi produk) yang dicatat di hasil")
	flag.StringVar(&c.adminEmail, "admin-email", "bench-admin@example.com", "superuser (kancilbase/pocketbase)")
	flag.StringVar(&c.adminPass, "admin-pass", "bench-correct-horse-battery-9", "password superuser")
	flag.StringVar(&c.userEmail, "user-email", "tester@example.com", "akun uji yang login di semua skenario")
	flag.StringVar(&c.userPass, "user-pass", "Correct-Horse-Staple-2026", "password akun uji")
	flag.StringVar(&c.phase, "phase", "all", "setup (skema+akun+seed saja) | measure (ukur saja) | all")
	flag.StringVar(&c.render, "render", "", "mode render: glob berkas hasil JSON (boleh dipisah koma) → tabel Markdown di stdout")
	flag.IntVar(&c.seed, "seed", 1000, "jumlah record awal")
	flag.IntVar(&c.warmup, "warmup", 20, "permintaan pemanasan per skenario")
	flag.IntVar(&c.seqReqs, "seq", 300, "permintaan berurutan per skenario (latency 1 koneksi)")
	flag.IntVar(&c.conc, "conc", 32, "koneksi bersamaan untuk throughput list/create")
	flag.DurationVar(&c.dur, "dur", 10*time.Second, "durasi tiap uji throughput")
	flag.IntVar(&c.authReqs, "auth-reqs", 100, "login berurutan (hash password sengaja mahal)")
	flag.IntVar(&c.authConc, "auth-conc", 4, "koneksi bersamaan untuk throughput login")
	flag.IntVar(&c.rtSubs, "rt-subs", 50, "jumlah pelanggan realtime")
	flag.IntVar(&c.rtEvents, "rt-events", 100, "jumlah record yang ditulis selama uji realtime")
	flag.IntVar(&c.rtRate, "rt-rate", 20, "record per detik pada uji realtime")
	flag.Var(&c.procs, "proc", "nama=regex cmdline proses yang dicatat RSS/PSS-nya (boleh berulang)")
	flag.Parse()

	if c.render != "" {
		md, err := renderMarkdown(strings.Split(c.render, ","))
		if err != nil {
			fmt.Fprintln(os.Stderr, "comparebench:", err)
			os.Exit(1)
		}
		fmt.Print(md)
		return
	}
	if err := run(c); err != nil {
		fmt.Fprintln(os.Stderr, "comparebench:", err)
		os.Exit(1)
	}
}

func run(c config) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	a, err := newAdapter(&c)
	if err != nil {
		return err
	}
	rep := &Report{Target: c.target, Label: c.label, Time: time.Now().UTC().Format(time.RFC3339), Seed: c.seed,
		Machine: collectMachine(),
		Params: fmt.Sprintf("seq=%d conc=%d dur=%s auth=%d×/conc %d rt=%d subs, %d events @ %d/s, warmup=%d",
			c.seqReqs, c.conc, c.dur, c.authReqs, c.authConc, c.rtSubs, c.rtEvents, c.rtRate, c.warmup)}

	if c.phase != "setup" && c.phase != "measure" && c.phase != "all" {
		return fmt.Errorf("-phase harus setup, measure, atau all")
	}
	if c.phase != "measure" {
		logf("setup %s (%d record)…", c.target, c.seed)
		if err := a.Setup(ctx); err != nil {
			return fmt.Errorf("setup: %w", err)
		}
	}
	if c.phase == "setup" {
		return nil
	}
	tok, err := a.Login(ctx)
	if err != nil {
		return fmt.Errorf("login akun uji: %w", err)
	}
	before := procSnapshot(c.procs)

	rep.Results = append(rep.Results,
		scenario(ctx, "list", "GET 30 record (halaman pertama, perPage/limit=30), terotentikasi", c, func(ctx context.Context, _ int) error { return a.List(ctx, tok) }, c.seqReqs, c.conc),
		scenario(ctx, "create", "POST 1 record (4 field), terotentikasi, respons memuat record", c, func(ctx context.Context, i int) error { return a.Create(ctx, tok, i) }, c.seqReqs, c.conc),
		scenario(ctx, "auth", "login email+password (hash password: lihat catatan metodologi)", c, func(ctx context.Context, _ int) error { _, err := a.Login(ctx); return err }, c.authReqs, c.authConc),
	)
	rep.Results = append(rep.Results, realtimeScenario(ctx, a, tok, c))
	rep.Procs = procReport(c.procs, before)

	b, _ := json.MarshalIndent(rep, "", "  ")
	if c.out == "" {
		fmt.Println(string(b))
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(c.out), 0o755); err != nil {
		return err
	}
	return os.WriteFile(c.out, append(b, '\n'), 0o644)
}

func logf(f string, a ...any) {
	fmt.Fprintf(os.Stderr, "[%s] %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(f, a...))
}

type op func(ctx context.Context, i int) error

// scenario menjalankan: pemanasan, N permintaan berurutan (1 koneksi), lalu uji bersamaan selama dur.
func scenario(ctx context.Context, name, desc string, c config, f op, seqN, conc int) Result {
	r := Result{Name: name, Notes: desc}
	start := time.Now()
	logf("%s: pemanasan + %d berurutan + %d koneksi × %s", name, seqN, conc, c.dur)
	for i := 0; i < c.warmup && ctx.Err() == nil; i++ { // pemanasan ringan: cukup mengisi koneksi dan cache
		if err := f(ctx, -1-i); err != nil {
			r.Skipped = "gagal sejak permintaan pertama: " + err.Error()
			return r
		}
	}
	var seq []float64
	errs := 0
	for i := 0; i < seqN && ctx.Err() == nil; i++ {
		t := time.Now()
		if f(ctx, i) != nil {
			errs++
			continue
		}
		seq = append(seq, ms(time.Since(t)))
	}
	r.Seq = latOf(seq, errs)
	r.Load = loadRun(ctx, f, conc, c.dur, seqN)
	r.Secs = time.Since(start).Seconds()
	return r
}

func loadRun(ctx context.Context, f op, conc int, dur time.Duration, idBase int) *Load {
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		all  []float64
		errs atomic.Int64
		next atomic.Int64
	)
	next.Store(int64(idBase))
	end := time.Now().Add(dur)
	t0 := time.Now()
	for w := 0; w < conc; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var mine []float64
			for time.Now().Before(end) && ctx.Err() == nil {
				t := time.Now()
				if f(ctx, int(next.Add(1))) != nil {
					errs.Add(1)
					continue
				}
				mine = append(mine, ms(time.Since(t)))
			}
			mu.Lock()
			all = append(all, mine...)
			mu.Unlock()
		}()
	}
	wg.Wait()
	secs := time.Since(t0).Seconds()
	l := latOf(all, int(errs.Load()))
	return &Load{Conc: conc, Seconds: round(secs, 2), Requests: len(all), Errors: int(errs.Load()),
		RPS: round(float64(len(all))/secs, 1), P50: l.P50, P95: l.P95, P99: l.P99}
}

func latOf(v []float64, errs int) *Lat {
	l := &Lat{N: len(v), Errors: errs}
	if len(v) == 0 {
		return l
	}
	sort.Float64s(v)
	l.P50, l.P95, l.P99, l.Max = round(pct(v, 50), 2), round(pct(v, 95), 2), round(pct(v, 99), 2), round(v[len(v)-1], 2)
	return l
}

// pct: persentil nearest-rank pada slice terurut.
func pct(s []float64, p float64) float64 {
	k := int(float64(len(s))*p/100 + 0.999999)
	if k < 1 {
		k = 1
	}
	if k > len(s) {
		k = len(s)
	}
	return s[k-1]
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
func round(v float64, n int) float64 {
	p := 1.0
	for i := 0; i < n; i++ {
		p *= 10
	}
	return float64(int64(v*p+0.5)) / p
}

// httpClient dibagi semua skenario; koneksi keep-alive cukup untuk conc terbesar.
var httpClient = &http.Client{Transport: &http.Transport{MaxIdleConns: 512, MaxIdleConnsPerHost: 512, IdleConnTimeout: 90 * time.Second}}

type Machine struct {
	CPU, OS, Kernel, Go string
	Cores               int
	RAMMB               int
}

func collectMachine() Machine {
	m := Machine{Cores: runtime.NumCPU(), Go: runtime.Version(), OS: runtime.GOOS + "/" + runtime.GOARCH}
	if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(l, "model name") {
				m.CPU = strings.TrimSpace(l[strings.Index(l, ":")+1:])
				break
			}
		}
	}
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		var kb int
		_, _ = fmt.Sscanf(string(b), "MemTotal: %d kB", &kb)
		m.RAMMB = kb / 1024
	}
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		m.Kernel = strings.TrimSpace(string(b))
	}
	return m
}
