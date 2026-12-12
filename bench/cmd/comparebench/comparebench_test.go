package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPercentilesNearestRank(t *testing.T) {
	v := make([]float64, 100)
	for i := range v {
		v[i] = float64(i + 1)
	}
	l := latOf(v, 3)
	if l.N != 100 || l.Errors != 3 || l.P50 != 50 || l.P95 != 95 || l.P99 != 99 || l.Max != 100 {
		t.Fatalf("persentil salah: %+v", l)
	}
	if got := latOf(nil, 0); got.N != 0 || got.P50 != 0 {
		t.Fatalf("kosong: %+v", got)
	}
}

func TestMedian(t *testing.T) {
	if m := median([]float64{3, 1, 2}); m != 2 {
		t.Fatal(m)
	}
	if m := median([]float64{4, 1, 3, 2}); m != 2.5 {
		t.Fatal(m)
	}
}

// Supabase: bentuk permintaan sesuai API PostgREST/GoTrue yang terdokumentasi (diuji terhadap server palsu;
// ini memeriksa penggerak, bukan Supabase sungguhan).
func TestSupabaseRequestShapes(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.RequestURI()+" apikey="+r.Header.Get("apikey")+" auth="+r.Header.Get("Authorization")+" prefer="+r.Header.Get("Prefer"))
		mu.Unlock()
		switch {
		case r.URL.Path == "/auth/v1/token":
			var b map[string]string
			_ = json.NewDecoder(r.Body).Decode(&b)
			if b["email"] == "" || b["password"] == "" || r.URL.Query().Get("grant_type") != "password" {
				w.WriteHeader(400)
				return
			}
			fmt.Fprint(w, `{"access_token":"jwt-abc"}`)
		case r.URL.Path == "/rest/v1/items" && r.Method == "GET":
			fmt.Fprint(w, `[]`)
		case r.URL.Path == "/rest/v1/items" && r.Method == "POST":
			w.WriteHeader(201)
			fmt.Fprint(w, `[{}]`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	c := &config{target: "supabase", base: srv.URL, pgDSN: "x", apikey: "anon-key", userEmail: "a@b.c", userPass: "pw"}
	a, err := newAdapter(c)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tok, err := a.Login(ctx)
	if err != nil || tok != "jwt-abc" {
		t.Fatalf("login: %q %v", tok, err)
	}
	if err := a.List(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if err := a.Create(ctx, tok, 1); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(seen, "\n")
	for _, want := range []string{
		"POST /auth/v1/token?grant_type=password apikey=anon-key",
		"GET /rest/v1/items?select=*&limit=30&offset=0 apikey=anon-key auth=Bearer jwt-abc",
		"POST /rest/v1/items apikey=anon-key auth=Bearer jwt-abc prefer=return=representation",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("permintaan %q tidak terlihat di:\n%s", want, all)
		}
	}
	if _, err := a.Subscribe(ctx, tok); err == nil || !strings.Contains(err.Error(), "tidak didukung") {
		t.Fatalf("Subscribe Supabase harus melaporkan tidak didukung, dapat %v", err)
	}
}

// Realtime PocketBase: PB_CONNECT → POST langganan → event; Kancil: topics di query.
func TestPocketBaseRealtimeHandshake(t *testing.T) {
	subscribed := make(chan map[string]any, 1)
	events := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/realtime" {
			w.WriteHeader(404)
			return
		}
		if r.Method == "POST" {
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			subscribed <- b
			close(events)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		fmt.Fprint(w, "id: abc\nevent: PB_CONNECT\ndata: {\"clientId\":\"cid-1\"}\n\n")
		fl.Flush()
		<-events
		fmt.Fprint(w, "event: items\ndata: {\"action\":\"create\",\"record\":{\"title\":\"rt-1-123\"}}\n\n")
		fl.Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	a, _ := newAdapter(&config{target: "pocketbase", base: srv.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ch, err := a.Subscribe(ctx, "tok")
	if err != nil {
		t.Fatal(err)
	}
	b := <-subscribed
	if b["clientId"] != "cid-1" {
		t.Fatalf("clientId salah: %v", b)
	}
	if d := <-ch; !strings.Contains(d, "rt-1-123") {
		t.Fatalf("event tak terduga: %s", d)
	}
}

// fakeAdapter meneruskan tiap Create ke semua pelanggan, kecuali satu event yang sengaja "hilang".
type fakeAdapter struct {
	mu   sync.Mutex
	subs []chan string
	drop int
	n    int
}

func (f *fakeAdapter) Setup(context.Context) error               { return nil }
func (f *fakeAdapter) Login(context.Context) (string, error)     { return "t", nil }
func (f *fakeAdapter) List(context.Context, string) error        { return nil }
func (f *fakeAdapter) Create(context.Context, string, int) error { return nil }
func (f *fakeAdapter) Subscribe(ctx context.Context, _ string) (<-chan string, error) {
	ch := make(chan string, 1024)
	f.mu.Lock()
	f.subs = append(f.subs, ch)
	f.mu.Unlock()
	go func() { <-ctx.Done(); close(ch) }()
	return ch, nil
}
func (f *fakeAdapter) CreateTitled(_ context.Context, _ string, title string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	if f.n == f.drop {
		return nil // event hilang untuk semua pelanggan
	}
	for _, ch := range f.subs {
		ch <- fmt.Sprintf(`{"record":{"title":%q}}`, title)
	}
	return nil
}

func TestRealtimeScenarioCountsMissing(t *testing.T) {
	f := &fakeAdapter{drop: 2}
	c := config{rtSubs: 3, rtEvents: 5, rtRate: 200}
	r := realtimeScenario(context.Background(), f, "t", c)
	if r.Skipped != "" || r.RT == nil {
		t.Fatalf("dilewati: %+v", r)
	}
	if r.RT.Published != 5 || r.RT.Expected != 15 || r.RT.Delivered != 12 || r.RT.Missing != 3 {
		t.Fatalf("hitungan salah: %+v", r.RT)
	}
}

func TestRealtimeScenarioSkippedWhenUnsupported(t *testing.T) {
	a, _ := newAdapter(&config{target: "supabase", base: "http://x", pgDSN: "x"})
	r := realtimeScenario(context.Background(), a, "t", config{rtSubs: 2, rtEvents: 1, rtRate: 10})
	if r.RT != nil || !strings.Contains(r.Skipped, "tidak didukung") {
		t.Fatalf("harus dilewati dengan alasan: %+v", r)
	}
}

func TestRenderMarkdown(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, r Report) {
		b, _ := json.Marshal(r)
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk := func(target string, rps float64, rtSkip string) Report {
		rt := Result{Name: "realtime", RT: &RTRes{Subs: 2, Expected: 10, Delivered: 10, P50: 1.5}}
		if rtSkip != "" {
			rt = Result{Name: "realtime", Skipped: rtSkip}
		}
		return Report{Target: target, Results: []Result{
			{Name: "list", Seq: &Lat{P50: 1, P95: 2}, Load: &Load{RPS: rps, P50: 3, P95: 4}},
			rt,
		}}
	}
	write("kancilbase-1.json", mk("kancilbase", 100, ""))
	write("kancilbase-2.json", mk("kancilbase", 300, ""))
	write("kancilbase-3.json", mk("kancilbase", 200, ""))
	write("supabase-1.json", mk("supabase", 50, "WebSocket belum didukung"))
	md, err := renderMarkdown([]string{filepath.Join(dir, "*.json")})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"KancilBase ×3", "200 (100–300)", "_tidak diukur: WebSocket belum didukung_", "Supabase (PostgREST + GoTrue)"} {
		if !strings.Contains(md, want) {
			t.Errorf("tabel tidak memuat %q:\n%s", want, md)
		}
	}
}
