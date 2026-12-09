//go:build noesbuild

package hooks

import "errors"

// Build minimal (-tags noesbuild): tanpa esbuild di binary, sehingga binary lebih kecil. File .ts
// di kb_hooks/ ditolak dengan pesan yang jelas; file .js tetap berjalan seperti biasa.

// ErrTypeScriptUnavailable dikembalikan untuk file .ts pada build tanpa esbuild.
var ErrTypeScriptUnavailable = errors.New("TypeScript tidak didukung di build ini (dibangun dengan -tags noesbuild): gunakan file .js, atau pakai binary rilis bawaan yang menyertakan esbuild.")

// Esbuild pada build minimal selalu menolak file .ts.
func Esbuild(path, src string) (string, error) {
	return "", &transpileError{msg: ErrTypeScriptUnavailable.Error(), line: 1, column: 1}
}

// EsbuildVersion untuk build minimal.
func EsbuildVersion() string { return "tidak disertakan (-tags noesbuild)" }
