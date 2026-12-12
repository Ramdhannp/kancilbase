package cli

import "testing"

func TestFormatVersion(t *testing.T) {
	cases := []struct {
		name, version, commit, date, want string
	}{
		{"lengkap", "v0.5.0", "3600f8a1b754774dc6e1e854518f22cb2fc91991", "2026-12-12T07:20:20Z",
			"kancil v0.5.0 (commit 3600f8a1b754, dibangun 2026-12-12T07:20:20Z)"},
		{"commit pendek", "v0.5.0", "3600f8a", "2026-12-12T07:20:20Z",
			"kancil v0.5.0 (commit 3600f8a, dibangun 2026-12-12T07:20:20Z)"},
		{"dirty", "dev", "3600f8a1b754774dc6e1e854518f22cb2fc91991-dirty", "2026-12-12T07:20:20Z",
			"kancil dev (commit 3600f8a1b754-dirty, dibangun 2026-12-12T07:20:20Z)"},
		{"tidak diketahui", "dev", "", "",
			"kancil dev (commit tidak diketahui, dibangun tidak diketahui)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := formatVersion(c.version, c.commit, c.date); got != c.want {
				t.Fatalf("formatVersion = %q, want %q", got, c.want)
			}
		})
	}
}

// Nilai ldflags menang atas info VCS.
func TestVersionLineUsesLdflags(t *testing.T) {
	oldV, oldC, oldD := Version, Commit, Date
	t.Cleanup(func() { Version, Commit, Date = oldV, oldC, oldD })
	Version, Commit, Date = "v9.9.9", "abcdef0123456789abcdef", "2030-01-02T03:04:05Z"
	want := "kancil v9.9.9 (commit abcdef012345, dibangun 2030-01-02T03:04:05Z)"
	if got := versionLine(); got != want {
		t.Fatalf("versionLine = %q, want %q", got, want)
	}
}
