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

## Ringkasan untuk rilis v0.5.0

Rangkuman angka yang **sudah ada** di dokumen ini dan di CI; tidak ada angka baru yang diukur untuk bagian ini.
Rincian, lingkungan, dan data mentah ada di bagian masing-masing di bawah.

| Metrik | Hasil | Ambang | Sumber |
|---|---|---|---|
| Ukuran binary linux/amd64 (UI tertanam) | 27,54 MB (Go 1.25.0, run D1); 28,20 MB (Go 1.27, gate rilis di CI) | < 30 MB | Fase D (P3-D1) dan gate rilis (P3-D4) |
| Startup sampai `/api/health` 200 | 24 ms warm / 90 ms database kosong (run D1); 48 ms warm / 125 ms database kosong (gate CI) | < 1 detik | idem |
| RAM idle (RSS) | 25,6 MB (5 menit idle, 1.000 record; run D1); 23,84 MB (60 detik idle, database hampir kosong; gate CI) | < 50 MB | idem |
| Admin UI gzip | 0,24 MB (232 KB JS + 9,5 KB CSS + HTML) | ≤ 1,5 MB | gate rilis (P3-D4) |
| Realtime: RSS dengan 1.000 koneksi SSE @ 50 event/detik | 101,7 MB, 0 event hilang / duplikat | < 150 MB | Fase D (P3-D2) |
| Realtime: overhead outbox pada throughput write | 22,5% | ≤ 10% | **tidak lulus**, issue #247 (bukan penghalang rilis) |
| Multi-instance (2 instance + nginx + Postgres + S3) | 8 skenario lulus di CI | semua lulus | Fase D (P3-D3) |

Catatan:

