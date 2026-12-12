package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// metric mengambil satu angka dari hasil skenario; ok=false bila tidak ada (mis. skenario dilewati).
type metric struct {
	head string
	get  func(Result) (float64, bool)
	dec  int
	pair bool // tampilkan rentang min–maks
}

func seqM(head string, f func(*Lat) float64) metric {
	return metric{head, func(r Result) (float64, bool) {
		if r.Seq == nil {
			return 0, false
		}
		return f(r.Seq), true
	}, 2, false}
}

func loadM(head string, dec int, rng bool, f func(*Load) float64) metric {
	return metric{head, func(r Result) (float64, bool) {
		if r.Load == nil {
			return 0, false
		}
		return f(r.Load), true
	}, dec, rng}
}

func rtM(head string, dec int, f func(*RTRes) float64) metric {
	return metric{head, func(r Result) (float64, bool) {
		if r.RT == nil {
			return 0, false
		}
		return f(r.RT), true
	}, dec, false}
}

// renderMarkdown membaca semua berkas hasil (satu produk boleh punya beberapa run) dan mencetak tabel
// Markdown berisi median antar-run; rentang min–maks ditampilkan untuk throughput.
func renderMarkdown(globs []string) (string, error) {
	var files []string
	for _, g := range globs {
		m, err := filepath.Glob(g)
		if err != nil {
			return "", err
		}
		files = append(files, m...)
	}
	sort.Strings(files)
	by := map[string][]*Report{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return "", err
		}
		var r Report
		if err := json.Unmarshal(b, &r); err != nil {
			return "", fmt.Errorf("%s: %w", f, err)
		}
		by[r.Target] = append(by[r.Target], &r)
	}
	if len(by) == 0 {
		return "", fmt.Errorf("tidak ada berkas hasil yang cocok dengan %v", globs)
	}
	var order []string
	for t := range by {
		order = append(order, t)
	}
	sort.Slice(order, func(i, j int) bool { return rank(order[i]) < rank(order[j]) })

	var sb strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&sb, f, a...) }

	var runs []string
	for _, t := range order {
		runs = append(runs, fmt.Sprintf("%s ×%d", nameOf(t), len(by[t])))
	}
	w("Run: %s. Angka = median antar-run; rentang min–maks di kurung untuk throughput. Satuan ms kecuali disebut lain.\n\n", strings.Join(runs, ", "))

	scenarioTable := func(title, scen string, ms []metric) {
		w("### %s\n\n| Produk |", title)
		for _, m := range ms {
			w(" %s |", m.head)
		}
		w("\n|---|%s\n", strings.Repeat("---|", len(ms)))
		for _, t := range order {
			var rs []Result
			for _, rep := range by[t] {
				for _, r := range rep.Results {
					if r.Name == scen {
						rs = append(rs, r)
					}
				}
			}
			w("| %s |", nameOf(t))
			if skip := firstSkip(rs); skip != "" || len(rs) == 0 {
				if skip == "" {
					skip = "tidak ada hasil"
				}
				w(" _tidak diukur: %s_ |%s\n", skip, strings.Repeat(" |", len(ms)-1))
				continue
			}
			for _, m := range ms {
				w(" %s |", summarize(rs, m))
			}
			w("\n")
		}
		w("\n")
	}
	std := func(extra ...metric) []metric {
		return append([]metric{
			seqM("p50, 1 koneksi", func(l *Lat) float64 { return l.P50 }),
			seqM("p95, 1 koneksi", func(l *Lat) float64 { return l.P95 }),
			loadM("req/dtk, 32 koneksi", 0, true, func(l *Load) float64 { return l.RPS }),
			loadM("p50, 32 koneksi", 1, false, func(l *Load) float64 { return l.P50 }),
			loadM("p95, 32 koneksi", 1, false, func(l *Load) float64 { return l.P95 }),
			loadM("galat", 0, false, func(l *Load) float64 { return float64(l.Errors) }),
		}, extra...)
	}
	scenarioTable("List: `GET` 30 record, terotentikasi (tabel/collection 1.000 record)", "list", std())
	scenarioTable("Create: `POST` 1 record, terotentikasi, respons memuat record", "create", std())
	scenarioTable("Auth: login email + password (hash password sengaja mahal; lihat metodologi)", "auth", []metric{
		seqM("p50, 1 koneksi", func(l *Lat) float64 { return l.P50 }),
		seqM("p95, 1 koneksi", func(l *Lat) float64 { return l.P95 }),
		loadM("login/dtk, 4 koneksi", 0, true, func(l *Load) float64 { return l.RPS }),
		loadM("p95, 4 koneksi", 1, false, func(l *Load) float64 { return l.P95 }),
		loadM("galat", 0, false, func(l *Load) float64 { return float64(l.Errors) }),
	})
	scenarioTable("Realtime ringan: 50 pelanggan SSE, 100 record @ 20/dtk (latensi = terima − kirim)", "realtime", []metric{
		rtM("event diharapkan", 0, func(r *RTRes) float64 { return float64(r.Expected) }),
		rtM("terkirim", 0, func(r *RTRes) float64 { return float64(r.Delivered) }),
		rtM("hilang", 0, func(r *RTRes) float64 { return float64(r.Missing) }),
		rtM("p50", 2, func(r *RTRes) float64 { return r.P50 }),
		rtM("p95", 2, func(r *RTRes) float64 { return r.P95 }),
		rtM("p99", 2, func(r *RTRes) float64 { return r.P99 }),
		rtM("maks", 2, func(r *RTRes) float64 { return r.Max }),
	})

	// Memori proses server (RSS/PSS), sebelum dan sesudah seluruh skenario.
	w("### Memori proses server (MB)\n\n| Produk | Proses | RSS sebelum | RSS sesudah | PSS sesudah |\n|---|---|---|---|---|\n")
	for _, t := range order {
		names := map[string][]ProcRes{}
		var keys []string
		for _, rep := range by[t] {
			for _, p := range rep.Procs {
				if _, ok := names[p.Name]; !ok {
					keys = append(keys, p.Name)
				}
				names[p.Name] = append(names[p.Name], p)
			}
		}
		if len(keys) == 0 {
			w("| %s | _tidak dicatat_ | | | |\n", nameOf(t))
		}
		for _, k := range keys {
			ps := names[k]
			med := func(f func(ProcRes) float64) string {
				var v []float64
				for _, p := range ps {
					v = append(v, f(p))
				}
				if v[0] < 0 {
					return "n/d"
				}
				lo, hi := v[0], v[0]
				for _, x := range v {
					lo, hi = min(lo, x), max(hi, x)
				}
				return fmt.Sprintf("%.1f (%.1f–%.1f)", median(v), lo, hi)
			}
			w("| %s | %s (%d proses) | %s | %s | %s |\n", nameOf(t), k, ps[0].Procs,
				med(func(p ProcRes) float64 { return p.RSSStart }), med(func(p ProcRes) float64 { return p.RSSEnd }), med(func(p ProcRes) float64 { return p.PSSEnd }))
		}
	}
	w("\n")
	return sb.String(), nil
}

func firstSkip(rs []Result) string {
	for _, r := range rs {
		if r.Skipped != "" {
			return r.Skipped
		}
	}
	return ""
}

func summarize(rs []Result, m metric) string {
	var v []float64
	for _, r := range rs {
		if x, ok := m.get(r); ok {
			v = append(v, x)
		}
	}
	if len(v) == 0 {
		return "–"
	}
	f := func(x float64) string { return fmt.Sprintf("%.*f", m.dec, x) }
	med := median(v)
	if !m.pair || len(v) < 2 {
		return f(med)
	}
	lo, hi := v[0], v[0]
	for _, x := range v {
		lo, hi = min(lo, x), max(hi, x)
	}
	return fmt.Sprintf("%s (%s–%s)", f(med), f(lo), f(hi))
}

func median(v []float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	n := len(s)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

func rank(t string) int {
	switch t {
	case "kancilbase":
		return 0
	case "pocketbase":
		return 1
	}
	return 2
}

func nameOf(t string) string {
	switch t {
	case "kancilbase":
		return "KancilBase"
	case "pocketbase":
		return "PocketBase"
	case "supabase":
		return "Supabase (PostgREST + GoTrue)"
	}
	return t
}
