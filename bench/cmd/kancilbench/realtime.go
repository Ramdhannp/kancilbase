package main

// Skenario realtime (P3-D2): 1.000 koneksi SSE @ 50 event/detik, latency event sampai klien, event hilang/duplikat,
// RAM/CPU server, dan throughput write dengan/tanpa outbox dan dengan/tanpa subscriber.
//
//	kancilbench -scenario realtime -binary ./kancil -database-url … [-binary-noutbox ./kancil-noutbox]
//
// Definisi latency: dari sesaat sebelum POST record dikirim penerbit sampai klien SSE selesai membaca event itu
// (jadi termasuk commit write). Jam penerbit dan klien sama (satu proses), jadi tidak ada selisih jam.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
)

const rtColl = "rt_items"

type rtConfig struct {
	subs        int
	rate        int
	duration    time.Duration
	drain       time.Duration
	writeDur    time.Duration
	writeConc   int
	writeRounds int
	noOutbox    string
	sweep       string
	sweepDur    time.Duration
}

func registerRealtimeFlags(c *config) {
	flag.IntVar(&c.rt.subs, "rt-subscribers", 1000, "jumlah koneksi SSE anonim")
	flag.IntVar(&c.rt.rate, "rt-rate", 50, "event per detik dari penerbit")
	flag.DurationVar(&c.rt.duration, "rt-duration", 5*time.Minute, "lama beban berkelanjutan (minimal 5m untuk angka resmi)")
	flag.DurationVar(&c.rt.drain, "rt-drain", 10*time.Second, "jeda setelah event terakhir sebelum menghitung event yang hilang")
	flag.DurationVar(&c.rt.writeDur, "rt-write-duration", 20*time.Second, "lama tiap fase throughput write")
	flag.IntVar(&c.rt.writeConc, "rt-write-concurrency", 16, "penulis bersamaan pada throughput write")
	flag.IntVar(&c.rt.writeRounds, "rt-write-rounds", 3, "putaran fase write (varian bergantian, median dilaporkan)")
	flag.StringVar(&c.rt.sweep, "rt-sweep", "100,200,400", "laju event/detik tambahan (dipisah koma) untuk mencari batas fan-out dengan semua subscriber; kosong = lewati")
	flag.DurationVar(&c.rt.sweepDur, "rt-sweep-duration", 15*time.Second, "lama tiap langkah sapuan laju")
	flag.StringVar(&c.rt.noOutbox, "binary-noutbox", "", "binary kancil dengan emit() dimatikan (bench/realtime/noutbox.patch) untuk mengukur overhead outbox")
}

type WriteVariant struct {
	Name     string  `json:"name"`
	Round    int     `json:"round"`
	Requests int     `json:"requests"`
	Errors   int     `json:"errors"`
	RPS      float64 `json:"rps"`
	P50      float64 `json:"p50Ms"`
	P95      float64 `json:"p95Ms"`
	// Hanya varian dengan subscriber.
	Delivered     int64   `json:"delivered,omitempty"`
	ExpectedDeliv int64   `json:"expectedDeliveries,omitempty"`
	SlowDisconn   int     `json:"slowDisconnects,omitempty"`
	RSSMB         float64 `json:"serverRSSMB"`
}

type WriteSummary struct {
	Name      string    `json:"name"`
	MedianRPS float64   `json:"medianRPS"`
	AllRPS    []float64 `json:"allRPS"`
}