- Angka "run D1" dan realtime diukur dengan Go 1.25.0 pada commit sebelum perpindahan ke Go 1.27 (#268). Angka "gate CI"
  datang dari job `Release gate` yang dijalankan workflow `Release gate (uji perubahan gate)` pada commit `1b46cfa`
  (cabang `chore/p3-go-1.27`, Go 1.27, run 48972304437), memakai jeda idle 60 detik dan database hampir kosong; itu
  bukan benchmark penuh. Selisih ukuran binary ±0,66 MB antara dua sumber itu tidak dipisahkan antara toolchain
  dan kode yang bertambah; keduanya di bawah batas 30 MB.
- Angka gate untuk commit rilis sebenarnya muncul di check `Release gate` pada PR `develop` → `main` dan pada tag
  `v0.5.0`; angka di tabel ini tidak diganti sebelum angka itu ada.
- Workflow **Benchmark** (`bench.yml`) dan **Realtime** (`bench-realtime.yml`) memakai `workflow_dispatch`, sehingga baru
  bisa dijalankan dari Actions setelah berkas workflow ada di `main`, yaitu setelah PR rilis di-merge. Setelah rilis,
  jalankan keduanya dari `main` dengan Go 1.27, lalu perbarui bagian di bawah lewat PR.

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

Skenario dan cara menjalankan ulang: [`realtime/README.md`](realtime/README.md) (`make -C bench realtime`). Server: binary
`scripts/build.sh` **tanpa UI tertanam** (tidak memengaruhi realtime), mode production, batas koneksi anonim dinaikkan ke 5.000.
Data mentah: `results/2026-12-12-realtime-a9b3d8d.json`. Penggerak beban (1.000 klien SSE yang menguraikan JSON), server, dan
Postgres berbagi 4 core yang sama, jadi latency dan CPU adalah batas atas.

### Ringkasan terhadap target

| Metrik | Hasil | Target | Status |
|---|---|---|---|
| RSS server dengan 1.000 koneksi SSE @ 50 event/detik (puncak, 5 menit) | 101,7 MB | < 150 MB | lulus |
| Event hilang / duplikat (1.000 klien × 15.000 event) | 0 / 0 | 0 / 0 | lulus |
| Overhead outbox pada throughput write | **22,5%** | ≤ 10% | **GAGAL** → issue #247 |

Overhead outbox melewati ambang 10%, jadi sesuai risiko di PRD keputusan "outbox hanya untuk `delete`" harus dipertimbangkan.
Penerapannya mengubah semantik replay `Last-Event-ID`, sehingga tidak dikerjakan di PR pengukuran ini; keputusan dan
alternatif ada di issue #247. Latency event tidak punya target numerik di repo; dilaporkan sebagai angka dasar.

| | |
|---|---|
| Commit | `a9b3d8d+dirty` |
| Go | go1.25.0 |
| Postgres | 16.15 (Ubuntu 16.15-0ubuntu0.24.04.1) |
| CPU | Intel(R) Xeon(R) Processor @ 2.30GHz (4 core) |
| RAM mesin | 16087 MB |
| OS | linux/amd64, kernel Linux 6.18.44-fc-v1607 |
| Waktu | 2026-12-12T01:59:17Z |

#### Beban berkelanjutan: 1000 koneksi SSE anonim, 50 event/detik, 300 detik

| | |
|---|---|
| Koneksi tersambung / gagal | 1000 / 0 (dalam 1.0 detik) |
| Event dipublikasikan | 15000 (50.0/detik; POST gagal: 0; POST p50/p95 1.3 / 1.8 ms) |
| Pengiriman diharapkan / diterima | 15000000 / 15000000 |
| Event hilang / duplikat | 0 (klien terdampak: 0) / 0 |
| Koneksi putus tak terduga | 0 map[] |
| Latency event sampai klien p50 / p95 / p99 / maks | 4.6 / 7.0 / 13.5 / 165.4 ms |
| RSS server sebelum koneksi / tersambung / puncak / akhir | 44.0 / 80.7 / 101.7 / 101.7 MB |
| Heap Go in-use puncak | 55.9 MB |
| CPU server rata-rata / puncak (% satu core) | 49% / 68% (154 sampel) |
| RSS puncak vs target < 150 MB | 101.7 MB: lulus |

#### Sapuan laju dengan 1000 subscriber (mencari batas fan-out; tiap langkah 15 detik)

| Event/detik (target → tercapai) | POST gagal | diterima / diharapkan | hilang | duplikat | putus | latency p50 / p95 / p99 | RSS puncak | CPU rata-rata |
|---|---|---|---|---|---|---|---|---|
| 100 → 100 | 0 | 1500000 / 1500000 | 0 | 0 | 0 map[] | 3.9 / 5.9 / 10.4 ms | 100.3 MB | 51% |
| 200 → 200 | 0 | 3000000 / 3000000 | 0 | 0 | 0 map[] | 4.9 / 13.2 / 19.7 ms | 100.6 MB | 95% |
| 400 → 400 | 0 | 5914420 / 6000000 | 85580 | 0 | 290 map[slow:290] | 44.4 / 162.8 / 197.8 ms | 110.6 MB | 119% |

#### Throughput write (16 penulis bersamaan, 20 detik per fase, 3 putaran bergantian)

| Varian | median req/detik | semua putaran |
|---|---|---|
| tanpa outbox (emit dimatikan) | 3532 | 3516, 3532, 3751 |
| dengan outbox, tanpa subscriber | 2737 | 2944, 2523, 2737 |
| dengan outbox, 1000 subscriber | 1161 | 1144, 1161, 1275 |

Overhead outbox (tanpa outbox → dengan outbox, tanpa subscriber): **22.5%** (**> 10%: terapkan keputusan PRD (outbox hanya untuk delete)**).

Biaya subscriber (tanpa subscriber → 1000 subscriber, penulis closed-loop): **57.6%** throughput write. Pada laju jenuh ini subscriber yang tertinggal diputus server (`slow`, lihat kolom terakhir tabel di bawah); angka ini menunjukkan batas fan-out, bukan laju kerja normal (lihat sapuan laju di atas).

| Varian | putaran | req/detik | p50 | p95 | error | RSS server | terkirim/diharapkan | putus `slow` |
|---|---|---|---|---|---|---|---|---|
| tanpa outbox (emit dimatikan) | 1 | 3516 | 4.4 ms | 5.9 ms | 0 | 30.4 MB | - | 0 |
| dengan outbox, tanpa subscriber | 1 | 2944 | 5.3 ms | 6.8 ms | 0 | 33.1 MB | - | 0 |
| dengan outbox, 1000 subscriber | 1 | 1144 | 13.2 ms | 22.5 ms | 0 | 101.5 MB | 5529422/22895000 | 994 |
| tanpa outbox (emit dimatikan) | 2 | 3532 | 4.4 ms | 5.9 ms | 0 | 30.5 MB | - | 0 |
| dengan outbox, tanpa subscriber | 2 | 2523 | 6.3 ms | 8.3 ms | 0 | 33.2 MB | - | 0 |
| dengan outbox, 1000 subscriber | 2 | 1161 | 13.1 ms | 22.2 ms | 0 | 102.7 MB | 5184019/23236000 | 1000 |
| tanpa outbox (emit dimatikan) | 3 | 3751 | 4.2 ms | 5.5 ms | 0 | 30.3 MB | - | 0 |
| dengan outbox, tanpa subscriber | 3 | 2737 | 5.7 ms | 7.5 ms | 0 | 33.3 MB | - | 0 |
| dengan outbox, 1000 subscriber | 3 | 1275 | 11.9 ms | 20.3 ms | 0 | 97.9 MB | 6397780/25513000 | 49 |

### Catatan membaca angka

- **Overhead outbox** = (tanpa outbox − dengan outbox) / tanpa outbox, median 3 putaran bergantian. "Tanpa outbox" memakai binary
  yang `emit()`-nya dimatikan (`realtime/noutbox.patch`, hanya untuk pengukuran), jadi biayanya mencakup pembuatan snapshot,
  INSERT `_realtime_outbox` (dua indeks), dan trigger NOTIFY. Beban sintetis (create kecil tanpa pekerjaan lain), jadi pada
  write nyata persentasenya cenderung lebih kecil. Antar putaran ada noise (dengan outbox: 2.523–2.944 req/detik), tetapi
  putaran terbaik dengan outbox tetap di bawah putaran terburuk tanpa outbox.
- **Throughput write dengan 1.000 subscriber** (closed-loop, jenuh) turun ±58% dan server memutus subscriber yang tertinggal
  (`slow`): angka itu menunjukkan batas fan-out, bukan laju kerja normal. Gunakan sapuan laju: 1.000 subscriber bersih sampai
  200 event/detik; pada 400 event/detik 290 subscriber diputus `slow` dan 85.580 dari 6.000.000 pengiriman tidak sampai.
- **Latency** diukur dari sesaat sebelum POST dikirim sampai klien selesai membaca event (termasuk commit write).
- RSS "sebelum koneksi" (44 MB) sudah di atas RSS idle (±26 MB di bagian atas) karena satu kali `login` superuser: diukur terpisah,
  RSS naik dari 25,1 MB (setelah start) menjadi 45,7 MB setelah satu login (hash password memakai memori sementara yang tidak
  langsung dikembalikan ke OS). Pertambahan akibat 1.000 koneksi ±37 MB (±37 KB per koneksi); puncak 101,7 MB.

### Analisis overhead outbox (#247)

Maintainer meminta optimasi ringan tanpa mengubah semantik (replay `Last-Event-ID`, `reset`, watermark, urutan event):
NOTIFY sekali per transaksi/statement dan tinjauan indeks `_realtime_outbox`. **Hasilnya: tidak ada optimasi yang memenuhi
syarat itu yang menurunkan overhead secara berarti**, jadi PR ini tidak mengubah kode produksi; hanya skrip pengukuran dan
bukti. Overhead e2e tetap ±20% (22,5% pada run penuh di atas). Keputusan berikutnya ada di maintainer (lihat opsi di bawah).

**Metode.** Benchmark e2e (HTTP) terlalu berisik untuk membedakan efek kecil: dalam satu varian yang sama throughput antar
putaran bervariasi hingga ±15% (mis. "tanpa outbox" 2.868–3.901 req/detik). Karena itu biayanya diisolasi di level SQL dengan
`pgbench` (`bench/realtime/outbox/pgbench.sh`): satu transaksi = `BEGIN; INSERT record; INSERT outbox; COMMIT`, 16 klien,
8 detik per putaran, 6 putaran bergantian antar varian, median. Dua sesi pengukuran (angka antar sesi tidak boleh
dibandingkan langsung karena baseline bergeser ±10%; bandingkan dalam satu sesi). Postgres 16.15, 4 core, mesin yang sama.

| Varian (sesi 1) | median tps | vs baseline | overhead vs tanpa outbox |
|---|---|---|---|
| tanpa outbox | 11.673 | +68,7% | 0% |
| baseline (trigger per baris + 2 indeks) | 6.921 | 0% | 40,7% |
| tanpa trigger (tanpa NOTIFY) | 10.409 | +50,4% | 10,8% |
| trigger per statement (transition table) | 6.485 | −6,3% | 44,4% |
| tanpa indeks `created_at` | 6.263 | −9,5% | 46,3% |
| tanpa kedua indeks | 6.885 | −0,5% | 41,0% |
| tanpa trigger dan tanpa indeks `created_at` | 10.652 | +53,9% | 8,7% |

| Varian (sesi 2) | median tps | vs baseline | overhead vs tanpa outbox |
|---|---|---|---|
| tanpa outbox | 11.951 | +94,1% | 0% |
| baseline | 6.157 | 0% | 48,5% |
| trigger plpgsql kosong (tanpa NOTIFY) | 10.096 | +64,0% | 15,5% |
| NOTIFY dari statement INSERT yang sama (CTE), trigger dilewati lewat `WHEN` | 5.958 | −3,2% | 50,1% |
| tanpa trigger (tanpa NOTIFY) | 9.816 | +59,4% | 17,9% |

Bacaan:

- **Biaya utamanya `pg_notify` itu sendiri**, bukan trigger plpgsql dan bukan indeks: trigger kosong (tanpa NOTIFY) hampir sama
  dengan tanpa trigger sama sekali (+64% / +59%), sedangkan memindahkan NOTIFY dari trigger ke statement INSERT yang sama tidak
  menghemat apa pun (−3%, dalam noise). Tiap tulis record adalah satu transaksi dengan satu NOTIFY, jadi "NOTIFY sekali per
  transaksi/statement" sudah terpenuhi dan tidak bisa dikurangi lagi. Mengapa NOTIFY semahal itu **belum diverifikasi**;
  dugaan yang masuk akal: transaksi yang mengirim NOTIFY diserialkan saat commit (antrean notifikasi global Postgres),
  sehingga group commit tidak bekerja. Itu hipotesis, bukan temuan.
- **Trigger per statement lebih lambat** (−6%) untuk tulis satu baris (transition table menambah biaya, tidak ada baris lain
  untuk digabung). Trigger per baris juga tidak bisa diganti NOTIFY dari kode: `internal/migrate/realtime_test.go` menjamin
  bahwa INSERT mentah ke `_realtime_outbox` tetap NOTIFY (assertion tidak boleh diubah).
- **Indeks tidak terukur memengaruhi throughput tulis** (−0,5% sampai −9,5%, di dalam rentang noise antar putaran). Bukti
  EXPLAIN query nyata (`bench/realtime/outbox/explain.sql`, 600.000 baris): replay `Last-Event-ID` memakai `_realtime_outbox_pkey`
  (24 buffer, ±0,25 ms); `DeleteSince` memakai `_realtime_outbox_record_idx` (4 buffer, 0,03 ms; tanpa indeks itu harus memindai
  rentang id); purge batch penuh memakai `pkey` dengan atau tanpa `created_idx` (0,17 ms keduanya); pada langkah terakhir purge
  (tersisa <1.000 baris kedaluwarsa) `created_idx` tidak jelas lebih baik (22 ms dengan indeks, 14 ms seq scan paralel tanpa indeks
  pada 300.000 baris). Tidak ada indeks yang layak dibuang dengan dasar bukti; keduanya dibiarkan.

Opsi untuk maintainer (tidak dikerjakan di sini):

1. **Terima apa adanya**: overhead e2e ±20% adalah batas atas pada beban sintetis (create record kecil, 16 penulis tanpa pekerjaan
   lain per request); write nyata dengan hook/validasi/relasi menanggung persentase lebih kecil.
2. **Outbox hanya untuk `delete`** (keputusan PRD): menghilangkan INSERT dan NOTIFY untuk create/update, tetapi mengubah replay
   `Last-Event-ID` untuk create/update.
3. **Kurangi NOTIFY, bukan outbox**: broker membaca outbox berdasarkan id secara berkala (poll) dan NOTIFY dikirim lebih jarang atau
   dibuang. Replay/reset/watermark/urutan tidak berubah, tetapi latensi event dan perilaku trigger yang dijamin tes berubah.
   Batas atasnya terukur: tanpa NOTIFY throughput SQL naik ±50–60% (tabel di atas).

## Multi-instance (P3-D3)

Skenario: [`site/id/production/multi-instance.md`](../site/id/production/multi-instance.md); kode: `deploy/multi/` (compose: Postgres + server S3 (adobe/s3mock) + 2 instance +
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
gagal; B tetap melayani identitas yang sama), didokumentasikan di `site/id/production/multi-instance.md`.
