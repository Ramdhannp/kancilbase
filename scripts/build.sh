#!/usr/bin/env bash
# Membangun binary kancil untuk rilis dengan flag penghemat ukuran. Satu-satunya tempat flag ini
# didefinisikan: CI (build.yml), Dockerfile, dan pipeline rilis memakai skrip ini, sehingga yang
# diukur gerbang ukuran sama dengan yang dirilis. `go build ./cmd/kancil` biasa tetap berjalan,
# hanya saja binary-nya ±2,5 MB lebih besar.
#
# Variabel (semua opsional):
#   OUT          path binary hasil (bawaan: ./kancil)
#   VERSION      versi yang ditanam lewat -ldflags (bawaan: tidak ditanam, binary melapor "dev")
#   COMMIT/DATE  hash commit dan waktu build (RFC 3339 UTC) yang ditanam bersama VERSION; bila kosong
#                `kancil version` memakai info VCS bawaan Go (lihat internal/cli/version.go)
#   GOOS/GOARCH  platform target (bawaan: platform mesin ini)
#   MINIMAL=1    build minimal tanpa esbuild (-tags noesbuild): file .ts di kb_hooks/ ditolak
#
# Yang dilakukan (diukur di docs/binary-size.md):
#   - CGO_ENABLED=0, -trimpath, -ldflags "-s -w"
#   - -gcflags=<paket>=-l (tanpa inlining) HANYA untuk dependensi di jalur dingin: esbuild (hanya
#     jalan saat memuat hook .ts), x/text, minio-go, dan lainnya. goja (VM hook), pgx (driver
#     database di setiap request) dan kode kita sendiri tetap di-inline penuh karena jalur panas.
#   - -tags nethttpomithttp2: tanpa HTTP/2 di net/http. Server kancil melayani HTTP/1.1 dan klien
#     keluar (S3, penyedia pembayaran, OTP) otomatis memakai HTTP/1.1.
set -euo pipefail

cd "$(dirname "$0")/.."

out="${OUT:-kancil}"
tags="nethttpomithttp2"
if [ "${MINIMAL:-}" = "1" ]; then
  tags="$tags,noesbuild"
fi

ldflags="-s -w"
if [ -n "${VERSION:-}" ]; then
  ldflags="$ldflags -X github.com/Ramdhannp/kancilbase/internal/cli.Version=${VERSION}"
fi
if [ -n "${COMMIT:-}" ]; then
  ldflags="$ldflags -X github.com/Ramdhannp/kancilbase/internal/cli.Commit=${COMMIT}"
fi
if [ -n "${DATE:-}" ]; then
  ldflags="$ldflags -X github.com/Ramdhannp/kancilbase/internal/cli.Date=${DATE}"
fi

# Dependensi jalur dingin atau terikat I/O. pgx/puddle SENGAJA tidak ada di sini: jalur panas,
# dan -l hanya menghemat ±0,14 MB (review #200).
cold=(
  github.com/evanw/esbuild
  golang.org/x/text
  github.com/minio
  github.com/klauspost
  github.com/gabriel-vasile
  github.com/fergusstrange
  github.com/lib/pq
  github.com/xi2
  go.yaml.in
  github.com/tinylib
  github.com/philhofer
  github.com/dustin
  github.com/rs
)
gcflags=()
for p in "${cold[@]}"; do
  gcflags+=("-gcflags=${p}/...=-l")
done

CGO_ENABLED=0 go build -trimpath -tags "$tags" -ldflags "$ldflags" "${gcflags[@]}" -o "$out" ./cmd/kancil
