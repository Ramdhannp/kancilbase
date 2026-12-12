package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
)

func notifyContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// Ambang dari plan 3 §5 (Definition of Done). Metrik tanpa ambang di repo dilaporkan tanpa status.
const (
	targetBinaryMB  = 30.0
	targetIdleMB    = 50.0
	targetStartupMs = 1000.0
)

func verdict(ok bool) string {
	if ok {
		return "lulus"
	}
	return "**GAGAL**"
}

// renderMarkdown membuat ringkasan hasil dalam Markdown (ditempel ke bench/RESULTS.md).
func renderMarkdown(r *Results) string {
	var b strings.Builder
	e := r.Env
	fmt.Fprintf(&b, "### Lingkungan\n\n")
	fmt.Fprintf(&b, "| | |\n|---|---|\n")
	fmt.Fprintf(&b, "| Commit | `%s` |\n| Versi binary | `%s` |\n| Go | %s |\n| Postgres | %s |\n| CPU | %s (%d core) |\n| RAM mesin | %d MB |\n| OS | %s, kernel %s |\n| Waktu | %s |\n\n",
		e.Commit, e.Version, e.Go, e.Postgres, e.CPU, e.Cores, e.MemTotalMB, e.OS, e.Kernel, r.StartedAt)

	fmt.Fprintf(&b, "### Metrik dengan ambang\n\n| Metrik | Hasil | Ambang | Status |\n|---|---|---|---|\n")
	if r.Size != nil {
		m := mb(r.Size.Bytes)
		fmt.Fprintf(&b, "| Ukuran binary (linux/amd64, UI tertanam) | %.2f MB (%d byte) | < %.0f MB | %s |\n", m, r.Size.Bytes, targetBinaryMB, verdict(m < targetBinaryMB))
	}
	if s := r.Startup; s != nil {
		fmt.Fprintf(&b, "| Startup sampai `/api/health` 200 (warm, median %d start) | %.0f ms (p95 %.0f, maks %.0f) | < %.0f ms | %s |\n", len(s.WarmMs), s.WarmMed, s.WarmP95, s.WarmMax, targetStartupMs, verdict(s.WarmP95 < targetStartupMs))
		fmt.Fprintf(&b, "| Startup pertama, database kosong (migrasi sistem ikut jalan) | %.0f ms | < %.0f ms | %s |\n", s.ColdMs, targetStartupMs, verdict(s.ColdMs < targetStartupMs))
	}
	if i := r.Idle; i != nil {
		fmt.Fprintf(&b, "| RAM idle (RSS, %d record seed, %.0f detik setelah start) | %.1f MB (RSS setelah start %.1f MB, puncak/VmHWM %.1f MB, PSS %.1f MB, heap Go %.1f MB) | < %.0f MB | %s |\n",
			i.SeedRecords, i.WaitSeconds, i.RSSIdleMB, i.RSSAfterStart, i.RSSPeakMB, i.PSSIdleMB, i.HeapInuseMB, targetIdleMB, verdict(i.RSSIdleMB < targetIdleMB))
	}
	b.WriteString("\n")

	if len(r.List) > 0 {
		fmt.Fprintf(&b, "### Latency list (1 koneksi, berurutan; collection `%s`)\n\n| Skenario | p50 | p95 | p99 | maks | ukuran respons | error |\n|---|---|---|---|---|---|---|\n", itemsColl)
		for _, l := range r.List {
			fmt.Fprintf(&b, "| %s | %.2f ms | %.2f ms | %.2f ms | %.2f ms | %.1f KB | %d/%d |\n", l.Name, l.P50, l.P95, l.P99, l.Max, float64(l.Bytes)/1024, l.Errors, l.Requests)
		}
		b.WriteString("\n")
	}
	if len(r.Read) > 0 {
		fmt.Fprintf(&b, "### Throughput endpoint baca (%d koneksi bersamaan)\n\n| Endpoint | req/detik | p50 | p95 | p99 | request | error | RSS sesudah |\n|---|---|---|---|---|---|---|---|\n", r.Read[0].Concurrency)
		for _, t := range r.Read {
			fmt.Fprintf(&b, "| %s | %.0f | %.2f ms | %.2f ms | %.2f ms | %d | %d | %.1f MB |\n", t.Name, t.RPS, t.P50, t.P95, t.P99, t.Requests, t.Errors, t.RSSMB)
		}
		b.WriteString("\n")
	}
	if u := r.Upload; u != nil {
		fmt.Fprintf(&b, "### Unggah berkas %d MB berulang (%d unggahan berurutan, driver lokal)\n\n| | |\n|---|---|\n", u.SizeMB, u.Count)
		fmt.Fprintf(&b, "| Berhasil / gagal | %d / %d (terpasang ke record: %d) |\n", u.Count-u.Failed, u.Failed, u.AttachedCount)
		fmt.Fprintf(&b, "| Latency unggah p50 / p95 | %.0f ms / %.0f ms |\n| Throughput | %.1f MB/detik |\n", u.P50, u.P95, u.MBps)
		fmt.Fprintf(&b, "| Heap Go in-use sebelum / puncak / sesudah | %.1f / %.1f / %.1f MB (lonjakan %.1f MB) |\n", u.HeapBeforeMB, u.HeapPeakMB, u.HeapAfterMB, u.HeapSpikeMB)
		fmt.Fprintf(&b, "| RSS sebelum / puncak / sesudah | %.1f / %.1f / %.1f MB (lonjakan %.1f MB) |\n\n", u.RSSBeforeMB, u.RSSPeakMB, u.RSSAfterMB, u.RSSSpikeMB)
	}
	return b.String()
}
