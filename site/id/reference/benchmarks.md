# Benchmark vs PocketBase dan Supabase

Perbandingan kecil yang bisa direproduksi antara KancilBase, PocketBase, dan Supabase. Halaman ini hanya ringkasannya;
tabel lengkap, versi persis, spesifikasi mesin, dan semua keterbatasan metodologi ada di
[`bench/COMPARE.md`](https://github.com/Ramdhannp/kancilbase/blob/develop/bench/COMPARE.md), dan skrip untuk
menjalankannya sendiri ada di [`bench/compare/`](https://github.com/Ramdhannp/kancilbase/tree/develop/bench/compare).

::: warning Baca ini sebelum mengutip angka
- Pada beban ini **KancilBase lebih lambat daripada PocketBase untuk list dan create**. Kami menerbitkannya apa adanya.
- Ini satu skenario kecil (1.000 record, 4 field, satu pengguna) di VM cloud 4 core yang CPU-nya dipakai bersama oleh
  penggerak beban, server, dan PostgreSQL. Ini bukan peringkat.
- Arsitekturnya berbeda (KancilBase: Go + PostgreSQL; PocketBase: Go + SQLite tertanam), jadi kecepatan tidak bisa
  dipisahkan dari pilihan basis data.
:::

## Yang diukur

Skenario yang sama untuk setiap produk, pada satu collection/tabel `items` dengan aturan akses "hanya pengguna login":

- **list**: `GET` 30 record. **create**: `POST` satu record. 300 permintaan berurutan, lalu 32 koneksi bersamaan selama 10 dtk.
- **auth**: login email + password (hash password mendominasi; lihat di bawah).
- **realtime**: 50 pelanggan SSE, 100 record ditulis 20/dtk; latensi = waktu terima − waktu kirim.

## KancilBase vs PocketBase: 3 run, satu mesin

KancilBase `058c2f8` melawan PocketBase v0.40.6 (dibangun dari sumber), median 3 run.

| | KancilBase | PocketBase |
|---|---|---|
| list, 32 koneksi (req/dtk) | 1.449 | 2.244 |
| list, p50 1 koneksi (ms) | 2,31 | 1,01 |
| list, p95 32 koneksi (ms) | 28,0 | 34,1 |
| create, 32 koneksi (req/dtk) | 1.928 | 2.828 |
| login (login/dtk, 4 koneksi) | 110 | 60 |
| realtime p50 / p99 / maks (ms) | 4,49 / 12,03 / 20,08 | 4,02 / 9,31 / 12,25 |
| realtime terkirim | 5.000 / 5.000 | 5.000 / 5.000 |

PocketBase menang di throughput list dan create. KancilBase punya p95 yang lebih rapat pada 32 koneksi bersamaan. Selisih
login mencerminkan parameter hash (argon2id di KancilBase, bcrypt di PocketBase), bukan kecepatan kode. Setelah beban,
proses `kancil` memegang 34–195 MB (bergantung waktu) ditambah sekitar 80 MB untuk PostgreSQL, jadi KancilBase beserta
databasenya tidak lebih kecil daripada PocketBase pada uji ini.

## Ketiga produk: 1 run di runner GitHub

Satu run di runner GitHub Actions bersama (berisik). Supabase di sini adalah stack self-host minimal (PostgreSQL + GoTrue +
PostgREST, versi dikunci dari compose resmi) **tanpa API gateway**, dan **realtime-nya tidak diukur**.

| | KancilBase | PocketBase | Supabase |
|---|---|---|---|
| list, 32 koneksi (req/dtk) | 1.552 | 2.889 | 1.993 |
| create, 32 koneksi (req/dtk) | 1.717 | 3.335 | 3.180 |
| login (login/dtk, 4 koneksi) | 119 | 61 | 55 |

GoTrue pada Supabase dijalankan dengan batas laju token per-IP dilonggarkan (bawaannya akan memblokir benchmark). Bias yang
menguntungkan dan merugikan tiap produk ada di [tulisan lengkapnya](https://github.com/Ramdhannp/kancilbase/blob/develop/bench/COMPARE.md).

## Jalankan sendiri

```bash
PG_ADMIN_URL='postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable' \
  bench/compare/run.sh kancilbase pocketbase
```

Workflow GitHub **Benchmark pembanding** (manual, 3 run) menjalankan ketiga produk. Untuk metrik KancilBase sendiri
(ukuran binary, startup, memori idle), lihat [panduan Docker dan deploy](/id/production/docker) dan `bench/RESULTS.md`.
