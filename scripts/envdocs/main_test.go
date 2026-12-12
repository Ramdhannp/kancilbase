package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Referensi env di repositori ini harus lengkap: tes ini menjalankan pemeriksa yang sama dengan CI situs
// (go run ./scripts/envdocs), supaya `go test ./...` juga menangkap variabel baru yang belum ditulis.
func TestRepositoryEnvDocsComplete(t *testing.T) {
	problems, n, err := check("../..")
	if err != nil {
		t.Fatal(err)
	}
	if n < 20 {
		t.Fatalf("hanya %d variabel ditemukan; pemindai kode rusak?", n)
	}
	if len(problems) > 0 {
		t.Fatal(strings.Join(problems, "\n"))
	}
}

// Pemindai harus menemukan variabel di string literal, mengabaikan berkas tes dan komentar, dan
// pemeriksa harus melaporkan variabel kode yang tidak ada di dokumen maupun sebaliknya.
func TestCheckDetectsMissingAndStale(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("internal/a/a.go", "package a\nconst X = \"KANCIL_ALPHA\"\n// KANCIL_COMMENT_ONLY\n")
	write("internal/a/a_test.go", "package a\nconst Y = \"KANCIL_ONLY_IN_TEST\"\n")
	write("cmd/b/b.go", "package b\nvar _ = \"KANCIL_BETA\"\nvar p = \"KANCIL_PLUGIN_\"\n")
	for _, d := range docPages {
		write(d, "`KANCIL_ALPHA` `KANCIL_GONE` KANCIL_PLUGIN_<NAME>_<KEY>")
	}
	code := fromCode(root)
	if _, ok := code["KANCIL_ALPHA"]; !ok {
		t.Fatal("KANCIL_ALPHA tidak ditemukan")
	}
	for _, v := range []string{"KANCIL_COMMENT_ONLY", "KANCIL_ONLY_IN_TEST", "KANCIL_PLUGIN_"} {
		if _, ok := code[v]; ok {
			t.Fatalf("%s seharusnya diabaikan", v)
		}
	}
	problems, _, err := check(root)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(problems, "\n")
	// Variabel plugin bawaan dari manifest juga wajib ada, jadi dokumen palsu ini pasti tidak lengkap.
	for _, want := range []string{"KANCIL_BETA", "KANCIL_GONE", "KANCIL_PLUGIN_MIDTRANS_SERVER_KEY"} {
		if !strings.Contains(all, want) {
			t.Errorf("laporan tidak menyebut %s:\n%s", want, all)
		}
	}
}
