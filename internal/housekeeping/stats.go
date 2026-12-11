package housekeeping

import (
	"sort"
	"sync"
	"time"
)

// Stats menampung hasil putaran housekeeping di memori (per instance) untuk metrik. Nilai nol siap
// dipakai; semua metode aman dipanggil bersamaan, dan penerima nil diabaikan.
type Stats struct {
	mu       sync.Mutex
	runs     map[string]int64 // result -> jumlah putaran
	rows     map[string]int64 // langkah -> jumlah baris yang ditangani
	last     time.Time
	lastDur  time.Duration
	lastFail bool
}

// Hasil putaran di Snapshot.Runs.
const (
	ResultOK      = "ok"      // semua langkah berhasil
	ResultError   = "error"   // sekurangnya satu langkah gagal
	ResultSkipped = "skipped" // instance lain sedang bekerja (kunci advisory dipegang)
)

// Snapshot salinan konsisten Stats.
type Snapshot struct {
	// Runs jumlah putaran per hasil (selalu memuat ketiga kunci Result*).
	Runs map[string]int64
	// Rows jumlah baris yang ditangani per langkah (selalu memuat semua Step*).
	Rows map[string]int64
	// LastRun waktu putaran terakhir yang benar-benar bekerja selesai (nol = belum ada); LastDuration
	// lamanya; LastFailed apakah putaran itu punya langkah yang gagal.
	LastRun      time.Time
	LastDuration time.Duration
	LastFailed   bool
}

var allSteps = []string{StepSessions, StepTokens, StepOAuthStates, StepOrphanSessions, StepOrphanTokens, StepOutbox, StepCronRuns, StepLogs}

func (s *Stats) record(rep Report, d time.Duration, err error) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runs == nil {
		s.runs, s.rows = map[string]int64{}, map[string]int64{}
	}
	switch {
	case rep.Skipped:
		s.runs[ResultSkipped]++
		return
	case err != nil:
		s.runs[ResultError]++
	default:
		s.runs[ResultOK]++
	}
	for step, n := range rep.Counts {
		s.rows[step] += int64(n)
	}
	s.last, s.lastDur, s.lastFail = time.Now(), d, err != nil
}

// Snapshot menyalin keadaan saat ini.
func (s *Stats) Snapshot() Snapshot {
	out := Snapshot{Runs: map[string]int64{ResultOK: 0, ResultError: 0, ResultSkipped: 0}, Rows: map[string]int64{}}
	for _, st := range allSteps {
		out.Rows[st] = 0
	}
	if s == nil {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.runs {
		out.Runs[k] = v
	}
	for k, v := range s.rows {
		out.Rows[k] = v
	}
	out.LastRun, out.LastDuration, out.LastFailed = s.last, s.lastDur, s.lastFail
	return out
}

// Steps nama langkah terurut, untuk label metrik yang stabil.
func Steps() []string {
	out := append([]string(nil), allSteps...)
	sort.Strings(out)
	return out
}