type LoadResult struct {
	Subscribers        int            `json:"subscribers"`
	Connected          int            `json:"connected"`
	ConnectFailed      int            `json:"connectFailed"`
	ConnectSeconds     float64        `json:"connectSeconds"`
	TargetRate         int            `json:"targetEventsPerSec"`
	DurationSec        float64        `json:"durationSeconds"`
	Published          int64          `json:"published"`
	PublishErrors      int64          `json:"publishErrors"`
	AchievedRate       float64        `json:"achievedEventsPerSec"`
	PublishP50         float64        `json:"publishP50Ms"`
	PublishP95         float64        `json:"publishP95Ms"`
	ExpectedDeliveries int64          `json:"expectedDeliveries"`
	Received           int64          `json:"received"`
	Missing            int64          `json:"missing"`
	Duplicates         int64          `json:"duplicates"`
	ClientsWithLoss    int            `json:"clientsWithLoss"`
	Disconnects        int            `json:"unexpectedDisconnects"`
	DisconnectReasons  map[string]int `json:"disconnectReasons,omitempty"`
	LatP50             float64        `json:"latencyP50Ms"`
	LatP95             float64        `json:"latencyP95Ms"`
	LatP99             float64        `json:"latencyP99Ms"`
	LatMax             float64        `json:"latencyMaxMs"`
	RSSBeforeMB        float64        `json:"serverRSSBeforeConnectMB"`
	RSSConnectedMB     float64        `json:"serverRSSConnectedMB"`
	RSSPeakMB          float64        `json:"serverRSSPeakMB"`
	RSSEndMB           float64        `json:"serverRSSEndMB"`
	HeapPeakMB         float64        `json:"serverHeapInusePeakMB"`
	CPUAvgPct          float64        `json:"serverCPUAvgPercentOfOneCore"`
	CPUPeakPct         float64        `json:"serverCPUPeakPercentOfOneCore"`
	Samples            int            `json:"samples"`
}

type RTResults struct {
	Env       Env            `json:"env"`
	StartedAt string         `json:"startedAt"`
	Writes    []WriteVariant `json:"writes,omitempty"`
	Summary   []WriteSummary `json:"writeSummary,omitempty"`
	// Overhead outbox = (tanpa outbox − dengan outbox) / tanpa outbox, dari median RPS. nil = tidak diukur.
	OutboxOverheadPct *float64     `json:"outboxOverheadPercent,omitempty"`
	SubscriberCostPct *float64     `json:"subscriberCostPercent,omitempty"`
	Load              *LoadResult  `json:"load,omitempty"`
	Sweep             []LoadResult `json:"sweep,omitempty"`
}

func runRealtime(c config) error {
	if c.databaseURL == "" {
		return errors.New("database-url (atau BENCH_DATABASE_URL) wajib diisi: Postgres KOSONG milik benchmark")
	}
	bin, err := filepath.Abs(c.binary)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.out, 0o755); err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "kancilbench-rt-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }() // folder sementara
	noBin := ""
	if c.rt.noOutbox != "" {
		if noBin, err = filepath.Abs(c.rt.noOutbox); err != nil {
			return err
		}
	}
	ctx, stop := notifyContext()
	defer stop()

	res := &RTResults{StartedAt: time.Now().UTC().Format(time.RFC3339), Env: collectEnv(ctx, c.databaseURL, bin)}
	if err := prepareDatabase(ctx, c.databaseURL, c.reset); err != nil {
		return err
	}
	b := &bench{c: c, bin: bin, work: work, res: &Results{}}
	if _, err := b.coldStart(ctx); err != nil {
		return err
	}
	if err := b.seedRealtime(ctx); err != nil {
		return fmt.Errorf("seed: %w", err)
	}
	skip := map[string]bool{}
	for _, s := range strings.Split(c.skip, ",") {
		skip[strings.TrimSpace(s)] = true
	}

	if !skip["write"] {
		if err := b.writePhases(ctx, res, noBin); err != nil {
			return fmt.Errorf("write: %w", err)
		}
	}
	if !skip["load"] {
		lr, err := b.sustainedLoad(ctx, c.rt.rate, c.rt.duration, "load")
		if err != nil {
			return fmt.Errorf("load: %w", err)
		}
		res.Load = lr
	}
	if !skip["sweep"] && c.rt.sweep != "" {
		for _, f := range strings.Split(c.rt.sweep, ",") {
			rate, err := strconv.Atoi(strings.TrimSpace(f))
			if err != nil || rate < 1 {
				return fmt.Errorf("-rt-sweep %q tidak valid", f)
			}
			lr, err := b.sustainedLoad(ctx, rate, c.rt.sweepDur, "sweep")
			if err != nil {
				return fmt.Errorf("sweep %d/detik: %w", rate, err)
			}
			res.Sweep = append(res.Sweep, *lr)
		}
	}

	js, _ := json.MarshalIndent(res, "", "  ")
	if err := os.WriteFile(filepath.Join(c.out, "realtime-results.json"), js, 0o644); err != nil {
		return err
	}
	md := renderRealtime(res, c)
	if err := os.WriteFile(filepath.Join(c.out, "realtime-results.md"), []byte(md), 0o644); err != nil {
		return err
	}
	fmt.Println(md)
	return nil
}

