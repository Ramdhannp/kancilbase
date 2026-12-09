//go:build noesbuild

package hooks

import (
	"errors"
	"strings"
	"testing"
)

// Build minimal (-tags noesbuild): Esbuild menolak TypeScript dengan pesan yang menyebut penyebab
// dan jalan keluarnya, lengkap dengan posisi.
func TestNoEsbuildRejectsTypeScript(t *testing.T) {
	js, err := Esbuild("orders.ts", `const x: number = 1`)
	if err == nil || js != "" {
		t.Fatalf("seharusnya ditolak: js=%q err=%v", js, err)
	}
	for _, want := range []string{"TypeScript tidak didukung", "noesbuild", ".js"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("pesan harus memuat %q: %s", want, err)
		}
	}
	var pe PositionedError
	if !errors.As(err, &pe) {
		t.Fatalf("galat harus membawa posisi: %T", err)
	}
	if l, c := pe.Position(); l != 1 || c != 1 {
		t.Errorf("posisi %d:%d", l, c)
	}
	if !strings.Contains(EsbuildVersion(), "noesbuild") {
		t.Errorf("versi: %q", EsbuildVersion())
	}
}

// File .ts gagal dimuat dengan pesan itu, sementara file .js di folder yang sama tetap berjalan.
func TestNoEsbuildLoadKeepsJavaScript(t *testing.T) {
	dir := writeHooks(t, map[string]string{
		"a.ts": `onRecordBeforeCreate("orders", (e: any) => e.next())`,
		"b.js": `onRecordBeforeCreate("orders", (e) => e.next())`,
	})
	r, err := Load(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	ts := fileByPath(t, r, "a.ts")
	if ts.Status != "error" || ts.Error == nil || !strings.Contains(ts.Error.Message, "noesbuild") || len(ts.Registrations) != 0 {
		t.Fatalf("a.ts: %+v", ts)
	}
	if js := fileByPath(t, r, "b.js"); js.Status != "loaded" || len(js.Registrations) != 1 {
		t.Fatalf("b.js: %+v", js)
	}
}
