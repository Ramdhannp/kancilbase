package hooks

import (
	"fmt"
	"regexp"
	"runtime/debug"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// transpileError error kompilasi TypeScript dengan posisi di file .ts (baris & kolom mulai 1).
type transpileError struct {
	msg          string
	line, column int
}

func (e *transpileError) Error() string                { return e.msg }
func (e *transpileError) Position() (line, column int) { return e.line, e.column }

// esbuildTarget versi JavaScript yang dihasilkan; goja mendukung ES2017 dengan baik.
const esbuildTarget = api.ES2017

// moduleSyntax import/export nilai (bukan tipe) yang tidak bisa dijalankan sebagai script.
var moduleSyntax = regexp.MustCompile(`^\s*(import\s+(?:[\w*{]|["'])|export\s+(?:default|const|let|var|function|class|async|\{|\*))`)

// Esbuild Transpiler bawaan: TypeScript → JavaScript dengan esbuild yang di-embed di binary.
// Hasilnya membawa source map inline, sehingga baris di stack trace dan pendaftaran hook
// menunjuk ke file .ts aslinya. Hook berjalan sebagai script biasa (global routerAdd, $app, dst.),
// jadi import/export nilai ditolak dengan pesan yang jelas; `import type` boleh karena dihapus.
func Esbuild(path, src string) (string, error) {
	r := api.Transform(src, api.TransformOptions{
		Loader:     api.LoaderTS,
		Sourcefile: path,
		Sourcemap:  api.SourceMapInline,
		Target:     esbuildTarget,
		LogLevel:   api.LogLevelSilent,
	})
	if len(r.Errors) > 0 {
		e := r.Errors[0]
		te := &transpileError{msg: "TypeScript: " + e.Text}
		if e.Location != nil {
			te.line, te.column = e.Location.Line, e.Location.Column+1
		}
		if n := len(r.Errors) - 1; n > 0 {
			te.msg += fmt.Sprintf(" (dan %d error lain)", n)
		}
		return "", te
	}
	code := string(r.Code)
	for i, line := range strings.Split(code, "\n") {
		if moduleSyntax.MatchString(line) {
			// Cari baris aslinya di sumber .ts untuk pesan yang menunjuk tempat yang benar.
			ln := i + 1
			for j, orig := range strings.Split(src, "\n") {
				if moduleSyntax.MatchString(orig) {
					ln = j + 1
					break
				}
			}
			return "", &transpileError{
				msg:  "import/export belum didukung di kb_hooks: gunakan global (routerAdd, onRecord*, cronAdd, $app) langsung di file ini.",
				line: ln, column: 1,
			}
		}
	}
	return code, nil
}

// EsbuildVersion versi esbuild yang ikut di-build (dari info modul binary).
func EsbuildVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, d := range bi.Deps {
			if d.Path == "github.com/evanw/esbuild" {
				return strings.TrimPrefix(d.Version, "v") + " (embedded)"
			}
		}
	}
	return "embedded"
}
