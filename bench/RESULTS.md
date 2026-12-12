# Hasil benchmark KancilBase

Angka di sini diukur dengan skrip di [`bench/`](README.md) (`make -C bench all`), dari binary rilis
(`scripts/build.sh`, UI tertanam) yang berjalan sebagai proses sungguhan di mode `production` melawan Postgres
sungguhan. Tidak ada angka yang diisi tangan; data mentah ada di `bench/results/`. Cara metrik diukur dan batasan
metodologinya ada di [`README.md`](README.md).

## Cara menjalankan ulang

```bash
createdb kbbench    # database KOSONG khusus benchmark; isinya dihapus saat dijalankan
make -C bench all BENCH_DATABASE_URL='postgres://user:pass@localhost:5432/kbbench?sslmode=disable'
```

Atau jalankan workflow **Benchmark** (Actions → Benchmark → Run workflow); hasilnya menjadi artefak `bench-results`
dan ringkasan di halaman run. Tempel angka yang dipercaya ke bagian di bawah lewat PR, lengkap dengan lingkungannya.

## Ringkasan terhadap ambang (Definition of Done plan 3 §5)

| Metrik | Hasil run 2026-12-12 | Ambang | Status |
|---|---|---|---|
| Ukuran binary linux/amd64 (UI tertanam) | 26,27 MB | < 30 MB | lulus |
| Startup sampai `/api/health` 200 | 20 ms (warm, p95 27 ms); 68 ms (database kosong) | < 1 detik | lulus |
| RAM idle (RSS, 5 menit setelah start, 1.000 record) | 24,7 MB | < 50 MB | lulus |

Semua metrik yang punya ambang lulus; tidak ada issue tindak lanjut yang perlu dibuat dari run ini. Latency list,
throughput baca, dan unggah 5 MB tidak punya ambang numerik di repo (PRD 1.3 tidak ikut di-commit), jadi dilaporkan
sebagai angka dasar untuk membandingkan regresi, tanpa status lulus/gagal. Ukuran UI (≤ 1,5 MB gzip) dijaga job
`ui` (`npm run check:size`), bukan benchmark ini. Regresi ukuran binary dijaga job `size-gate`.

## Run 2026-12-12 (commit `fcf36d6`)

Dijalankan di lingkungan sesi pengembangan (container cloud), bukan runner CI, dengan penggerak beban dan Postgres di mesin
yang sama.

| | |
|---|---|
| Commit | `fcf36d6` |
| Versi binary | `kancil dev` |
| Go | go1.25.0 |
| Postgres | 16.15 (Ubuntu 16.15-0ubuntu0.24.04.1) |
| CPU | Intel(R) Xeon(R) Processor @ 2.30GHz (4 core) |
| RAM mesin | 16087 MB |
| OS | linux/amd64, kernel Linux 6.18.44-fc-v1607 |
| Waktu | 2026-12-12T01:40:30Z |

### Metrik dengan ambang

| Metrik | Hasil | Ambang | Status |
|---|---|---|---|
| Ukuran binary (linux/amd64, UI tertanam) | 26.27 MB (27541688 byte) | < 30 MB | lulus |
| Startup sampai `/api/health` 200 (warm, median 10 start) | 20 ms (p95 27, maks 27) | < 1000 ms | lulus |
| Startup pertama, database kosong (migrasi sistem ikut jalan) | 68 ms | < 1000 ms | lulus |
| RAM idle (RSS, 1000 record seed, 300 detik setelah start) | 24.7 MB (RSS setelah start 22.1 MB, puncak/VmHWM 25.7 MB, PSS 24.7 MB, heap Go 4.8 MB) | < 50 MB | lulus |

### Latency list (1 koneksi, berurutan; collection `bench_items`)

| Skenario | p50 | p95 | p99 | maks | ukuran respons | error |
|---|---|---|---|---|---|---|
| list perPage=30 (bawaan) | 1.15 ms | 1.40 ms | 1.52 ms | 1.68 ms | 12.2 KB | 0/200 |
| list perPage=100 | 1.39 ms | 1.86 ms | 2.26 ms | 2.78 ms | 40.6 KB | 0/200 |
| list perPage=500 (maks) | 2.85 ms | 3.97 ms | 4.31 ms | 6.42 ms | 202.8 KB | 0/200 |
| list 1.000 record (2 halaman × perPage=500) | 5.89 ms | 6.96 ms | 7.15 ms | 7.56 ms | 405.4 KB | 0/200 |
| list 1.000 record, skipTotal=1 | 5.22 ms | 6.49 ms | 7.11 ms | 10.51 ms | 405.4 KB | 0/200 |

### Throughput endpoint baca (32 koneksi bersamaan)

| Endpoint | req/detik | p50 | p95 | p99 | request | error | RSS sesudah |
|---|---|---|---|---|---|---|---|
| GET /api/health | 28103 | 1.05 ms | 2.10 ms | 2.89 ms | 422077 | 0 | 32.4 MB |
| GET record tunggal (view) | 20895 | 1.40 ms | 2.69 ms | 3.75 ms | 313783 | 0 | 34.1 MB |
| GET list perPage=30 | 2766 | 11.48 ms | 13.96 ms | 15.33 ms | 41516 | 0 | 34.8 MB |

### Unggah berkas 5 MB berulang (20 unggahan berurutan, driver lokal)

| | |
|---|---|
| Berhasil / gagal | 20 / 0 (terpasang ke record: 20) |
| Latency unggah p50 / p95 | 14 ms / 19 ms |
| Throughput | 167.4 MB/detik |
| Heap Go in-use sebelum / puncak / sesudah | 8.7 / 10.2 / 8.7 MB (lonjakan 1.5 MB) |
| RSS sebelum / puncak / sesudah | 34.8 / 34.9 / 33.8 MB (lonjakan 0.1 MB) |


### Catatan membaca angka

- RAM idle 24,7 MB adalah RSS proses `kancil serve` saja (tanpa Postgres). Setelah beban baca dan unggah, RSS naik ke
  ±34 MB dan tidak turun penuh (Go mengembalikan memori ke OS secara bertahap); itu angka "setelah dipakai", bukan idle.
- Unggahan 5 MB mengalir ke disk (driver lokal) tanpa membuffer berkas: lonjakan heap 1,5 MB untuk berkas 5 MB.
  Pengambilan sampel tiap 20 ms bisa melewatkan puncak yang lebih singkat.
- Throughput `list perPage=30` (±2.800 req/detik) jauh di bawah view satu record karena tiap respons 12 KB JSON dan
  penggerak beban berbagi 4 core dengan server dan Postgres. Anggap angka throughput sebagai batas bawah mesin ini.
- Latency unggah (14 ms untuk 5 MB) memakai loopback dan disk lokal; unggahan lewat jaringan atau driver S3 akan lebih lambat.

## Realtime (P3-D2)

Belum diukur; diisi oleh P3-D2 (#175).

## Multi-instance (P3-D3)

Belum diukur; diisi oleh P3-D3 (#176).