// rtEnv: batas koneksi anonim dinaikkan untuk uji dari satu mesin (bawaan 20 per alamat, 1.000 total; #65).
func rtEnv() []string {
	return []string{"KANCIL_REALTIME_ANON_MAX=5000", "KANCIL_REALTIME_ANON_PER_IP=5000"}
}

func (b *bench) seedRealtime(ctx context.Context) error {
	s, err := b.start(ctx, "dev", "seed-rt")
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
	out, err := admin("POST", "/api/admin/collections", map[string]any{"name": rtColl, "type": "base"})
	if err != nil {
		return err
	}
	id := out["collection"].(map[string]any)["id"].(string)
	for _, f := range []map[string]any{
		{"name": "title", "type": "text"},
		{"name": "seq", "type": "number"},
		{"name": "sent_us", "type": "number"},
	} {
		if _, err := admin("POST", "/api/admin/collections/"+id+"/fields", f); err != nil {
			return err
		}
	}
	// list/view publik: subscriber anonim lolos rule view (dinilai di memori), create hanya superuser.
	_, err = admin("PATCH", "/api/admin/collections/"+id+"/rules", map[string]any{"rules": map[string]any{"list": "@public", "view": "@public"}, "reason": "bench"})
	return err
}

func (b *bench) truncateRT(ctx context.Context) error {
	conn, err := pgx.Connect(ctx, b.c.databaseURL)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, `TRUNCATE `+rtColl+`, _realtime_outbox, _realtime_connections RESTART IDENTITY`)
	return err
}

// ---- throughput write ----

func (b *bench) writePhases(ctx context.Context, res *RTResults, noBin string) error {
	type variant struct {
		name string
		bin  string
		subs bool
	}
	var vs []variant
	if noBin != "" {
		vs = append(vs, variant{"tanpa outbox (emit dimatikan)", noBin, false})
	}
	vs = append(vs, variant{"dengan outbox, tanpa subscriber", b.bin, false})
	vs = append(vs, variant{fmt.Sprintf("dengan outbox, %d subscriber", b.c.rt.subs), b.bin, true})

	by := map[string][]float64{}
	for round := 1; round <= b.c.rt.writeRounds; round++ {
		for _, v := range vs {
			if err := b.truncateRT(ctx); err != nil {
				return err
			}
			wv, err := b.writeOnce(ctx, v.name, v.bin, v.subs, round)
			if err != nil {
				return err
			}
			res.Writes = append(res.Writes, *wv)
			by[v.name] = append(by[v.name], wv.RPS)
			fmt.Fprintf(os.Stderr, "write %-45s putaran %d: %.0f req/detik\n", v.name, round, wv.RPS)
		}
	}
	med := map[string]float64{}
	for _, v := range vs {
		all := append([]float64(nil), by[v.name]...)
		sort.Float64s(all)
		med[v.name] = all[(len(all)-1)/2]
		res.Summary = append(res.Summary, WriteSummary{Name: v.name, MedianRPS: med[v.name], AllRPS: by[v.name]})
	}
	if noBin != "" {
		o := (med[vs[0].name] - med[vs[1].name]) * 100 / med[vs[0].name]
		res.OutboxOverheadPct = &o
	}
	last := len(vs) - 1
	sc := (med[vs[last-1].name] - med[vs[last].name]) * 100 / med[vs[last-1].name]
	res.SubscriberCostPct = &sc
	return nil
}

