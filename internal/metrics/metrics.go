// Package metrics adalah pencatat metrik kecil berformat teks Prometheus (exposition format 0.0.4)
// tanpa dependensi luar. Hanya yang dipakai KancilBase: counter, histogram (bucket tetap), dan
// metrik "fungsi" yang dibaca saat scrape (gauge/counter dari sumber lain, mis. statistik pool).
//
// Aman dipakai bersamaan. Semua metode di *CounterVec/*HistogramVec nil-safe supaya pemanggil tidak
// perlu memeriksa apakah metrik aktif. Jumlah seri per metrik dibatasi (MaxSeries): label dengan
// kardinalitas liar tidak bisa menghabiskan memori; seri baru di atas batas dibuang dan dihitung di
// kancil_metrics_dropped_series_total.
package metrics

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// MaxSeries batas seri per metrik berlabel.
const MaxSeries = 2000

// DefaultBuckets bucket durasi (detik) bawaan.
var DefaultBuckets = []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10}

// Sample satu nilai dari metrik fungsi.
type Sample struct {
	Labels []string // nilai, urutannya sama dengan nama label
	Value  float64
}

type family struct {
	name, help, typ string
	labels          []string
	render          func(w io.Writer, f *family)
}

// Registry kumpulan metrik. Nilai nol siap dipakai.
type Registry struct {
	mu       sync.Mutex
	families map[string]*family
	dropped  atomic.Uint64
}

// New membuat Registry.
func New() *Registry { return &Registry{} }

