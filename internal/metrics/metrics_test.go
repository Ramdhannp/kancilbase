package metrics_test

import (
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/metrics"
)

func render(r *metrics.Registry) string {
	var b strings.Builder
	r.Write(&b)
	return b.String()
}

func TestCounterTextFormat(t *testing.T) {
	r := metrics.New()
	c := r.NewCounterVec("app_requests_total", "Jumlah request.", "method", "status")
	c.Inc("GET", "200")
	c.Inc("GET", "200")
	c.Add(3, "POST", "500")
	out := render(r)
	want := "# HELP app_requests_total Jumlah request.\n# TYPE app_requests_total counter\n" +
		`app_requests_total{method="GET",status="200"} 2` + "\n" +
		`app_requests_total{method="POST",status="500"} 3` + "\n"
	if !strings.Contains(out, want) {
		t.Fatalf("keluaran:\n%s", out)
	}
	// Metrik internal selalu ada.
	if !strings.Contains(out, "# TYPE kancil_metrics_dropped_series_total counter\nkancil_metrics_dropped_series_total 0\n") {
		t.Fatalf("tanpa metrik internal:\n%s", out)
	}
}

func TestHistogramBucketsAreCumulative(t *testing.T) {
	r := metrics.New()
	h := r.NewHistogramVec("app_duration_seconds", "Durasi.", []float64{0.1, 1}, "route")
	for _, v := range []float64{0.05, 0.1, 0.5, 2, 3} {
		h.Observe(v, "/x")
	}
	out := render(r)
	for _, line := range []string{
		`app_duration_seconds_bucket{route="/x",le="0.1"} 2`, // 0.05 dan 0.1 (le = kurang dari atau sama)
		`app_duration_seconds_bucket{route="/x",le="1"} 3`,
		`app_duration_seconds_bucket{route="/x",le="+Inf"} 5`,
		`app_duration_seconds_sum{route="/x"} 5.65`,
		`app_duration_seconds_count{route="/x"} 5`,
		"# TYPE app_duration_seconds histogram",
	} {
		if !strings.Contains(out, line+"\n") {
			t.Errorf("tidak ada %q di:\n%s", line, out)
		}
	}
}

func TestHistogramWithoutLabels(t *testing.T) {
	r := metrics.New()
	h := r.NewHistogramVec("plain_seconds", "x", nil)
	h.Observe(0.2)
	out := render(r)
	if !strings.Contains(out, `plain_seconds_bucket{le="0.25"} 1`) || !strings.Contains(out, "plain_seconds_count 1\n") {
		t.Fatalf("keluaran:\n%s", out)
	}
}

func TestEscapingAndSpecialValues(t *testing.T) {
	r := metrics.New()
	c := r.NewCounterVec("esc_total", "Bantuan dengan \\ dan\nbaris baru.", "v")
	c.Inc("a\"b\\c\nd\xff")
	r.Gauge("nan_gauge", "x", func() float64 { return math.NaN() })
	r.Gauge("inf_gauge", "x", func() float64 { return math.Inf(1) })
	out := render(r)
	for _, want := range []string{
		`# HELP esc_total Bantuan dengan \\ dan\nbaris baru.`,
		`esc_total{v="a\"b\\c\nd` + "�" + `"} 1`,
		"nan_gauge NaN\n", "inf_gauge +Inf\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("tidak ada %q di:\n%s", want, out)
		}
	}
}

func TestFuncMetricsAndOrdering(t *testing.T) {
	r := metrics.New()
	r.Func("zeta_pool", "Pool.", "gauge", []string{"state"}, func() []metrics.Sample {
		return []metrics.Sample{{Labels: []string{"idle"}, Value: 2}, {Labels: []string{"acquired"}, Value: 1}, {Labels: []string{"salah", "jumlah"}, Value: 9}}
	})
	r.CounterFunc("alpha_total", "A.", func() float64 { return 7 })
	out := render(r)
	if strings.Index(out, "alpha_total") > strings.Index(out, "zeta_pool") {
		t.Fatalf("metrik harus terurut nama:\n%s", out)
	}
	a, i := strings.Index(out, `zeta_pool{state="acquired"} 1`), strings.Index(out, `zeta_pool{state="idle"} 2`)
	if a < 0 || i < 0 || a > i {
		t.Fatalf("seri harus terurut label:\n%s", out)
	}
	if strings.Contains(out, "salah") {
		t.Fatal("sampel dengan jumlah label salah harus dibuang")
	}
	if !strings.Contains(out, "# TYPE alpha_total counter\nalpha_total 7\n") {
		t.Fatalf("counter func:\n%s", out)
	}
}

func TestSeriesCapDropsAndCounts(t *testing.T) {
	r := metrics.New()
	c := r.NewCounterVec("cap_total", "x", "id")
	h := r.NewHistogramVec("cap_seconds", "x", nil, "id")
	for i := 0; i < metrics.MaxSeries+25; i++ {
		id := strings.Repeat("x", 1) + string(rune('a'+i%26)) + strings.Repeat("y", i/26)
		c.Inc(id)
		h.Observe(1, id)
	}
	out := render(r)
	if !strings.Contains(out, "kancil_metrics_dropped_series_total 50\n") {
		t.Fatalf("seri dibuang tidak terhitung:\n%s", out[len(out)-300:])
	}
	// Seri yang sudah ada tetap bisa bertambah setelah batas tercapai.
	c.Inc("xa")
	if !strings.Contains(render(r), `cap_total{id="xa"} 2`) {
		t.Fatal("seri lama harus tetap naik")
	}
}

func TestNilVecIsSafeAndLabelCountPanics(t *testing.T) {
	var c *metrics.CounterVec
	var h *metrics.HistogramVec
	c.Inc("x")
	h.Observe(1, "x")

	r := metrics.New()
	cv := r.NewCounterVec("p_total", "x", "a")
	defer func() {
		if recover() == nil {
			t.Fatal("jumlah nilai label salah harus panic (bug pemanggil)")
		}
	}()
	cv.Inc("1", "2")
}

func TestRegistrationValidation(t *testing.T) {
	for name, f := range map[string]func(){
		"nama buruk":   func() { metrics.New().NewCounterVec("1bad", "x") },
		"label buruk":  func() { metrics.New().NewCounterVec("ok_total", "x", "bad-label") },
		"label le":     func() { metrics.New().NewHistogramVec("h", "x", nil, "le") },
		"bucket turun": func() { metrics.New().NewHistogramVec("h", "x", []float64{1, 0.5}) },
		"ganda": func() {
			r := metrics.New()
			r.NewCounterVec("dup_total", "x")
			r.NewCounterVec("dup_total", "x")
		},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: harus panic", name)
				}
			}()
			f()
		}()
	}
}

func TestConcurrentUse(t *testing.T) {
	r := metrics.New()
	c := r.NewCounterVec("conc_total", "x", "k")
	h := r.NewHistogramVec("conc_seconds", "x", nil, "k")
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				c.Inc("a")
				h.Observe(0.01, "a")
				if i%100 == 0 {
					_ = render(r)
				}
			}
		}()
	}
	wg.Wait()
	out := render(r)
	if !strings.Contains(out, `conc_total{k="a"} 4000`) || !strings.Contains(out, `conc_seconds_count{k="a"} 4000`) {
		t.Fatalf("hitungan hilang:\n%s", out)
	}
}