func (b *bench) writeOnce(ctx context.Context, name, bin string, subs bool, round int) (*WriteVariant, error) {
	s, err := b.startBin(ctx, bin, "production", "write", rtEnv()...)
	if err != nil {
		return nil, err
	}
	defer s.stop()
	tok, err := b.login(ctx, s.base)
	if err != nil {
		return nil, err
	}
	wv := &WriteVariant{Name: name, Round: round}
	var run *rtRun
	if subs {
		run = newRTRun(s, b.c.rt.subs, 0, false)
		if err := run.connect(ctx); err != nil {
			return nil, err
		}
		defer run.close()
	}
	cl := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: b.c.rt.writeConc * 2}}
	url := s.base + "/api/collections/" + rtColl + "/records"
	var mu sync.Mutex
	var lat []float64
	var errs int
	var seq atomic.Int64
	stop := time.Now().Add(b.c.rt.writeDur)
	var wg sync.WaitGroup
	t0 := time.Now()
	for w := 0; w < b.c.rt.writeConc; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var local []float64
			var e int
			for time.Now().Before(stop) && ctx.Err() == nil {
				n := seq.Add(1)
				st := time.Now()
				code, err := postJSON(cl, url, tok, `{"title":"w","seq":`+strconv.FormatInt(n, 10)+`,"sent_us":0}`)
				if err != nil || code != 200 && code != 201 {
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
	wv.Requests, wv.Errors, wv.RPS = len(lat), errs, float64(len(lat))/el
	wv.P50, wv.P95 = pct(lat, 50), pct(lat, 95)
	wv.RSSMB = mb(readStatus(s.pid, "VmRSS"))
	if run != nil {
		time.Sleep(2 * time.Second) // beri waktu pengiriman terakhir
		wv.Delivered = run.received.Load()
		wv.ExpectedDeliv = int64(len(lat)) * int64(run.connected.Load())
		wv.SlowDisconn = int(run.reasons.get("slow"))
	}
	return wv, nil
}

func postJSON(cl *http.Client, url, tok, body string) (int, error) {
	req, _ := http.NewRequest("POST", url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := cl.Do(req)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, resp.Body) // kuras body supaya koneksi dipakai ulang
	resp.Body.Close()
	return resp.StatusCode, nil
}

// ---- klien SSE ----

type counter struct {
	mu sync.Mutex
	m  map[string]int64
}

func (c *counter) add(k string) {
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]int64{}
	}
	c.m[k]++
	c.mu.Unlock()
}
func (c *counter) get(k string) int64 { c.mu.Lock(); defer c.mu.Unlock(); return c.m[k] }

// latHist histogram log untuk latency (mikrodetik), tanpa menyimpan jutaan sampel.
type latHist struct {
	buckets [2048]atomic.Int64
	max     atomic.Int64
	n       atomic.Int64
}

func histIdx(us int64) int {
	if us < 1 {
		us = 1
	}
	i := int(math.Log2(float64(us)) * 64)
	if i >= 2048 {
		i = 2047
	}
	return i
}

func (h *latHist) add(us int64) {
	h.buckets[histIdx(us)].Add(1)
	h.n.Add(1)
	for {
		m := h.max.Load()
		if us <= m || h.max.CompareAndSwap(m, us) {
			return
		}
	}
}

// quantile nilai (ms) di persentil p; batas atas bucket.
func (h *latHist) quantile(p float64) float64 {
	n := h.n.Load()
	if n == 0 {
		return 0
	}
	target := int64(math.Ceil(float64(n) * p / 100))
	var cum int64
	for i := range h.buckets {
		cum += h.buckets[i].Load()
		if cum >= target {
			return math.Pow(2, float64(i+1)/64) / 1000
		}
	}
	return float64(h.max.Load()) / 1000
}

// rtRun himpunan klien SSE. parse=false: hanya menghitung event (tanpa decode JSON) untuk fase write.
type rtRun struct {
	s          *server
	n          int
	maxSeq     int
	parse      bool
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	ready      sync.WaitGroup
	connected  atomic.Int64
	failed     atomic.Int64
	received   atomic.Int64
	dups       atomic.Int64
	unexpected atomic.Int64
	reasons    counter
	hist       latHist
	bits       [][]uint64
	closing    atomic.Bool
}

func newRTRun(s *server, n, maxSeq int, parse bool) *rtRun {
	r := &rtRun{s: s, n: n, maxSeq: maxSeq, parse: parse}
	if parse {
		r.bits = make([][]uint64, n)
		for i := range r.bits {
			r.bits[i] = make([]uint64, (maxSeq+64)/64+1)
		}
	}
	return r
}

