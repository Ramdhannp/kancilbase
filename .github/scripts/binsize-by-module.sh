#!/usr/bin/env bash
# Mengelompokkan ukuran simbol binary Go per modul/paket (perkiraan; hanya simbol, tanpa
# pclntab dan header), untuk mencari penyumbang ukuran terbesar.
#
# Pemakaian:
#   .github/scripts/binsize-by-module.sh            # bangun linux/amd64 tanpa -s -w lalu ukur
#   .github/scripts/binsize-by-module.sh <binary>   # ukur binary yang sudah ada (harus tidak di-strip)
#
# Keluaran: tabel markdown (modul, MB) terurut dari yang terbesar, 20 baris teratas.
set -euo pipefail

bin="${1:-}"
if [ -z "$bin" ]; then
  bin="$(mktemp -d)/kancil-sym"
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$bin" ./cmd/kancil
fi

go tool nm -size "$bin" | awk '
  # kolom: alamat ukuran jenis nama
  NF >= 4 && $2 ~ /^[0-9]+$/ {
    size = $2; name = $4
    n = split(name, p, "/")
    if (name ~ /^github\.com\/Ramdhannp\/kancilbase/)            mod = "kancilbase"
    else if (name ~ /^(github\.com|gopkg\.in)\//)                { sub(/\..*/, "", p[3]); mod = p[1] "/" p[2] "/" p[3] }
    else if (name ~ /^golang\.org\/x\//)                        { sub(/\..*/, "", p[3]); mod = p[1] "/" p[2] "/" p[3] }
    else if (name ~ /^go\.yaml\.in\//)                          mod = "go.yaml.in/yaml"
    else if (name ~ /^vendor\/golang\.org\/x\//)               mod = "std (vendor/x)"
    else if (name ~ /^main\./)                                   mod = "kancilbase"
    else                                                        mod = "std"
    sum[mod] += size
  }
  END { for (m in sum) printf "%d\t%s\n", sum[m], m }
' | sort -rn | head -20 | awk -F'\t' 'BEGIN { print "| Modul | MB (simbol) |"; print "| --- | ---: |" } { printf "| `%s` | %.2f |\n", $2, $1 / 1000000 }'