func (r *Registry) add(f *family) {
	if !validName(f.name) {
		panic("metrics: nama metrik tidak valid: " + f.name)
	}
	for _, l := range f.labels {
		if !validName(l) || strings.HasPrefix(l, "__") {
			panic("metrics: nama label tidak valid: " + l)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.families == nil {
		r.families = map[string]*family{}
	}
	if _, dup := r.families[f.name]; dup {
		panic("metrics: metrik terdaftar dua kali: " + f.name)
	}
	r.families[f.name] = f
}

func validName(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range s {
		ok := c == '_' || c == ':' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (i > 0 && c >= '0' && c <= '9')
		if !ok {
			return false
		}
	}
	return true
}

// ---- counter ----

// CounterVec counter berlabel.
type CounterVec struct {
	r      *Registry
	labels []string
	mu     sync.Mutex
	series map[string]*counter
}

type counter struct {
	values []string
	n      atomic.Uint64
}

// NewCounterVec mendaftarkan counter (nama sebaiknya berakhiran _total).
func (r *Registry) NewCounterVec(name, help string, labels ...string) *CounterVec {
	c := &CounterVec{r: r, labels: labels, series: map[string]*counter{}}
	r.add(&family{name: name, help: help, typ: "counter", labels: labels, render: func(w io.Writer, f *family) {
		c.mu.Lock()
		list := make([]*counter, 0, len(c.series))
		for _, s := range c.series {
			list = append(list, s)
		}
		c.mu.Unlock()
		sort.Slice(list, func(i, j int) bool { return labelKey(list[i].values) < labelKey(list[j].values) })
		for _, s := range list {
			writeSample(w, f.name, f.labels, s.values, "", float64(s.n.Load()))
		}
	}})
	return c
}

// Add menambah counter dengan n (≥ 0) untuk nilai label berurutan sesuai deklarasi.
func (c *CounterVec) Add(n uint64, values ...string) {
	if c == nil {
		return
	}
	if len(values) != len(c.labels) {
		panic(fmt.Sprintf("metrics: butuh %d nilai label, dapat %d", len(c.labels), len(values)))
	}
	key := labelKey(values)
	c.mu.Lock()
	s, ok := c.series[key]
	if !ok {
		if len(c.series) >= MaxSeries {
			c.mu.Unlock()
			c.r.dropped.Add(1)
			return
		}
		s = &counter{values: append([]string(nil), values...)}
		c.series[key] = s
	}
	c.mu.Unlock()
	s.n.Add(n)
}

// Inc menambah 1.
func (c *CounterVec) Inc(values ...string) { c.Add(1, values...) }

// ---- histogram ----

// HistogramVec histogram berlabel dengan bucket tetap.
type HistogramVec struct {
	r       *Registry
	labels  []string
	buckets []float64
	mu      sync.Mutex
	series  map[string]*hist
}

type hist struct {
	values []string
	mu     sync.Mutex
	counts []uint64 // per bucket (tidak kumulatif); elemen terakhir = di atas bucket terbesar
	sum    float64
	count  uint64
}

// NewHistogramVec mendaftarkan histogram; buckets kosong = DefaultBuckets, harus naik tegas.
func (r *Registry) NewHistogramVec(name, help string, buckets []float64, labels ...string) *HistogramVec {
	if len(buckets) == 0 {
		buckets = DefaultBuckets
	}
	for i, b := range buckets {
		if math.IsNaN(b) || math.IsInf(b, 0) || (i > 0 && b <= buckets[i-1]) {
			panic("metrics: bucket harus naik tegas dan berhingga")
		}
	}
	for _, l := range labels {
		if l == "le" {
			panic("metrics: label 'le' dicadangkan untuk histogram")
		}
	}
	h := &HistogramVec{r: r, labels: labels, buckets: append([]float64(nil), buckets...), series: map[string]*hist{}}
	r.add(&family{name: name, help: help, typ: "histogram", labels: labels, render: func(w io.Writer, f *family) {
		h.mu.Lock()
		list := make([]*hist, 0, len(h.series))
		for _, s := range h.series {
			list = append(list, s)
		}
		h.mu.Unlock()
		sort.Slice(list, func(i, j int) bool { return labelKey(list[i].values) < labelKey(list[j].values) })
		for _, s := range list {
			s.mu.Lock()
			counts, sum, count := append([]uint64(nil), s.counts...), s.sum, s.count
			s.mu.Unlock()
			var cum uint64
			for i, b := range h.buckets {
				cum += counts[i]
				writeSample(w, f.name+"_bucket", f.labels, s.values, `le="`+formatFloat(b)+`"`, float64(cum))
			}
			writeSample(w, f.name+"_bucket", f.labels, s.values, `le="+Inf"`, float64(count))
			writeSample(w, f.name+"_sum", f.labels, s.values, "", sum)
			writeSample(w, f.name+"_count", f.labels, s.values, "", float64(count))
		}
	}})
	return h
}

// Observe mencatat satu pengamatan v (NaN diabaikan).
func (h *HistogramVec) Observe(v float64, values ...string) {
	if h == nil || math.IsNaN(v) {
		return
	}
	if len(values) != len(h.labels) {
		panic(fmt.Sprintf("metrics: butuh %d nilai label, dapat %d", len(h.labels), len(values)))
	}
	key := labelKey(values)
	h.mu.Lock()
	s, ok := h.series[key]
	if !ok {
		if len(h.series) >= MaxSeries {
			h.mu.Unlock()
			h.r.dropped.Add(1)
			return
		}
		s = &hist{values: append([]string(nil), values...), counts: make([]uint64, len(h.buckets)+1)}
		h.series[key] = s
	}
	h.mu.Unlock()
	i := sort.SearchFloat64s(h.buckets, v) // bucket pertama dengan batas ≥ v (le = "kurang dari atau sama")
	s.mu.Lock()
	s.counts[i]++
	s.sum += v
	s.count++
	s.mu.Unlock()
}

// ---- metrik fungsi ----

// Func mendaftarkan metrik yang nilainya dihitung saat scrape. typ "gauge" atau "counter".
// fn dipanggil tiap scrape dan tidak boleh lama; hasilnya boleh kosong.
func (r *Registry) Func(name, help, typ string, labels []string, fn func() []Sample) {
	if typ != "gauge" && typ != "counter" {
		panic("metrics: tipe metrik fungsi harus gauge atau counter")
	}
	r.add(&family{name: name, help: help, typ: typ, labels: labels, render: func(w io.Writer, f *family) {
		samples := fn()
		sort.Slice(samples, func(i, j int) bool { return labelKey(samples[i].Labels) < labelKey(samples[j].Labels) })
		for _, s := range samples {
			if len(s.Labels) != len(f.labels) {
				continue
			}
			writeSample(w, f.name, f.labels, s.Labels, "", s.Value)
		}
	}})
}

// Gauge metrik tanpa label.
func (r *Registry) Gauge(name, help string, fn func() float64) {
	r.Func(name, help, "gauge", nil, func() []Sample { return []Sample{{Value: fn()}} })
}

// CounterFunc counter tanpa label dari sumber lain yang hanya naik.
func (r *Registry) CounterFunc(name, help string, fn func() float64) {
	r.Func(name, help, "counter", nil, func() []Sample { return []Sample{{Value: fn()}} })
}

// ---- keluaran ----

// ContentType nilai Content-Type respons scrape.
const ContentType = "text/plain; version=0.0.4; charset=utf-8"

// Write menulis semua metrik, terurut nama, dalam format teks Prometheus. Metrik internal
// registry (seri yang dibuang) ikut ditulis.
func (r *Registry) Write(w io.Writer) {
	r.mu.Lock()
	list := make([]*family, 0, len(r.families))
	for _, f := range r.families {
		list = append(list, f)
	}
	r.mu.Unlock()
	list = append(list, &family{name: "kancil_metrics_dropped_series_total", typ: "counter",
		help:   "Seri metrik baru yang dibuang karena melewati batas kardinalitas.",
		render: func(w io.Writer, f *family) { writeSample(w, f.name, nil, nil, "", float64(r.dropped.Load())) }})
	sort.Slice(list, func(i, j int) bool { return list[i].name < list[j].name })
	for _, f := range list {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", f.name, escapeHelp(f.help), f.name, f.typ)
		f.render(w, f)
	}
}

func writeSample(w io.Writer, name string, labelNames, values []string, extra string, v float64) {
	var b strings.Builder
	b.WriteString(name)
	if len(labelNames) > 0 || extra != "" {
		b.WriteByte('{')
		for i, l := range labelNames {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(l)
			b.WriteString(`="`)
			b.WriteString(escapeLabel(values[i]))
			b.WriteByte('"')
		}
		if extra != "" {
			if len(labelNames) > 0 {
				b.WriteByte(',')
			}
			b.WriteString(extra)
		}
		b.WriteByte('}')
	}
	b.WriteByte(' ')
	b.WriteString(formatFloat(v))
	b.WriteByte('\n')
	_, _ = io.WriteString(w, b.String())
}

func formatFloat(v float64) string {
	switch {
	case math.IsNaN(v):
		return "NaN"
	case math.IsInf(v, 1):
		return "+Inf"
	case math.IsInf(v, -1):
		return "-Inf"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

var (
	labelEscaper = strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`)
	helpEscaper  = strings.NewReplacer(`\`, `\\`, "\n", `\n`)
)

func escapeLabel(s string) string { return labelEscaper.Replace(toValidUTF8(s)) }
func escapeHelp(s string) string  { return helpEscaper.Replace(s) }

func toValidUTF8(s string) string { return strings.ToValidUTF8(s, "�") }

func labelKey(values []string) string { return strings.Join(values, "\xff") }
