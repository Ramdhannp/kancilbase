// Command envdocs memeriksa bahwa setiap variabel lingkungan KANCIL_* yang dibaca kode terdokumentasi
// di referensi env situs (site/production/env.md dan site/id/production/env.md), dan sebaliknya
// tidak ada variabel di dokumen yang sudah tidak dikenal kode. Dijalankan di workflow situs:
//
//	go run ./scripts/envdocs
//
// Sumber kebenaran ada dua: (1) string literal "KANCIL_..." di kode non-tes (internal/, cmd/), dan
// (2) pengaturan plugin bawaan, yang nama variabelnya dibentuk plugins.EnvName dari Manifest().
// Awalan "KANCIL_PLUGIN_" sendiri bukan variabel (pola), jadi tidak dihitung.
package main

import (
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/plugins/midtrans"
	"github.com/Ramdhannp/kancilbase/internal/plugins/otpwhatsapp"
	"github.com/Ramdhannp/kancilbase/internal/plugins/xendit"
)

var (
	literal = regexp.MustCompile(`"(KANCIL_[A-Z0-9_]*[A-Z0-9])"`)
	mention = regexp.MustCompile(`KANCIL_[A-Z0-9]+(?:_[A-Z0-9]+)*`)
)

// documentedOnly variabel yang boleh ada di dokumen walau tidak ada literal di kode: contoh pola
// plugin yang dibentuk dinamis di luar plugin bawaan (mis. plugin contoh slug-artikel).
var documentedOnly = map[string]bool{}

func main() {
	root := flag.String("root", ".", "akar repositori")
	list := flag.Bool("list", false, "cetak semua variabel yang dikenal kode (dan berhenti)")
	flag.Parse()
	if *list {
		code := known(*root)
		names := make([]string, 0, len(code))
		for v := range code {
			names = append(names, v)
		}
		sort.Strings(names)
		for _, v := range names {
			fmt.Printf("%-48s %s\n", v, code[v])
		}
		return
	}
	problems, n, err := check(*root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "envdocs: %v\n", err)
		os.Exit(2)
	}
	if len(problems) > 0 {
		fmt.Fprintln(os.Stderr, strings.Join(problems, "\n"))
		os.Exit(1)
	}
	fmt.Printf("envdocs: %d variabel KANCIL_* terdokumentasi di %d halaman\n", n, len(docPages))
}

// docPages halaman referensi env yang harus memuat semua variabel (EN dan ID).
var docPages = []string{"site/production/env.md", "site/id/production/env.md"}

// known semua variabel yang dikenal kode beserta asalnya.
func known(root string) map[string]string {
	code := fromCode(root)
	for _, v := range fromPlugins() {
		code[v] = "plugin bawaan"
	}
	return code
}

// check membandingkan kode dengan dokumen; problems kosong bila cocok. n = jumlah variabel di kode.
func check(root string) (problems []string, n int, err error) {
	code := known(root)
	for _, d := range docPages {
		b, rerr := os.ReadFile(filepath.Join(root, d))
		if rerr != nil {
			return nil, 0, rerr
		}
		have := map[string]bool{}
		for _, m := range mention.FindAllString(string(b), -1) {
			have[m] = true
		}
		var missing, stale []string
		for v := range code {
			if !have[v] {
				missing = append(missing, v+"  ("+code[v]+")")
			}
		}
		for v := range have {
			if _, ok := code[v]; !ok && !documentedOnly[v] && v != "KANCIL_PLUGIN" {
				stale = append(stale, v)
			}
		}
		sort.Strings(missing)
		sort.Strings(stale)
		if len(missing) > 0 {
			problems = append(problems, fmt.Sprintf("FAIL %s: variabel di kode yang belum terdokumentasi:\n  %s", d, strings.Join(missing, "\n  ")))
		}
		if len(stale) > 0 {
			problems = append(problems, fmt.Sprintf("FAIL %s: variabel di dokumen yang tidak ada di kode:\n  %s", d, strings.Join(stale, "\n  ")))
		}
	}
	return problems, len(code), nil
}

// fromCode mengumpulkan string literal KANCIL_* di berkas Go non-tes beserta lokasi pertama.
func fromCode(root string) map[string]string {
	out := map[string]string{}
	for _, dir := range []string{"internal", "cmd"} {
		_ = filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			b, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			for _, m := range literal.FindAllStringSubmatch(string(b), -1) {
				if _, ok := out[m[1]]; !ok {
					rel, _ := filepath.Rel(root, path)
					out[m[1]] = filepath.ToSlash(rel)
				}
			}
			return nil
		})
	}
	return out
}

// fromPlugins nama env semua pengaturan plugin bawaan, dari manifest yang sama dengan yang dibaca server.
func fromPlugins() []string {
	var out []string
	for _, p := range []plugins.Plugin{midtrans.New(midtrans.Options{}), xendit.New(xendit.Options{}), otpwhatsapp.New(otpwhatsapp.Options{})} {
		m := p.Manifest()
		for _, s := range m.Settings {
			out = append(out, plugins.EnvName(m.Name, s.Key))
		}
	}
	sort.Strings(out)
	return out
}