// connect membuka n koneksi (bertahap) dan menunggu semuanya menerima event "connect".
func (r *rtRun) connect(ctx context.Context) error {
	cctx, cancel := context.WithCancel(ctx)
	r.cancel = cancel
	tr := &http.Transport{MaxIdleConnsPerHost: r.n + 10, DisableCompression: true, MaxConnsPerHost: 0}
	cl := &http.Client{Transport: tr}
	r.ready.Add(r.n)
	for i := 0; i < r.n; i++ {
		r.wg.Add(1)
		go r.client(cctx, cl, i)
		if i%100 == 99 {
			time.Sleep(100 * time.Millisecond)
		}
	}
	done := make(chan struct{})
	go func() { r.ready.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		return fmt.Errorf("hanya %d dari %d koneksi tersambung dalam 60 detik", r.connected.Load(), r.n)
	case <-ctx.Done():
		return ctx.Err()
	}
	if f := r.failed.Load(); f > 0 {
		return fmt.Errorf("%d dari %d koneksi gagal tersambung", f, r.n)
	}
	return nil
}

func (r *rtRun) close() {
	r.closing.Store(true)
	if r.cancel != nil {
		r.cancel()
	}
	r.wg.Wait()
}

var eventPrefix = []byte("event: ")

func (r *rtRun) client(ctx context.Context, cl *http.Client, idx int) {
	defer r.wg.Done()
	readySent := false
	signal := func() {
		if !readySent {
			readySent = true
			r.ready.Done()
		}
	}
	defer signal()
	req, _ := http.NewRequestWithContext(ctx, "GET", r.s.base+"/api/realtime?topics="+rtColl, nil)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := cl.Do(req)
	if err != nil || resp.StatusCode != 200 {
		r.failed.Add(1)
		if resp != nil {
			resp.Body.Close()
		}
		return
	}
	defer resp.Body.Close()
	br := bufio.NewReaderSize(resp.Body, 16<<10)
	var event string
	for {
		line, err := br.ReadSlice('\n')
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			if ctx.Err() == nil && !r.closing.Load() {
				r.unexpected.Add(1)
			}
			return
		}
		switch {
		case bytes.HasPrefix(line, eventPrefix):
			event = string(bytes.TrimSpace(line[len(eventPrefix):]))
			if event == rtColl && !r.parse {
				r.received.Add(1)
			}
		case bytes.HasPrefix(line, []byte("data: ")):
			switch event {
			case "connect":
				r.connected.Add(1)
				signal()
			case "disconnect":
				var d struct {
					Reason string `json:"reason"`
				}
				_ = json.Unmarshal(line[6:], &d)
				r.reasons.add(d.Reason)
			case rtColl:
				if r.parse {
					r.handle(idx, line[6:])
				}
			}
		case len(line) == 1: // baris kosong = akhir event
			event = ""
		}
	}
}

func (r *rtRun) handle(idx int, data []byte) {
	now := time.Now().UnixMicro()
	var ev struct {
		Record struct {
			Seq    float64 `json:"seq"`
			SentUS float64 `json:"sent_us"`
		} `json:"record"`
	}
	if json.Unmarshal(data, &ev) != nil {
		return
	}
	r.received.Add(1)
	seq := int(ev.Record.Seq)
	if seq >= 1 && seq <= r.maxSeq {
		w, bit := seq/64, uint(seq%64)
		if r.bits[idx][w]&(1<<bit) != 0 {
			r.dups.Add(1)
		} else {
			r.bits[idx][w] |= 1 << bit
		}
	}
	r.hist.add(now - int64(ev.Record.SentUS))
}

// missing menghitung (klien × seq 1..published) yang tidak pernah diterima, dan klien yang kehilangan.
func (r *rtRun) missing(published int) (miss int64, clients int) {
	for i := range r.bits {
		var m int64
		for seq := 1; seq <= published; seq++ {
			if r.bits[i][seq/64]&(1<<uint(seq%64)) == 0 {
				m++
			}
		}
		if m > 0 {
			clients++
		}
		miss += m
	}
	return
}

// ---- beban berkelanjutan ----

