# Benchmark pembanding: KancilBase vs PocketBase vs Supabase

Skrip yang bisa dijalankan ulang oleh siapa pun. Hasil dan interpretasinya (termasuk keterbatasan) ada di
[`../COMPARE.md`](../COMPARE.md); data mentah satu berkas JSON per run ada di [`results/`](results/).

## Yang diukur (skenario sama untuk semua produk)

Penggerak beban Go [`bench/cmd/comparebench`](../cmd/comparebench) memukul URL tiap produk; ia tidak menjalankan server.
Data: satu collection/tabel `items` (`title`, `body`, `n`, `published`) berisi 1.000 record, satu akun uji, dan
aturan "hanya pengguna yang login boleh list/create" di semua produk.

| Skenario | Cara ukur |
|---|---|
| **list** | `GET` 30 record, terotentikasi. 300 permintaan berurutan (1 koneksi) lalu 32 koneksi bersamaan selama 10 dtk. |
| **create** | `POST` 1 record (4 field), terotentikasi, respons memuat record. Urutan dan beban seperti list. |
| **auth** | Login email + password: 100 berurutan, lalu 4 koneksi selama 10 dtk (hash password sengaja mahal, jadi beban kecil). |
| **realtime ringan** | 50 pelanggan SSE pada `items`; 100 record ditulis 20/dtk; latensi = waktu terima − waktu kirim (cap waktu di judul record, satu mesin satu jam); event yang tak tiba dalam 5 dtk dihitung hilang. |
| **memori** | RSS dan PSS proses server (dan Postgres) sebelum dan sesudah semua skenario, dari `/proc`. |

Persentil nearest-rank. Setiap run: database/folder data baru, seed ulang, pemanasan sebelum tiap skenario. Angka di
`COMPARE.md` adalah median dari 3 run; throughput ditampilkan dengan rentang min–maks.

## Menjalankan

Prasyarat: Go 1.27+ (toolchain yang lebih baru diunduh otomatis untuk modul PocketBase), Node 22 (membangun UI yang
tertanam di binary kancil), `psql`, `curl`, dan sebuah Postgres yang **boleh dipakai skrip** (skrip menjalankan
`DROP DATABASE cmp_kancil` + `CREATE DATABASE`).

```bash
# KancilBase + PocketBase (tanpa Docker)
(cd ui && npm ci && npm run build:embed)
PG_ADMIN_URL='postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable' \
  OUT=bench/compare/results bench/compare/run.sh kancilbase pocketbase

# Supabase (butuh Docker). Nyalakan SETELAH dua produk di atas selesai dan matikan Postgres lain yang berjalan,
# supaya CPU dan hitungan memori proses tidak tercampur.
docker compose --env-file bench/compare/versions.env -f bench/compare/docker/supabase/compose.yml up -d --wait
bench/compare/run.sh supabase
docker compose -f bench/compare/docker/supabase/compose.yml down -v
```

Hasil: `OUT/<produk>-<run>.json` dan `OUT/tables.md` (tabel Markdown dari semua berkas di `OUT`). Variabel lain (`RUNS`,
`KANCIL_BIN`, `PB_BIN`, `EXTRA` untuk percobaan cepat) dijelaskan di kepala `run.sh`. Percobaan cepat
(`EXTRA='-dur 2s -seq 30'`) JANGAN dicatat sebagai hasil. Di GitHub: workflow **Benchmark pembanding**
menjalankan ketiga produk berurutan di runner dan mengunggah hasilnya sebagai artefak: manual (`workflow_dispatch`, 3 run) dan pada PR yang menyentuh skrip ini (1 run, hanya untuk membuktikan skrip jalan).

Versi yang dibandingkan dikunci di [`versions.env`](versions.env). PocketBase dibangun dari sumber
([`pocketbase/`](pocketbase), modul Go terpisah dengan versi dikunci di `go.mod`/`go.sum`, flag `-X Version` seperti
rilis resmi). Mode Docker PocketBase ([`docker/pocketbase`](docker/pocketbase)) memakai binary rilis resmi dengan versi sama.

## Apa yang ada di sini

| Berkas | Isi |
|---|---|
| `run.sh` | Orkestrasi: menyalakan tiap produk, memanggil `comparebench`, mematikan, merender tabel. KancilBase: skema dibuat di mode `dev`, lalu server dijalankan ulang di mode `production` untuk pengukuran (sama dengan `bench/cmd/kancilbench`). |
| `versions.env` | Versi persis PocketBase dan image Supabase. |
| `pocketbase/` | `main.go` + `go.mod` untuk membangun PocketBase dari sumber. |
| `docker/pocketbase/` | Dockerfile + compose PocketBase (binary rilis resmi). |
| `docker/supabase/` | Compose Supabase minimal: db + GoTrue + PostgREST, konfigurasi disalin dari compose resmi. |
| `results/` | Data mentah 3 run lokal (KancilBase, PocketBase) yang dilaporkan di `COMPARE.md`. |
| `results-actions/` | Data mentah 1 run di runner GitHub Actions (ketiga produk). |
