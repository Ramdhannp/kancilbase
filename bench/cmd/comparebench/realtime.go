package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

var sseClient = &http.Client{Transport: &http.Transport{MaxIdleConns: 512, MaxIdleConnsPerHost: 512}}

func after(msec int) <-chan time.Time { return time.After(time.Duration(msec) * time.Millisecond) }

// sseLines membaca aliran SSE dan mengirim isi tiap baris "data:" (event tanpa data diabaikan).
func sseLines(ctx context.Context, body io.ReadCloser) <-chan string {
	ch := make(chan string, 256)
	go func() {
		defer close(ch)
		defer body.Close()
		go func() { <-ctx.Done(); body.Close() }()
		sc := bufio.NewScanner(body)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			l := sc.Text()
			if len(l) > 5 && l[:5] == "data:" {
				d := l[5:]
				if len(d) > 0 && d[0] == ' ' {
					d = d[1:]
				}
				select {
				case ch <- d:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return ch
}

// RTRes: latensi pengiriman = waktu terima − waktu kirim (nanodetik di judul record), satu mesin satu jam.
type RTRes struct {
	Subs      int     `json:"subscribers"`
	Published int     `json:"published"`
	Expected  int     `json:"expected_deliveries"`
	Delivered int     `json:"delivered"`
	Missing   int     `json:"missing"`
	P50       float64 `json:"p50_ms"`
	P95       float64 `json:"p95_ms"`
	P99       float64 `json:"p99_ms"`
	Max       float64 `json:"max_ms"`
	Rate      int     `json:"writes_per_sec"`
}

var marker = regexp.MustCompile(`rt-(\d+)-(\d+)`)

func realtimeScenario(ctx context.Context, a adapter, tok string, c config) Result {
	r := Result{Name: "realtime", Notes: fmt.Sprintf("%d pelanggan SSE pada koleksi items; %d record ditulis %d/dtk; latensi = terima − kirim", c.rtSubs, c.rtEvents, c.rtRate)}
	logf("realtime: %d pelanggan, %d event @ %d/dtk", c.rtSubs, c.rtEvents, c.rtRate)
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		mu        sync.Mutex
		lat       []float64
		delivered atomic.Int64
		wg        sync.WaitGroup
	)
	for i := 0; i < c.rtSubs; i++ {
		ch, err := a.Subscribe(sctx, tok)
		if err != nil {
			cancel()
			r.Skipped = fmt.Sprintf("pelanggan %d gagal: %v", i+1, err)
			return r
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			var mine []float64
			for d := range ch {
				m := marker.FindStringSubmatch(d)
				if m == nil {
					continue
				}
				sent, _ := strconv.ParseInt(m[2], 10, 64)
				mine = append(mine, ms(time.Duration(time.Now().UnixNano()-sent)))
				delivered.Add(1)
			}
			mu.Lock()
			lat = append(lat, mine...)
			mu.Unlock()
		}()
	}
	time.Sleep(500 * time.Millisecond) // beri waktu langganan terdaftar di server

	tick := time.NewTicker(time.Second / time.Duration(c.rtRate))
	defer tick.Stop()
	published, failed := 0, 0
	for i := 0; i < c.rtEvents && ctx.Err() == nil; i++ {
		<-tick.C
		if err := createRT(ctx, a, tok, i); err != nil {
			failed++
			continue
		}
		published++
	}
	// Tunggu pengiriman yang tersisa (maks 5 dtk), berhenti lebih awal bila semua sudah tiba.
	want := int64(published * c.rtSubs)
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && delivered.Load() < want; {
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	wg.Wait()
	l := latOf(lat, 0)
	r.RT = &RTRes{Subs: c.rtSubs, Published: published, Expected: int(want), Delivered: int(delivered.Load()),
		Missing: int(want) - int(delivered.Load()), P50: l.P50, P95: l.P95, P99: l.P99, Max: l.Max, Rate: c.rtRate}
	if failed > 0 {
		r.Notes += fmt.Sprintf("; %d penulisan gagal", failed)
	}
	return r
}

// createRT menulis record yang judulnya memuat penanda waktu kirim; dipakai pelanggan untuk menghitung latensi.
func createRT(ctx context.Context, a adapter, tok string, i int) error {
	return a.(rtWriter).CreateTitled(ctx, tok, fmt.Sprintf("rt-%d-%d", i, time.Now().UnixNano()))
}

type rtWriter interface {
	CreateTitled(ctx context.Context, tok, title string) error
}

func (p *pbLike) CreateTitled(ctx context.Context, tok, title string) error {
	b := recordBody(0)
	b["title"] = title
	_, err := call(ctx, "POST", p.c.base+"/api/collections/items/records", p.hdr(tok), b, nil)
	return err
}

func (s *supabase) CreateTitled(ctx context.Context, tok, title string) error {
	b := recordBody(0)
	b["title"] = title
	h := s.hdr(tok)
	h["Prefer"] = "return=minimal"
	_, err := call(ctx, "POST", s.rest+"/items", h, b, nil)
	return err
}
