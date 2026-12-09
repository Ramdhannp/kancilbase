# Ukuran binary

Batas: binary rilis linux/amd64 (admin UI tertanam, tanpa CGO) harus **< 30 MB desimal**
(30.000.000 byte); target kerja P3-A5 adalah **≤ 27.000.000 byte** agar Fase B dan seterusnya
punya ruang ≥ 10%. Gerbangnya ada di job `Gerbang ukuran binary` (`build.yml`,
`.github/scripts/size-gate.sh`) dan memblokir PR bila batas terlampaui atau ukuran naik > 10%
dari branch dasar.

## Cara membangun binary rilis

```bash
(cd ui && npm ci && npm run build:embed)   # UI di-gzip ke internal/webui/dist
scripts/build.sh                           # -> ./kancil
OUT=/tmp/kancil VERSION=v0.5.0 scripts/build.sh
MINIMAL=1 scripts/build.sh                 # tanpa esbuild (lihat di bawah)
GOOS=windows GOARCH=amd64 OUT=kancil.exe scripts/build.sh
```

`scripts/build.sh` satu-satunya tempat flag rilis didefinisikan. CI, `Dockerfile`, dan pipeline
rilis memakainya, jadi yang diukur gerbang = yang dirilis. `go build ./cmd/kancil` biasa tetap
jalan, hanya ±2,5 MB lebih besar.

## Apa yang dilakukan

| Langkah | Efek (linux/amd64) | Catatan |
| --- | --- | --- |
| Admin UI tertanam sebagai `.gz` (`ui/scripts/embed.mjs`, `internal/webui`) | ±0,7 MB | Disajikan dengan `Content-Encoding: gzip`, `Vary: Accept-Encoding`, ETag per varian; klien tanpa `Accept-Encoding: gzip` menerima hasil dekompresi. |
| `-gcflags=<paket>/...=-l` untuk dependensi jalur dingin (esbuild, x/text, minio-go, dll.) | ±1,2 MB | Hanya dependensi yang jalan sekali atau terikat I/O. goja (VM hook), pgx (driver database, dipakai setiap request) dan kode kita tetap di-inline penuh: tanpa inlining goja melambat 15–20% pada benchmark; pgx hanya akan menghemat ±0,14 MB (diukur di review #200), tidak sepadan dengan risiko memperlambat driver. |
| `-tags nethttpomithttp2` | ±0,5 MB | `net/http` tanpa HTTP/2. Server melayani HTTP/1.1; klien keluar (S3, penyedia pembayaran, OTP) otomatis HTTP/1.1. |
| `-trimpath -ldflags "-s -w"`, `CGO_ENABLED=0` | (sudah ada) | |

Ukuran terukur di mesin pengembangan (Go 1.25):

| Build | Sebelum | Sesudah |
| --- | ---: | ---: |
| linux/amd64 (bawaan, UI tertanam) | 29.565.112 | 27.070.648 |
| linux/amd64 `MINIMAL=1` (`noesbuild`) | - | 23.838.904 |
| windows/amd64 (bawaan) | ±30,4 MB | ±27,9 MB (perkiraan; angka pasti di gerbang CI) |

Angka di CI (`$GITHUB_STEP_SUMMARY` job `Gerbang ukuran binary`) bisa berbeda beberapa puluh KB
karena toolchain runner; angka CI-lah yang dipakai gerbang.

**Target 27.000.000 byte sedikit terlampaui** (±27,1 MB, sisa ±9,6% di bawah batas keras 30 MB):
keputusan maintainer pada review #200 adalah tidak memakai `-l` pada pgx demi kecepatan driver.
Target 27 MB adalah alat untuk memberi ruang tumbuh, bukan batas keras; yang memblokir PR tetap
30 MB dan kenaikan > 10%.

## Penyumbang terbesar

`.github/scripts/binsize-by-module.sh` mengelompokkan `go tool nm -size` per modul (perkiraan;
simbol kode saja, tanpa pclntab):

```bash
.github/scripts/binsize-by-module.sh            # bangun lalu ukur
.github/scripts/binsize-by-module.sh ./kancil-sym   # binary yang TIDAK di-strip
```

Per modul (build tanpa flag penghemat): `std` 5,08 MB, esbuild 2,40, goja 1,80,
`golang.org/x/text` 1,63, pgx 1,39, kode kancilbase 1,13, minio-go 0,59.

`x/text` (±1,6 MB) tidak bisa dihindari: ia ditarik goja (`unicode/norm`, `cases`) dan pgx
(`secure/precis`). Hanya API transform esbuild yang terhubung (bukan bundler/plugin).

## Build minimal tanpa TypeScript (`-tags noesbuild`)

Mitigasi PRD 2.4. Esbuild ±4 MB di binary; build minimal membuangnya. Akibatnya file `.ts` di
`kb_hooks/` ditolak dengan pesan `ErrTypeScriptUnavailable` (kompilasi TypeScript tidak
disertakan pada build ini; tulis hook sebagai `.js`), sedangkan hook `.js` tetap berjalan.
Build rilis bawaan tetap mendukung TypeScript. `kancil version` pada build minimal melaporkan
versi esbuild sebagai "tidak disertakan".

Pengerjaan kode: `internal/hooks/transpile_esbuild.go` (`!noesbuild`) dan
`internal/hooks/transpile_noesbuild.go` (`noesbuild`) menyediakan fungsi yang sama; tesnya
`transpile_test.go` dan `transpile_noesbuild_test.go`.

## Bila ukuran naik lagi

1. Jalankan `binsize-by-module.sh` sebelum dan sesudah perubahan, sertakan tabelnya di PR.
2. Dependensi baru yang hanya dipakai di jalur dingin: tambahkan ke daftar `cold` di
   `scripts/build.sh`.
3. Jangan menambah `-l` pada paket jalur panas tanpa benchmark.
