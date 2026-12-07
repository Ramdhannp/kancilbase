package hooks

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Schedule jadwal cron 5 kolom (menit jam tanggal bulan hari-minggu), selalu UTC. Sintaks sama
// dengan parser di admin UI: *, angka, daftar (1,15), rentang (8-17), langkah (*/15, 0-30/10),
// dan makro @hourly, @daily, @weekly, @monthly, @yearly.
type Schedule struct {
	minute, hour, dom, month, dow [64]bool
	domAny, dowAny                bool
}

var cronMacros = map[string]string{
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
	"@monthly":  "0 0 1 * *",
	"@weekly":   "0 0 * * 0",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@hourly":   "0 * * * *",
}

var cronSpecs = [5]struct {
	name     string
	min, max int
}{{"menit", 0, 59}, {"jam", 0, 23}, {"tanggal", 1, 31}, {"bulan", 1, 12}, {"hari", 0, 7}}

var cronPart = regexp.MustCompile(`^(\*|\d+)(?:-(\d+))?(?:/(\d+))?$`)

// ParseCron mem-parsing jadwal; pesan error berbahasa Indonesia untuk ditampilkan di admin.
func ParseCron(expr string) (*Schedule, error) {
	src := strings.TrimSpace(expr)
	if m, ok := cronMacros[strings.ToLower(src)]; ok {
		src = m
	}
	parts := strings.Fields(src)
	if len(parts) != 5 {
		return nil, fmt.Errorf("jadwal harus 5 kolom (menit jam tanggal bulan hari), dapat %d", len(parts))
	}
	s := &Schedule{domAny: parts[2] == "*", dowAny: parts[4] == "*"}
	sets := []*[64]bool{&s.minute, &s.hour, &s.dom, &s.month, &s.dow}
	for i, p := range parts {
		if err := parseCronField(p, i, sets[i]); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func parseCronField(src string, idx int, out *[64]bool) error {
	spec := cronSpecs[idx]
	for _, part := range strings.Split(src, ",") {
		m := cronPart.FindStringSubmatch(part)
		if m == nil || (m[1] == "*" && m[2] != "") {
			return fmt.Errorf("kolom %s %q tidak dikenali", spec.name, part)
		}
		lo, hi := spec.min, spec.max
		if m[1] != "*" {
			lo, _ = strconv.Atoi(m[1])
			hi = lo
			if m[2] != "" {
				hi, _ = strconv.Atoi(m[2])
			} else if m[3] != "" {
				hi = spec.max
			}
		}
		step := 1
		if m[3] != "" {
			step, _ = strconv.Atoi(m[3])
		}
		if lo < spec.min || hi > spec.max {
			return fmt.Errorf("%s harus %d–%d (dapat %q)", spec.name, spec.min, spec.max, part)
		}
		if lo > hi {
			return fmt.Errorf("rentang %s %q terbalik", spec.name, part)
		}
		if step < 1 {
			return fmt.Errorf("langkah %s %q harus minimal 1", spec.name, part)
		}
		for v := lo; v <= hi; v += step {
			if idx == 4 && v == 7 {
				out[0] = true // 7 = Minggu juga
			} else {
				out[v] = true
			}
		}
	}
	return nil
}

// Matches apakah menit t (UTC) termasuk jadwal.
func (s *Schedule) Matches(t time.Time) bool {
	t = t.UTC()
	if !s.minute[t.Minute()] || !s.hour[t.Hour()] || !s.month[int(t.Month())] {
		return false
	}
	return s.dayMatches(t)
}

// Next waktu jalan pertama setelah `after` (UTC), atau zero time bila tidak ada dalam 4 tahun.
func (s *Schedule) Next(after time.Time) time.Time {
	t := after.UTC().Truncate(time.Minute).Add(time.Minute)
	limit := after.Add(4 * 366 * 24 * time.Hour)
	for !t.After(limit) {
		switch {
		case !s.month[int(t.Month())]:
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, time.UTC)
		case !s.dayMatches(t):
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, time.UTC)
		case !s.hour[t.Hour()]:
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, time.UTC)
		case !s.minute[t.Minute()]:
			t = t.Add(time.Minute)
		default:
			return t
		}
	}
	return time.Time{}
}

// dayMatches aturan cron standar: bila tanggal dan hari-minggu sama-sama dibatasi, cukup salah satu.
func (s *Schedule) dayMatches(t time.Time) bool {
	dom, dow := s.dom[t.Day()], s.dow[int(t.Weekday())]
	if !s.domAny && !s.dowAny {
		return dom || dow
	}
	return dom && dow
}
