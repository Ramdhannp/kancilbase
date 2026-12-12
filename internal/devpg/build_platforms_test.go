package devpg

import (
	"bufio"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// platformsFile dibaca CI (.github/workflows/build.yml) untuk matriks build binary.
const platformsFile = "../../.github/build-platforms.txt"

// Daftar platform build di CI harus persis sama dengan platform yang didukung kancil dev:
// binary yang dirilis harus ada untuk setiap platform yang bisa menjalankan Postgres lokal,
// dan tidak ada platform build yang tidak didukung.
func TestBuildPlatformsMatchDevpg(t *testing.T) {
	f, err := os.Open(filepath.FromSlash(platformsFile))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	var got []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		got = append(got, line)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)

	if want := Platforms(); !slices.Equal(got, want) {
		t.Fatalf("platform build di %s berbeda dari devpg.Platforms()\n  CI    : %v\n  devpg : %v\nSamakan keduanya.", platformsFile, got, want)
	}
}
