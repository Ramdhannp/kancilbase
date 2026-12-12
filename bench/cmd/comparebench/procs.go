package main

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

type snap struct {
	n        int
	rss, pss float64
}

// procSnapshot menjumlahkan RSS dan PSS (MB) proses yang cmdline-nya cocok regex. Spesifikasi: nama=regex.
func procSnapshot(specs []string) map[string]snap {
	out := map[string]snap{}
	ents, _ := os.ReadDir("/proc")
	for _, sp := range specs {
		name, expr, ok := strings.Cut(sp, "=")
		if !ok {
			continue
		}
		re, err := regexp.Compile(expr)
		if err != nil {
			continue
		}
		var s snap
		self := os.Getpid()
		for _, e := range ents {
			pid, err := strconv.Atoi(e.Name())
			if err != nil || pid == self {
				continue
			}
			cmd, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
			if err != nil || len(cmd) == 0 {
				continue
			}
			if !re.MatchString(strings.ReplaceAll(string(cmd), "\x00", " ")) {
				continue
			}
			s.n++
			s.rss += kbField(fmt.Sprintf("/proc/%d/status", pid), "VmRSS:") / 1024
			s.pss += kbField(fmt.Sprintf("/proc/%d/smaps_rollup", pid), "Pss:") / 1024
		}
		out[name] = s
	}
	return out
}

func kbField(path, key string) float64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, key) {
			var kb float64
			_, _ = fmt.Sscanf(strings.TrimSpace(l[len(key):]), "%f", &kb)
			return kb
		}
	}
	return 0
}

func procReport(specs []string, before map[string]snap) []ProcRes {
	after := procSnapshot(specs)
	var res []ProcRes
	for _, sp := range specs {
		name, _, _ := strings.Cut(sp, "=")
		pss := round(after[name].pss, 1)
		if after[name].n > 0 && after[name].pss == 0 {
			pss = -1 // smaps_rollup tidak terbaca (proses milik pengguna lain, mis. container tanpa root)
		}
		res = append(res, ProcRes{Name: name, Procs: after[name].n, RSSStart: round(before[name].rss, 1), RSSEnd: round(after[name].rss, 1), PSSEnd: pss})
	}
	return res
}
