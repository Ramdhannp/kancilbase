package housekeeping

import (
	"errors"
	"testing"
	"time"
)

func TestStatsRecordAndSnapshot(t *testing.T) {
	var nilStats *Stats
	nilStats.record(Report{}, time.Second, nil) // tidak boleh panik
	if s := nilStats.Snapshot(); s.Runs[ResultOK] != 0 || len(s.Rows) != len(allSteps) {
		t.Fatalf("snapshot nil: %+v", s)
	}

	var st Stats
	st.record(Report{Counts: map[string]int{StepSessions: 3, StepLogs: 2}}, 2*time.Second, nil)
	st.record(Report{Counts: map[string]int{StepSessions: 1}}, time.Second, errors.New("gagal"))
	st.record(Report{Skipped: true}, 0, nil)
	s := st.Snapshot()
	if s.Runs[ResultOK] != 1 || s.Runs[ResultError] != 1 || s.Runs[ResultSkipped] != 1 {
		t.Errorf("runs: %v", s.Runs)
	}
	if s.Rows[StepSessions] != 4 || s.Rows[StepLogs] != 2 || s.Rows[StepOutbox] != 0 {
		t.Errorf("rows: %v", s.Rows)
	}
	// Putaran yang dilewati tidak mengubah "terakhir bekerja".
	if !s.LastFailed || s.LastDuration != time.Second || s.LastRun.IsZero() {
		t.Errorf("terakhir: %+v", s)
	}
	// Snapshot adalah salinan.
	s.Runs[ResultOK] = 99
	if st.Snapshot().Runs[ResultOK] != 1 {
		t.Error("snapshot bukan salinan")
	}
}
