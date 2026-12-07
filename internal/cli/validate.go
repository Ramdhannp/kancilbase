package cli

import (
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// printFlags mencetak flag dengan gaya --nama (sama dengan dokumentasi), terurut, beserta
// nilai bawaannya.
func printFlags(w io.Writer, fs *flag.FlagSet) {
	type row struct{ name, usage string }
	var rows []row
	width := 0
	fs.VisitAll(func(f *flag.Flag) {
		name := "--" + f.Name
		if _, isBool := f.Value.(interface{ IsBoolFlag() bool }); !isBool {
			name += " <" + argName(f) + ">"
		}
		usage := f.Usage
		if def := f.DefValue; def != "" && def != "false" && !strings.Contains(usage, "bawaan") {
			usage += " (bawaan: " + def + ")"
		}
		rows = append(rows, row{name, usage})
		width = max(width, len(name))
	})
	sort.Slice(rows, func(i, j int) bool { return rows[i].name < rows[j].name })
	for _, r := range rows {
		fmt.Fprintf(w, "  %-*s  %s\n", width, r.name, r.usage)
	}
	fmt.Fprintf(w, "  %-*s  %s\n", width, "-h, --help", "tampilkan bantuan ini")
}

// argName nama argumen flag dari tanda `nama` di usage (konvensi paket flag), atau tipenya.
func argName(f *flag.Flag) string {
	if name, _ := flag.UnquoteUsage(f); name != "" {
		return name
	}
	return "nilai"
}

// validateHTTPAddr alamat listen host:port (host boleh kosong), port 0–65535.
func validateHTTPAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return usagef("--http %q tidak valid: pakai host:port, mis. :8090 atau 127.0.0.1:8090", addr)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 0 || n > 65535 {
		return usagef("--http %q: port harus angka 0–65535", addr)
	}
	if host != "" && net.ParseIP(host) == nil && strings.ContainsAny(host, " /") {
		return usagef("--http %q: host tidak valid", addr)
	}
	return nil
}

// validatePublicURL URL absolut http(s) tanpa query/fragment; boleh kosong.
func validatePublicURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return usagef("--public-url %q tidak valid: pakai URL lengkap, mis. https://api.contoh.id", raw)
	}
	return nil
}

// validateDir folder yang diberikan eksplisit harus ada dan berupa folder.
func validateDir(flagName, dir string) error {
	st, err := os.Stat(dir)
	if err != nil {
		return usagef("%s %q tidak ditemukan", flagName, dir)
	}
	if !st.IsDir() {
		return usagef("%s %q bukan folder", flagName, dir)
	}
	return nil
}

// validateDatabaseURL memeriksa format DATABASE_URL tanpa terhubung. Pesan tidak pernah memuat
// isi URL (bisa berisi password).
func validateDatabaseURL(dsn string) error {
	if dsn == "" {
		return usagef("DATABASE_URL belum diisi (contoh: postgres://user:pass@host:5432/db)")
	}
	if _, err := pgxpool.ParseConfig(dsn); err != nil {
		return usagef("DATABASE_URL tidak valid; formatnya postgres://user:pass@host:5432/db atau \"host=… dbname=…\"")
	}
	return nil
}

// flagSet true bila flag diisi eksplisit di baris perintah.
func flagSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}

// suggest kandidat terdekat untuk salah ketik (jarak edit ≤ 2), atau "".
func suggest(input string, options []string) string {
	best, bestDist := "", 3
	for _, o := range options {
		if d := editDistance(input, o); d < bestDist {
			best, bestDist = o, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
