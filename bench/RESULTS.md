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
| Ukuran binary linux/amd64 (UI tertanam) | 27,54 MB | < 30 MB | lulus |
| Startup sampai `/api/health` 200 | 24 ms (warm, p95 27 ms); 90 ms (database kosong) | < 1 detik | lulus |
| RAM idle (RSS, 5 menit setelah start, 1.000 record) | 25,6 MB | < 50 MB | lulus |

Semua metrik yang punya ambang lulus; tidak ada issue tindak lanjut yang perlu dibuat dari run ini. Latency list,
throughput baca, dan unggah 5 MB tidak punya ambang numerik di repo (PRD 1.3 tidak ikut di-commit), jadi dilaporkan
sebagai angka dasar untuk membandingkan regresi, tanpa status lulus/gagal. Ukuran UI (≤ 1,5 MB gzip) dijaga job
`ui` (`npm run check:size`), bukan benchmark ini. Regresi ukuran binary dijaga job `size-gate`.

## Run 2026-12-12 (commit `9994e7f` + perubahan satuan MB yang kemudian di-commit sebagai `43629f3`)

Dijalankan di lingkungan sesi pengembangan (container cloud), bukan runner CI, dengan penggerak beban dan Postgres di mesin
yang sama. Satuan MB di seluruh dokumen ini DESIMAL (1 MB = 1.000.000 byte), sama dengan gerbang ukuran di CI.

| | |
|---|---|
| Commit | `9994e7f+dirty` |
| Versi binary | `kancil dev` |
| Go | go1.25.0 |
| Postgres | 16.15 (Ubuntu 16.15-0ubuntu0.24.04.1) |
| CPU | Intel(R) Xeon(R) Processor @ 2.30GHz (4 core) |
| RAM mesin | 16087 MB |
| OS | linux/amd64, kernel Linux 6.18.44-fc-v1607 |
| Waktu | 2026-12-12T01:51:00Z |

### Metrik dengan ambang

| Metrik | Hasil | Ambang | Status |
|---|---|---|---|
| Ukuran binary (linux/amd64, UI tertanam) | 27.54 MB (27541688 byte) | < 30 MB | lulus |
| Startup sampai `/api/health` 200 (warm, median 10 start) | 24 ms (p95 27, maks 27) | < 1000 ms | lulus |
| Startup pertama, database kosong (migrasi sistem ikut jalan) | 90 ms | < 1000 ms | lulus |
| RAM idle (RSS, 1000 record seed, 300 detik setelah start) | 25.6 MB (RSS setelah start 23.2 MB, puncak/VmHWM 26.4 MB, PSS 25.5 MB, heap Go 4.9 MB) | < 50 MB | lulus |

### Latency list (1 koneksi, berurutan; collection `bench_items`)

| Skenario | p50 | p95 | p99 | maks | ukuran respons | error |
|---|---|---|---|---|---|---|
| list perPage=30 (bawaan) | 0.99 ms | 1.18 ms | 1.40 ms | 1.65 ms | 12.2 KB | 0/200 |
| list perPage=100 | 1.20 ms | 1.60 ms | 1.93 ms | 2.45 ms | 40.6 KB | 0/200 |
| list perPage=500 (maks) | 2.44 ms | 3.32 ms | 3.76 ms | 5.63 ms | 202.8 KB | 0/200 |
| list 1.000 record (2 halaman × perPage=500) | 5.35 ms | 6.11 ms | 6.86 ms | 7.73 ms | 405.4 KB | 0/200 |
| list 1.000 record, skipTotal=1 | 5.09 ms | 5.82 ms | 6.19 ms | 6.52 ms | 405.4 KB | 0/200 |

### Throughput endpoint baca (32 koneksi bersamaan)

| Endpoint | req/detik | p50 | p95 | p99 | request | error | RSS sesudah |
|---|---|---|---|---|---|---|---|
| GET /api/health | 29851 | 0.99 ms | 2.00 ms | 2.81 ms | 448214 | 0 | 33.3 MB |
| GET record tunggal (view) | 17705 | 1.66 ms | 3.18 ms | 4.30 ms | 265819 | 0 | 35.4 MB |
| GET list perPage=30 | 2739 | 11.59 ms | 13.86 ms | 15.49 ms | 41116 | 0 | 36.7 MB |

### Unggah berkas 5 MB berulang (20 unggahan berurutan, driver lokal)

| | |
|---|---|
| Berhasil / gagal | 20 / 0 (terpasang ke record: 20) |
| Latency unggah p50 / p95 | 13 ms / 16 ms |
| Throughput | 182.5 MB/detik |
| Heap Go in-use sebelum / puncak / sesudah | 8.7 / 10.9 / 8.6 MB (lonjakan 2.2 MB) |
| RSS sebelum / puncak / sesudah | 36.7 / 36.8 / 35.8 MB (lonjakan 0.1 MB) |

### Catatan membaca angka

- RAM idle 25,6 MB adalah RSS proses `kancil serve` saja (tanpa Postgres). Setelah beban baca dan unggah, RSS naik ke
  ±36 MB dan tidak turun penuh (Go mengembalikan memori ke OS secara bertahap); itu angka "setelah dipakai", bukan idle.
- Unggahan 5 MB mengalir ke disk (driver lokal) tanpa membuffer berkas: lonjakan heap 2,2 MB untuk berkas 5 MB.
  Pengambilan sampel tiap 20 ms bisa melewatkan puncak yang lebih singkat.
