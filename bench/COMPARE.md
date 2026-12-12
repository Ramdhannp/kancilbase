# Perbandingan KancilBase vs PocketBase vs Supabase

Perbandingan yang bisa direproduksi (P3-F6). Semua angka di bawah diukur oleh skrip di
[`compare/`](compare/README.md) dan data mentahnya (satu JSON per run) ada di [`compare/results/`](compare/results/).
Tidak ada angka yang diisi tangan, dan klaim tanpa angka tidak dibuat.

**Baca dulu, ini penting:**

- Ada dua kumpulan angka, dan keduanya kecil: (1) **KancilBase vs PocketBase, 3 run di satu mesin** (bagian [Hasil](#hasil)),
  dan (2) **ketiga produk, 1 run di runner GitHub Actions** (bagian [Ketiga produk di runner GitHub](#ketiga-produk-di-runner-github-actions)),
  yang satu-satunya tempat angka Supabase ada. Satu run di runner berbagi-pakai adalah angka yang berisik; jangan dibaca sebagai peringkat.
- Supabase **tidak** punya angka realtime (belum ada klien WebSocket di penggerak), dan dijalankan sebagai komponen minimal
  (db + GoTrue + PostgREST) tanpa gateway; lihat [Supabase: batasan](#supabase-batasan).
- Ini **satu mesin, satu hari, satu skenario kecil**. Hasilnya menunjukkan perilaku pada beban ini, bukan peringkat umum.
  Pada beban ini **KancilBase lebih lambat daripada PocketBase untuk list dan create**; lihat [Hasil](#hasil).
- Arsitekturnya berbeda (KancilBase: proses Go + PostgreSQL terpisah; PocketBase: satu proses Go + SQLite tertanam),
  jadi "mana lebih cepat" tidak bisa dipisahkan dari pilihan basis data. Pilihan itu justru inti perbedaannya.

## Lingkungan dan versi

| | |
|---|---|
| Mesin | Intel(R) Xeon(R) Processor @ 2.10GHz, 4 core, 16.087 MB RAM; VM cloud (container sesi pengembangan), Linux 6.18.44, linux/amd64 |
| Pengukuran | 2026-12-12 (UTC), 3 run berurutan per produk, satu produk berjalan pada satu waktu |
| KancilBase | commit `058c2f8` (`develop`), binary dari `scripts/build.sh` dengan UI tertanam (sama dengan rilis), Go 1.25.0, mode `production` |
| PostgreSQL (untuk KancilBase) | 16.9 (build tertanam yang dipakai `kancil dev`), konfigurasi bawaan kecuali `wal_level=logical` dan `max_connections=200` (`shared_buffers` 128 MB), satu klaster khusus benchmark di mesin yang sama |
| PocketBase | v0.40.6, dibangun dari sumber di `bench/compare/pocketbase` (Go 1.27, `CGO_ENABLED=0`, `-X Version=v0.40.6`, tanpa modifikasi), SQLite tertanam bawaan |
| Penggerak beban | `bench/cmd/comparebench` (Go 1.25.0), di mesin yang sama dengan server |
| Supabase | hanya di runner GitHub (lihat bagian itu): `supabase/postgres:17.6.1.136`, `supabase/gotrue:v2.199.0`, `postgrest/postgrest:v14.18` (tag disalin dari compose resmi per 2026-12-12) |

## Skenario

Sama untuk semua produk; satu collection/tabel `items` (`title`, `body`, `n`, `published`) dengan 1.000 record seed, satu
akun uji, aturan "hanya pengguna login boleh list/create". Rincian di [`compare/README.md`](compare/README.md).

- **list**: `GET` 30 record (terotentikasi). 300 permintaan berurutan, lalu 32 koneksi bersamaan selama 10 dtk.
- **create**: `POST` 1 record, respons memuat record. Pola beban sama dengan list.
- **auth**: login email + password. 100 berurutan, lalu 4 koneksi selama 10 dtk.
- **realtime ringan**: 50 pelanggan SSE, 100 record ditulis 20/dtk; latensi = waktu terima − waktu kirim.
- **memori**: RSS/PSS proses server (dan Postgres untuk KancilBase) sebelum dan sesudah semua skenario.

## Hasil

Run: KancilBase ×3, PocketBase ×3. Angka = median antar-run; rentang min–maks di kurung untuk throughput. Satuan ms kecuali disebut lain.

#### List: `GET` 30 record, terotentikasi (tabel/collection 1.000 record)

| Produk | p50, 1 koneksi | p95, 1 koneksi | req/dtk, 32 koneksi | p50, 32 koneksi | p95, 32 koneksi | galat |
|---|---|---|---|---|---|---|
| KancilBase | 2.31 | 3.18 | 1449 (1415–1486) | 21.7 | 28.0 | 0 |
| PocketBase | 1.01 | 1.74 | 2244 (2221–2488) | 12.0 | 34.1 | 0 |

#### Create: `POST` 1 record, terotentikasi, respons memuat record

| Produk | p50, 1 koneksi | p95, 1 koneksi | req/dtk, 32 koneksi | p50, 32 koneksi | p95, 32 koneksi | galat |
|---|---|---|---|---|---|---|
| KancilBase | 1.44 | 2.10 | 1928 (1766–1943) | 16.3 | 20.9 | 0 |
| PocketBase | 1.00 | 1.82 | 2828 (2681–2991) | 8.8 | 29.6 | 0 |

#### Auth: login email + password (hash password sengaja mahal; lihat metodologi)

| Produk | p50, 1 koneksi | p95, 1 koneksi | login/dtk, 4 koneksi | p95, 4 koneksi | galat |
|---|---|---|---|---|---|
| KancilBase | 33.99 | 43.42 | 110 (108–116) | 47.7 | 0 |
| PocketBase | 67.88 | 72.13 | 60 (60–61) | 71.8 | 0 |

#### Realtime ringan: 50 pelanggan SSE, 100 record @ 20/dtk (latensi = terima − kirim)

| Produk | event diharapkan | terkirim | hilang | p50 | p95 | p99 | maks |
|---|---|---|---|---|---|---|---|
| KancilBase | 5000 | 5000 | 0 | 4.49 | 6.87 | 12.03 | 20.08 |
| PocketBase | 5000 | 5000 | 0 | 4.02 | 7.50 | 9.31 | 12.25 |

#### Memori proses server (MB)

| Produk | Proses | RSS sebelum | RSS sesudah | PSS sesudah |
|---|---|---|---|---|
| KancilBase | kancil (1 proses) | 44.2 (44.2–44.3) | 35.0 (34.4–195.5) | 35.0 (34.4–195.5) |
| KancilBase | postgres (10 proses) | 112.2 (112.1–129.2) | 254.4 (246.0–255.1) | 81.8 (78.1–81.9) |
| PocketBase | pocketbase (1 proses) | 32.2 (32.1–33.6) | 102.2 (100.0–106.4) | 102.1 (100.0–106.4) |


### Pembacaan apa adanya

Rasio di bawah dihitung dari median pada tabel di atas.

- **list**: PocketBase menang. Throughput 32 koneksi: KancilBase 1.449 req/dtk vs PocketBase 2.244 (KancilBase ≈ 65%).
  Latensi p50 satu koneksi 2,31 ms vs 1,01 ms (KancilBase ≈ 2,3× lebih lambat). Satu-satunya angka list yang lebih baik
  di KancilBase adalah p95 pada 32 koneksi (28,0 ms vs 34,1 ms), yaitu sebaran latensi yang lebih rapat pada beban penuh.
- **create**: PocketBase menang. 1.928 vs 2.828 req/dtk (KancilBase ≈ 68%); p50 satu koneksi 1,44 vs 1,00 ms. Pola p95
  pada 32 koneksi sama dengan list: KancilBase 20,9 ms vs PocketBase 29,6 ms.
- **auth**: KancilBase 110 login/dtk dan p50 34 ms; PocketBase 60 login/dtk dan p50 68 ms. **Ini bukan perbandingan
  kecepatan implementasi.** Waktu login hampir seluruhnya waktu hash password, dan parameternya berbeda: KancilBase memakai
  argon2id (m=19 MiB, t=2, p=1; `internal/auth/password.go`), PocketBase memakai bcrypt dengan biaya bawaan
  (`bcrypt.DefaultCost`). Hash yang lebih lambat berarti serangan tebak password offline juga lebih lambat; kedua pilihan
  masuk akal dan angka ini hanya mencerminkan pilihannya.
- **realtime**: kedua produk menghantarkan 5.000 dari 5.000 event (0 hilang). p50 4,49 ms (KancilBase) vs 4,02 ms
  (PocketBase), p95 6,87 vs 7,50 ms. Ekor KancilBase lebih panjang pada sampel ini (p99 12,03 vs 9,31 ms; maks 20,08 vs
  12,25 ms). Dengan 3 run dan satu mesin, selisih beberapa milidetik di sini tidak cukup untuk menyimpulkan siapa lebih baik.
- **memori**: setelah beban, proses `kancil` berada di 34–35 MB pada 2 dari 3 run tetapi 195 MB pada satu run (nilai
  RSS dibaca sesaat setelah beban selesai, sebelum GC mengembalikan heap, jadi bergantung waktu); PocketBase 100–106 MB
  pada ketiga run. **Postgres untuk KancilBase tidak boleh diabaikan**: PSS-nya ±80 MB (RSS 246–255 MB sebelum PSS
  membagi memori bersama), jadi total KancilBase + Postgres (PSS) pada beban ini ≈ 113 MB sampai 277 MB, bukan lebih kecil
  daripada PocketBase. Angka "RAM idle < 50 MB" di [`RESULTS.md`](RESULTS.md) adalah proses `kancil` saja dalam kondisi idle,
  bukan hal yang sama dengan tabel ini.

Penyebab selisih throughput **belum diselidiki** (tidak ada profil yang dijalankan), jadi tidak ada klaim sebab di sini.
Faktor yang diketahui ada tetapi efeknya tidak diukur: KancilBase menempuh satu hop jaringan ke PostgreSQL per query, dan
penggerak beban, Postgres, dan server berebut 4 core yang sama.

## Keterbatasan metodologi

1. **Satu mesin untuk semuanya.** Penggerak beban, server, dan (untuk KancilBase) Postgres berbagi 4 core. Throughput
   adalah batas bawah untuk mesin ini, dan produk yang memakai lebih banyak proses (KancilBase + Postgres) membayar
   perebutan CPU yang tidak dialami produk satu-proses. Mesin terpisah atau CPU yang dipin akan mengubah angka.
2. **VM cloud, bukan perangkat keras khusus.** Tetangga yang berisik bisa menggeser angka; karena itu 3 run dan rentang
   min–maks ditampilkan. Throughput antar-run menyimpang paling banyak ±11% dari median (PocketBase list), umumnya ±3–8%; itu menunjukkan pengukuran cukup stabil untuk sesi ini, bukan untuk mesin lain.
3. **Basis data tidak setara.** SQLite tertanam (PocketBase) vs PostgreSQL 16 konfigurasi hampir bawaan (KancilBase).
   Postgres tidak di-tuning; SQLite memakai pengaturan bawaan PocketBase. Hasil bisa berubah dengan tuning keduanya.
4. **Skenario kecil dan sengaja sederhana.** 1.000 record, 4 field, satu pengguna, tanpa relasi, filter, `expand`,
   berkas, atau hook. Tidak mewakili aplikasi nyata; throughput pada tabel jutaan baris belum diukur.
5. **Hash password berbeda** (lihat auth di atas); skenario auth tidak membandingkan kecepatan kode.
6. **Realtime ringan, bukan uji skala.** 50 pelanggan dan 20 tulis/dtk. Tidak menguji ribuan koneksi, fan-out besar,
   atau pemulihan koneksi. Latensi memakai jam yang sama (satu mesin), jadi tidak ada drift jam; termasuk waktu serialisasi
   penggerak.
7. **Pengukuran memori kasar**: RSS/PSS dibaca sekali sebelum dan sekali sesudah, bukan puncak; GC Go dan SQLite cache
   membuat angka "sesudah" bergantung waktu.
8. **Pemanasan ringan** (20 permintaan per skenario) dan 3 run saja; tidak ada uji signifikansi statistik. Bidang `params` pada JSON run ini menulis `warmup=100`: itu nilai flag lama, yang efektif dipakai 20 (kode sudah diperbaiki agar flag dan perilaku sama).
9. **Versi dan mode.** PocketBase dibangun dari sumber, bukan binary rilis resmi (GitHub Releases tidak terjangkau dari
   lingkungan ini); kodenya sama dan flag versi sama, tetapi byte-nya tidak identik. KancilBase diukur di mode `production`
   setelah skema dibuat di mode `dev`.

## Ketiga produk di runner GitHub Actions

**1 run, runner GitHub berbagi-pakai: angka berisik.** Dihasilkan job **Benchmark pembanding**
(`.github/workflows/bench-compare.yml`, run [48945341539](https://github.com/Ramdhannp/kancilbase/actions/runs/48945341539)
pada PR #254), parameter sama dengan di atas tetapi `RUNS=1`. Data mentah: [`compare/results-actions/`](compare/results-actions/).

| | |
|---|---|
| Runner | `ubuntu-latest`: AMD EPYC 9V74 80-Core, 4 vCPU, 15.983 MB RAM, kernel 7.0.0-1020-azure, Docker 29.4.2. Runner yang berbeda per run: run sebelumnya pada PR yang sama jatuh di AMD EPYC 7763, jadi angka antar-run Actions tidak sebanding satu sama lain. |
| KancilBase | commit `5af6182` (commit merge sementara PR #254 dengan `develop` yang dibuat GitHub untuk run `pull_request`, sehingga tidak ada di riwayat cabang), mode `production`, memakai service container `postgres:17` (Postgres 17, konfigurasi bawaan image) |
| PocketBase | v0.40.6, dibangun dari sumber |
| Supabase | `supabase/postgres:17.6.1.136`, `supabase/gotrue:v2.199.0`, `postgrest/postgrest:v14.18` lewat Docker Compose (`compare/docker/supabase/compose.yml`), tanpa gateway |
| Urutan | KancilBase → PocketBase → (service Postgres dimatikan) → Supabase dinyalakan → Supabase; tiap produk diukur sendirian |

Run: KancilBase ×1, PocketBase ×1, Supabase (PostgREST + GoTrue) ×1. Angka = median antar-run; rentang min–maks di kurung untuk throughput. Satuan ms kecuali disebut lain.

#### List: `GET` 30 record, terotentikasi (tabel/collection 1.000 record)

| Produk | p50, 1 koneksi | p95, 1 koneksi | req/dtk, 32 koneksi | p50, 32 koneksi | p95, 32 koneksi | galat |
|---|---|---|---|---|---|---|
| KancilBase | 1.35 | 1.47 | 1552 | 20.5 | 22.1 | 0 |
| PocketBase | 0.66 | 1.20 | 2889 | 9.6 | 24.8 | 0 |
| Supabase (PostgREST + GoTrue) | 0.90 | 1.00 | 1993 | 12.9 | 37.9 | 0 |

#### Create: `POST` 1 record, terotentikasi, respons memuat record

| Produk | p50, 1 koneksi | p95, 1 koneksi | req/dtk, 32 koneksi | p50, 32 koneksi | p95, 32 koneksi | galat |
|---|---|---|---|---|---|---|
| KancilBase | 1.35 | 1.66 | 1717 | 17.4 | 25.0 | 0 |
| PocketBase | 0.58 | 0.92 | 3335 | 6.3 | 28.4 | 0 |
| Supabase (PostgREST + GoTrue) | 0.76 | 0.92 | 3180 | 8.6 | 20.9 | 0 |

#### Auth: login email + password (hash password sengaja mahal; lihat metodologi)

| Produk | p50, 1 koneksi | p95, 1 koneksi | login/dtk, 4 koneksi | p95, 4 koneksi | galat |
|---|---|---|---|---|---|
| KancilBase | 22.45 | 24.57 | 119 | 39.4 | 0 |
| PocketBase | 57.92 | 58.52 | 61 | 70.4 | 0 |
| Supabase (PostgREST + GoTrue) | 60.44 | 61.36 | 55 | 94.1 | 0 |

#### Realtime ringan: 50 pelanggan SSE, 100 record @ 20/dtk (latensi = terima − kirim)

| Produk | event diharapkan | terkirim | hilang | p50 | p95 | p99 | maks |
|---|---|---|---|---|---|---|---|
| KancilBase | 5000 | 5000 | 0 | 2.44 | 3.25 | 18.57 | 32.66 |
| PocketBase | 5000 | 5000 | 0 | 4.05 | 6.63 | 7.26 | 8.36 |
| Supabase (PostgREST + GoTrue) | _tidak diukur: pelanggan 1 gagal: tidak didukung oleh adapter ini: Supabase Realtime memakai WebSocket (Phoenix) dan butuh layanan Realtime; belum diukur_ | | | | | | |

#### Memori proses server (MB)

| Produk | Proses | RSS sebelum | RSS sesudah | PSS sesudah |
|---|---|---|---|---|
| KancilBase | kancil (1 proses) | 44.5 (44.5–44.5) | 175.6 (175.6–175.6) | 175.6 (175.6–175.6) |
| KancilBase | postgres (10 proses) | 133.0 (133.0–133.0) | 268.6 (268.6–268.6) | n/d |
| PocketBase | pocketbase (1 proses) | 32.6 (32.6–32.6) | 115.2 (115.2–115.2) | 115.2 (115.2–115.2) |
| Supabase (PostgREST + GoTrue) | gotrue (1 proses) | 37.1 (37.1–37.1) | 41.0 (41.0–41.0) | n/d |
| Supabase (PostgREST + GoTrue) | postgrest (1 proses) | 43.0 (43.0–43.0) | 56.5 (56.5–56.5) | n/d |
| Supabase (PostgREST + GoTrue) | postgres (23 proses) | 389.5 (389.5–389.5) | 627.9 (627.9–627.9) | n/d |


Pembacaan (satu run, jadi hanya arah kasar):

- **list**: PocketBase tertinggi (2.889 req/dtk), lalu Supabase (1.993), lalu KancilBase (1.552). Pada p95 32 koneksi KancilBase terbaik (22,1 ms) dan Supabase terburuk (37,9 ms).
- **create**: PocketBase 3.335, Supabase 3.180, KancilBase 1.717 req/dtk. Pada p95 32 koneksi Supabase terbaik (20,9 ms).
- **auth**: KancilBase 119 login/dtk vs PocketBase 61 vs Supabase 55. Seperti di atas, ini hampir seluruhnya biaya hash (argon2id
  vs bcrypt; GoTrue memakai bcrypt), bukan kecepatan kode. GoTrue dijalankan dengan batas laju `/token` dilonggarkan
  (bawaannya 150 per 5 menit per IP, tidak cukup untuk benchmark), jadi angka ini bukan perilaku bawaan produksi Supabase.
- **realtime**: KancilBase dan PocketBase mengirim 5.000/5.000. KancilBase p50 2,44 ms vs 4,05 ms, tetapi ekornya lebih panjang
  (p99 18,57 vs 7,26 ms; maks 32,66 vs 8,36 ms), konsisten dengan run lokal. **Supabase tidak diukur.**
- **memori**: PSS tidak terbaca di runner (proses container milik pengguna lain), jadi hanya RSS. RSS Postgres menghitung
  memori bersama berkali-kali (10 proses untuk KancilBase, 23 untuk Supabase) dan melebih-lebihkan pemakaian nyata; jangan
  menjumlahkan antar-produk. Proses `kancil` 175,6 MB setelah beban, PocketBase 115,2 MB.

## Supabase: batasan

Apa yang diukur untuk Supabase adalah **komponen yang diperlukan skenario**, bukan instalasi self-host penuh:

- Compose minimal: db + GoTrue + PostgREST. Tanpa Envoy (gateway di stack resmi), Realtime, Studio, Storage, Supavisor.
  Tanpa gateway, latensi Supabase tampak **lebih baik** daripada instalasi penuh karena satu hop proxy hilang.
- Sebaliknya, trafik ke container lewat port yang dipublikasikan Docker (docker-proxy/NAT), sedangkan KancilBase dan
  PocketBase dipukul langsung lewat loopback host. Ini menambah overhead hanya pada Supabase. Kedua bias ini ada dan arahnya
  berlawanan; besar masing-masing tidak diukur.
- Tabel `items` dan RLS dibuat lewat SQL; aturan "hanya `authenticated`" setara dengan aturan produk lain, tetapi cara
  PostgREST mengevaluasi RLS per request bukan hal yang sama dengan rule engine KancilBase/PocketBase.
- **Realtime tidak diukur**: Supabase Realtime memakai WebSocket (protokol Phoenix) dan butuh layanan Realtime (Elixir)
  yang tidak ada di compose minimal; penggerak melaporkan "tidak diukur". Menambahkannya butuh klien WebSocket dan layanan itu.
- Hanya 1 run; belum ada angka Supabase di mesin lokal yang sama dengan run 3-kali KancilBase/PocketBase.

## Menjalankan ulang

```bash
PG_ADMIN_URL='postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable' \
  OUT=bench/compare/results bench/compare/run.sh kancilbase pocketbase     # + supabase bila ada Docker (compose Supabase dinyalakan setelah dua produk lain)
```

Atau workflow GitHub **Benchmark pembanding** (`workflow_dispatch`). Rincian dan variabel di
[`compare/README.md`](compare/README.md). Halaman situs untuk dokumen ini ditambahkan setelah kerangka situs (P3-F1)
masuk ke `develop`; sumbernya adalah berkas ini.