func (b *bench) sustainedLoad(ctx context.Context, rate int, duration time.Duration, label string) (*LoadResult, error) {
	if err := b.truncateRT(ctx); err != nil {
		return nil, err
	}
	cfg := b.c.rt
	cfg.rate, cfg.duration = rate, duration
	s, err := b.startBin(ctx, b.bin, "production", label, rtEnv()...)
	if err != nil {
		return nil, err
	}
	defer s.stop()
	tok, err := b.login(ctx, s.base)
	if err != nil {
		return nil, err
	}
	lr := &LoadResult{Subscribers: cfg.subs, TargetRate: cfg.rate}
	time.Sleep(3 * time.Second)
	lr.RSSBeforeMB = mb(readStatus(s.pid, "VmRSS"))

	maxSeq := int(float64(cfg.rate)*cfg.duration.Seconds()*1.2) + 100
	run := newRTRun(s, cfg.subs, maxSeq, true)
	t0 := time.Now()
	if err := run.connect(ctx); err != nil {
		run.close()
		return nil, err
	}
	defer run.close()
	lr.ConnectSeconds = time.Since(t0).Seconds()
	lr.Connected = int(run.connected.Load())
	lr.ConnectFailed = int(run.failed.Load())
	time.Sleep(3 * time.Second)
	lr.RSSConnectedMB = mb(readStatus(s.pid, "VmRSS"))

	// Sampler RSS/CPU/heap server.
	var sampMu sync.Mutex
	var peakRSS, peakHeap int64
	var cpuSum, cpuPeak float64
	var samples int
	stopSamp := make(chan struct{})
	sampDone := make(chan struct{})
	go func() {
		defer close(sampDone)
		prev, prevT := cpuTicks(s.pid), time.Now()
		for {
			select {
			case <-stopSamp:
				return
			case <-time.After(2 * time.Second):
			}
			cur, now := cpuTicks(s.pid), time.Now()
			pctCPU := float64(cur-prev) / 100 / now.Sub(prevT).Seconds() * 100
			prev, prevT = cur, now
			rss := readStatus(s.pid, "VmRSS")
			heap := int64(heapInuse(ctx, s.base))
			sampMu.Lock()
			if rss > peakRSS {
				peakRSS = rss
			}
			if heap > peakHeap {
				peakHeap = heap
			}
			cpuSum += pctCPU
			if pctCPU > cpuPeak {
				cpuPeak = pctCPU
			}
			samples++
			sampMu.Unlock()
		}
	}()

	// Penerbit open-loop: satu event tiap 1/rate detik, tiap POST di goroutine sendiri supaya laju tetap.
	cl := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 256}}
	url := s.base + "/api/collections/" + rtColl + "/records"
	interval := time.Second / time.Duration(cfg.rate)
	total := int(cfg.duration / interval)
	var pubMu sync.Mutex
	var pubLat []float64
	var pubErrs atomic.Int64
	var pwg sync.WaitGroup
	start := time.Now()
	for i := 1; i <= total; i++ {
		if ctx.Err() != nil {
			break
		}
		if d := time.Until(start.Add(time.Duration(i) * interval)); d > 0 {
			time.Sleep(d)
		}
		pwg.Add(1)
		go func(seq int) {
			defer pwg.Done()
			sent := time.Now()
			code, err := postJSON(cl, url, tok, `{"title":"e","seq":`+strconv.Itoa(seq)+`,"sent_us":`+strconv.FormatInt(sent.UnixMicro(), 10)+`}`)
			if err != nil || code != 200 && code != 201 {
				pubErrs.Add(1)
				return
			}
			d := ms(time.Since(sent))
			pubMu.Lock()
			pubLat = append(pubLat, d)
			pubMu.Unlock()
		}(i)
		if i%(cfg.rate*30) == 0 {
			fmt.Fprintf(os.Stderr, "load: %d/%d event, RSS server %.1f MB, diterima %d\n", i, total, mb(readStatus(s.pid, "VmRSS")), run.received.Load())
		}
	}
	pwg.Wait()
	elapsed := time.Since(start).Seconds()
	published := total - int(pubErrs.Load())
	time.Sleep(cfg.drain)
	close(stopSamp)
	<-sampDone

	lr.DurationSec = elapsed
	lr.Published = int64(published)
	lr.PublishErrors = pubErrs.Load()
	lr.AchievedRate = float64(published) / elapsed
	sort.Float64s(pubLat)
	lr.PublishP50, lr.PublishP95 = pct(pubLat, 50), pct(pubLat, 95)
	lr.Received = run.received.Load()
	lr.Duplicates = run.dups.Load()
	lr.Disconnects = int(run.unexpected.Load())
	if len(run.reasons.m) > 0 {
		lr.DisconnectReasons = map[string]int{}
		for k, v := range run.reasons.m {
			lr.DisconnectReasons[k] = int(v)
		}
	}
	// Event yang diharapkan: seq 1..total yang POST-nya sukses untuk klien yang masih tersambung.
	lr.ExpectedDeliveries = int64(published) * int64(lr.Connected)
	lr.Missing, lr.ClientsWithLoss = run.missing(total)
	lr.Missing -= pubErrs.Load() * int64(lr.Connected) // seq yang gagal di-POST tidak pernah ada
	if lr.Missing < 0 {
		lr.Missing = 0
	}
	lr.LatP50, lr.LatP95, lr.LatP99 = run.hist.quantile(50), run.hist.quantile(95), run.hist.quantile(99)
	lr.LatMax = float64(run.hist.max.Load()) / 1000
	lr.RSSEndMB = mb(readStatus(s.pid, "VmRSS"))
	sampMu.Lock()
	lr.RSSPeakMB, lr.HeapPeakMB, lr.Samples = mb(peakRSS), mb(peakHeap), samples
	if samples > 0 {
		lr.CPUAvgPct = cpuSum / float64(samples)
	}
	lr.CPUPeakPct = cpuPeak
	sampMu.Unlock()
	return lr, nil
}

