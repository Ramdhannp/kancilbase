Run: KancilBase ×1, PocketBase ×1, Supabase (PostgREST + GoTrue) ×1. Angka = median antar-run; rentang min–maks di kurung untuk throughput. Satuan ms kecuali disebut lain.

### List: `GET` 30 record, terotentikasi (tabel/collection 1.000 record)

| Produk | p50, 1 koneksi | p95, 1 koneksi | req/dtk, 32 koneksi | p50, 32 koneksi | p95, 32 koneksi | galat |
|---|---|---|---|---|---|---|
| KancilBase | 1.35 | 1.47 | 1552 | 20.5 | 22.1 | 0 |
| PocketBase | 0.66 | 1.20 | 2889 | 9.6 | 24.8 | 0 |
| Supabase (PostgREST + GoTrue) | 0.90 | 1.00 | 1993 | 12.9 | 37.9 | 0 |

### Create: `POST` 1 record, terotentikasi, respons memuat record

| Produk | p50, 1 koneksi | p95, 1 koneksi | req/dtk, 32 koneksi | p50, 32 koneksi | p95, 32 koneksi | galat |
|---|---|---|---|---|---|---|
| KancilBase | 1.35 | 1.66 | 1717 | 17.4 | 25.0 | 0 |
| PocketBase | 0.58 | 0.92 | 3335 | 6.3 | 28.4 | 0 |
| Supabase (PostgREST + GoTrue) | 0.76 | 0.92 | 3180 | 8.6 | 20.9 | 0 |

### Auth: login email + password (hash password sengaja mahal; lihat metodologi)

| Produk | p50, 1 koneksi | p95, 1 koneksi | login/dtk, 4 koneksi | p95, 4 koneksi | galat |
|---|---|---|---|---|---|
| KancilBase | 22.45 | 24.57 | 119 | 39.4 | 0 |
| PocketBase | 57.92 | 58.52 | 61 | 70.4 | 0 |
| Supabase (PostgREST + GoTrue) | 60.44 | 61.36 | 55 | 94.1 | 0 |

### Realtime ringan: 50 pelanggan SSE, 100 record @ 20/dtk (latensi = terima − kirim)

| Produk | event diharapkan | terkirim | hilang | p50 | p95 | p99 | maks |
|---|---|---|---|---|---|---|---|
| KancilBase | 5000 | 5000 | 0 | 2.44 | 3.25 | 18.57 | 32.66 |
| PocketBase | 5000 | 5000 | 0 | 4.05 | 6.63 | 7.26 | 8.36 |
| Supabase (PostgREST + GoTrue) | _tidak diukur: pelanggan 1 gagal: tidak didukung oleh adapter ini: Supabase Realtime memakai WebSocket (Phoenix) dan butuh layanan Realtime; belum diukur_ | | | | | | |

### Memori proses server (MB)

| Produk | Proses | RSS sebelum | RSS sesudah | PSS sesudah |
|---|---|---|---|---|
| KancilBase | kancil (1 proses) | 44.5 (44.5–44.5) | 175.6 (175.6–175.6) | 175.6 (175.6–175.6) |
| KancilBase | postgres (10 proses) | 133.0 (133.0–133.0) | 268.6 (268.6–268.6) | n/d |
| PocketBase | pocketbase (1 proses) | 32.6 (32.6–32.6) | 115.2 (115.2–115.2) | 115.2 (115.2–115.2) |
| Supabase (PostgREST + GoTrue) | gotrue (1 proses) | 37.1 (37.1–37.1) | 41.0 (41.0–41.0) | n/d |
| Supabase (PostgREST + GoTrue) | postgrest (1 proses) | 43.0 (43.0–43.0) | 56.5 (56.5–56.5) | n/d |
| Supabase (PostgREST + GoTrue) | postgres (23 proses) | 389.5 (389.5–389.5) | 627.9 (627.9–627.9) | n/d |