- Throughput `list perPage=30` (±2.700 req/detik) jauh di bawah view satu record karena tiap respons 12 KB JSON dan
  penggerak beban berbagi 4 core dengan server dan Postgres. Anggap angka throughput sebagai batas bawah mesin ini.
- Latency unggah (13 ms untuk 5 MB) memakai loopback dan disk lokal; unggahan lewat jaringan atau driver S3 akan lebih lambat.

## Realtime (P3-D2)

Belum diukur; diisi oleh P3-D2 (#175).

## Multi-instance (P3-D3)

Skenario: [`docs/multi-instance.md`](../docs/multi-instance.md); kode: `deploy/multi/` (compose: Postgres + server S3 (adobe/s3mock) + 2 instance +
nginx; driver Go `deploy/multi/e2e`). Dijalankan di CI oleh workflow **Multi-instance** (nightly, manual, dan PR yang
menyentuh `deploy/multi/**`).

### Hasil CI (2026-12-12, run hijau pertama, job `2 instance + nginx + Postgres + S3`)

Stack: nginx 1.27 round-robin → 2 instance KancilBase (production, `KANCIL_TRUSTED_PROXIES`) → Postgres 16 dan server S3
(`adobe/s3mock`; image MinIO sudah tidak tersedia di Docker Hub maupun quay.io, lihat Deviations di PR P3-D3). `migrate up`
bersamaan dari dua container: keduanya exit 0, `multi_probe` tercatat 1 kali, dijalankan oleh tepat 1 proses.

| Skenario | Hasil | Waktu | Catatan |
|---|---|---|---|
| Load balancer membagi trafik ke dua instance | lulus | 0.0 s | 20 request terbagi ke 2 upstream (10 / 10) |
| Login di A, refresh di B, logout di B mencabut sesi di A | lulus | 0.1 s | login A → refresh B (token berotasi) → pakai di A → logout B → A menolak (401) |
| Rule, 404 dan 403 konsisten di A, B, dan LB | lulus | 0.0 s | 8 kasus identik di A, B, LB (status: 200,401,200,404,404,404,401,403) |
| Realtime: tulis di A diterima subscriber di B (dan sebaliknya) | lulus | 0.0 s | A→B 3 ms; B→A 3 ms |
| Berkas: unggah di A diambil di B | lulus | 0.9 s | s3 lalu postgres: 300 KB A→B, sha256 sama |
| OAuth2: state dibuat di A, callback di B, kode ditukar di A | lulus | 0.1 s | state tidak bisa dipakai ulang |
| Rate limit login per instance | lulus | 0.2 s | A membatasi (429) pada percobaan ke-6; B tetap melayani |
| Cron hooks: tiap jadwal tepat sekali | lulus | 48.0 s | 2 jadwal berurutan, masing-masing tepat 1 eksekusi; dieksekusi oleh 2 instance berbeda |

### Run lokal tanpa Docker (2026-12-12)

`deploy/multi/local.sh`: dua proses `kancil serve` (A, B; production) berbagi satu Postgres 16.15 dan folder proyek yang
sama, 4 core. Tanpa nginx dan server S3: skenario load balancer dan S3 dilewati; sisanya identik dengan CI. `migrate up`
bersamaan dari dua proses: keduanya exit 0, `multi_probe` tercatat 1 kali, dijalankan oleh tepat 1 proses (proses lain
melaporkan "Tidak ada migrasi baru").

| Skenario | Hasil | Waktu | Catatan |
|---|---|---|---|
| Load balancer membagi trafik ke dua instance | dilewati | 0.0 s | dilewati (-skip) |
| Login di A, refresh di B, logout di B mencabut sesi di A | lulus | 0.0 s | login A → refresh B (token berotasi) → pakai di A → logout B → A menolak (401) |
| Rule, 404 dan 403 konsisten di A, B, dan LB | lulus | 0.0 s | 8 kasus identik di A, B, LB (status: 200,401,200,404,404,404,401,403) |
| Realtime: tulis di A diterima subscriber di B (dan sebaliknya) | lulus | 0.0 s | A→B 2 ms; B→A 2 ms |
| Berkas: unggah di A diambil di B (driver postgres, dan s3 bila diaktifkan) | lulus | 0.0 s | postgres: 300 KB A→B sha256 sama (69e26c43…); s3 dilewati (-s3 tidak diisi) |
| OAuth2: state dibuat di A, callback di B, kode ditukar di A | lulus | 0.0 s | state dibuat di A, callback di B, kode ditukar di A; state tidak bisa dipakai ulang |
| Rate limit login per instance (terdokumentasi, bukan global) | lulus | 0.2 s | A membatasi (429) pada percobaan ke-6; B tetap melayani (status 400): batas dihitung per instance |
| Cron hooks: tiap jadwal dijalankan tepat sekali di dua instance | lulus | 108.1 s | 2 jadwal berurutan, masing-masing tepat 1 eksekusi; dieksekusi oleh 1 instance berbeda |

Catatan: cron dijalankan tiap menit; skenario menunggu dua jadwal berbeda (±108 detik) dan memeriksa tabel penanda
`mi_ticks`: tiap jadwal tepat satu baris. Rate limit login terbukti per instance (A membalas 429 setelah 5 percobaan
gagal; B tetap melayani identitas yang sama), didokumentasikan di `docs/multi-instance.md`.
