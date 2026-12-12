package cli

import (
	"runtime/debug"
	"strings"
)

// shortCommit panjang hash commit yang ditampilkan `kancil version`.
const shortCommit = 12

// versionLine satu baris untuk `kancil version`: "kancil v0.5.0 (commit 3600f8a1b754, dibangun 2026-12-12T07:20:20Z)".
// Nilai dari ldflags (Version, Commit, Date) didahulukan; bila kosong dipakai info VCS yang ditanam
// `go build`; yang tetap tidak diketahui ditulis "tidak diketahui".
func versionLine() string {
	commit, date := Commit, Date
	if commit == "" || date == "" {
		vcsCommit, vcsDate := vcsInfo()
		if commit == "" {
			commit = vcsCommit
		}
		if date == "" {
			date = vcsDate
		}
	}
	return formatVersion(Version, commit, date)
}

// formatVersion murni (tanpa efek samping) supaya mudah diuji.
func formatVersion(version, commit, date string) string {
	commit = strings.TrimSpace(commit)
	suffix := ""
	if strings.HasSuffix(commit, "-dirty") {
		commit, suffix = strings.TrimSuffix(commit, "-dirty"), "-dirty"
	}
	if len(commit) > shortCommit {
		commit = commit[:shortCommit]
	}
	if commit == "" {
		commit = "tidak diketahui"
	}
	date = strings.TrimSpace(date)
	if date == "" {
		date = "tidak diketahui"
	}
	return "kancil " + version + " (commit " + commit + suffix + ", dibangun " + date + ")"
}

// vcsInfo membaca vcs.revision/vcs.time/vcs.modified dari build info Go (ada pada `go build`
// di dalam repo git; kosong untuk `go run` atau build dari arsip tanpa .git).
func vcsInfo() (commit, date string) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "", ""
	}
	modified := false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value
		case "vcs.time":
			date = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if commit != "" && modified {
		commit += "-dirty"
	}
	return commit, date
}