// cpuTicks utime+stime proses (satuan tick, 100 Hz di Linux).
func cpuTicks(pid int) int64 {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0
	}
	s := string(raw)
	if i := strings.LastIndex(s, ")"); i >= 0 {
		s = s[i+2:]
	}
	f := strings.Fields(s)
	if len(f) < 13 {
		return 0
	}
	u, _ := strconv.ParseInt(f[11], 10, 64)
	k, _ := strconv.ParseInt(f[12], 10, 64)
	return u + k
}

// ---- laporan ----

const targetRealtimeRSSMB = 150.0

func renderRealtime(r *RTResults, c config) string {
	var b strings.Builder
	e := r.Env
	fmt.Fprintf(&b, "### Lingkungan\n\n| | |\n|---|---|\n| Commit | `%s` |\n| Go | %s |\n| Postgres | %s |\n| CPU | %s (%d core) |\n| RAM mesin | %d MB |\n| OS | %s, kernel %s |\n| Waktu | %s |\n\n",
		e.Commit, e.Go, e.Postgres, e.CPU, e.Cores, e.MemTotalMB, e.OS, e.Kernel, r.StartedAt)
	if l := r.Load; l != nil {
		fmt.Fprintf(&b, "### Beban berkelanjutan: %d koneksi SSE anonim, %d event/detik, %.0f detik\n\n", l.Subscribers, l.TargetRate, l.DurationSec)
		fmt.Fprintf(&b, "| | |\n|---|---|\n")
		fmt.Fprintf(&b, "| Koneksi tersambung / gagal | %d / %d (dalam %.1f detik) |\n", l.Connected, l.ConnectFailed, l.ConnectSeconds)
		fmt.Fprintf(&b, "| Event dipublikasikan | %d (%.1f/detik; POST gagal: %d; POST p50/p95 %.1f / %.1f ms) |\n", l.Published, l.AchievedRate, l.PublishErrors, l.PublishP50, l.PublishP95)
		fmt.Fprintf(&b, "| Pengiriman diharapkan / diterima | %d / %d |\n", l.ExpectedDeliveries, l.Received)
		fmt.Fprintf(&b, "| Event hilang / duplikat | %d (klien terdampak: %d) / %d |\n", l.Missing, l.ClientsWithLoss, l.Duplicates)
		fmt.Fprintf(&b, "| Koneksi putus tak terduga | %d %v |\n", l.Disconnects, l.DisconnectReasons)
		fmt.Fprintf(&b, "| Latency event sampai klien p50 / p95 / p99 / maks | %.1f / %.1f / %.1f / %.1f ms |\n", l.LatP50, l.LatP95, l.LatP99, l.LatMax)
		fmt.Fprintf(&b, "| RSS server sebelum koneksi / tersambung / puncak / akhir | %.1f / %.1f / %.1f / %.1f MB |\n", l.RSSBeforeMB, l.RSSConnectedMB, l.RSSPeakMB, l.RSSEndMB)
		fmt.Fprintf(&b, "| Heap Go in-use puncak | %.1f MB |\n", l.HeapPeakMB)
		fmt.Fprintf(&b, "| CPU server rata-rata / puncak (%% satu core) | %.0f%% / %.0f%% (%d sampel) |\n", l.CPUAvgPct, l.CPUPeakPct, l.Samples)
		st := "lulus"
		if l.RSSPeakMB >= targetRealtimeRSSMB {
			st = "**GAGAL**"
		}
		fmt.Fprintf(&b, "| RSS puncak vs target < %.0f MB | %.1f MB: %s |\n\n", targetRealtimeRSSMB, l.RSSPeakMB, st)
	}
	if len(r.Sweep) > 0 {
		fmt.Fprintf(&b, "### Sapuan laju dengan %d subscriber (mencari batas fan-out; tiap langkah %.0f detik)\n\n| Event/detik (target → tercapai) | POST gagal | diterima / diharapkan | hilang | duplikat | putus | latency p50 / p95 / p99 | RSS puncak | CPU rata-rata |\n|---|---|---|---|---|---|---|---|---|\n", c.rt.subs, c.rt.sweepDur.Seconds())
		for _, l := range r.Sweep {
			fmt.Fprintf(&b, "| %d → %.0f | %d | %d / %d | %d | %d | %d %v | %.1f / %.1f / %.1f ms | %.1f MB | %.0f%% |\n", l.TargetRate, l.AchievedRate, l.PublishErrors, l.Received, l.ExpectedDeliveries, l.Missing, l.Duplicates, l.Disconnects, l.DisconnectReasons, l.LatP50, l.LatP95, l.LatP99, l.RSSPeakMB, l.CPUAvgPct)
		}
		b.WriteString("\n")
	}
	if len(r.Summary) > 0 {
		fmt.Fprintf(&b, "### Throughput write (%d penulis bersamaan, %.0f detik per fase, %d putaran bergantian)\n\n| Varian | median req/detik | semua putaran |\n|---|---|---|\n", c.rt.writeConc, c.rt.writeDur.Seconds(), c.rt.writeRounds)
		for _, s := range r.Summary {
			var parts []string
			for _, v := range s.AllRPS {
				parts = append(parts, fmt.Sprintf("%.0f", v))
			}
			fmt.Fprintf(&b, "| %s | %.0f | %s |\n", s.Name, s.MedianRPS, strings.Join(parts, ", "))
		}
		b.WriteString("\n")
		if r.OutboxOverheadPct != nil {
			v := "≤ 10%: outbox tetap seperti sekarang"
			if *r.OutboxOverheadPct > 10 {
				v = "**> 10%: terapkan keputusan PRD (outbox hanya untuk delete)**"
			}
			fmt.Fprintf(&b, "Overhead outbox (tanpa outbox → dengan outbox, tanpa subscriber): **%.1f%%** (%s).\n\n", *r.OutboxOverheadPct, v)
		}
		if r.SubscriberCostPct != nil {
			fmt.Fprintf(&b, "Biaya subscriber (tanpa subscriber → %d subscriber, penulis closed-loop): **%.1f%%** throughput write. Pada laju jenuh ini subscriber yang tertinggal diputus server (`slow`, lihat kolom terakhir tabel di bawah); angka ini menunjukkan batas fan-out, bukan laju kerja normal (lihat sapuan laju di atas).\n\n", c.rt.subs, *r.SubscriberCostPct)
		}
		fmt.Fprintf(&b, "| Varian | putaran | req/detik | p50 | p95 | error | RSS server | terkirim/diharapkan | putus `slow` |\n|---|---|---|---|---|---|---|---|---|\n")
		for _, w := range r.Writes {
			del := "-"
			if w.ExpectedDeliv > 0 {
				del = fmt.Sprintf("%d/%d", w.Delivered, w.ExpectedDeliv)
			}
			fmt.Fprintf(&b, "| %s | %d | %.0f | %.1f ms | %.1f ms | %d | %.1f MB | %s | %d |\n", w.Name, w.Round, w.RPS, w.P50, w.P95, w.Errors, w.RSSMB, del, w.SlowDisconn)
		}
		b.WriteString("\n")
	}
	return b.String()
}
