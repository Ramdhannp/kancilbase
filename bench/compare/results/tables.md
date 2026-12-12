Run: KancilBase ×3, PocketBase ×3. Angka = median antar-run; rentang min–maks di kurung untuk throughput. Satuan ms kecuali disebut lain.

### List: `GET` 30 record, terotentikasi (tabel/collection 1.000 record)

| Produk | p50, 1 koneksi | p95, 1 koneksi | req/dtk, 32 koneksi | p50, 32 koneksi | p95, 32 koneksi | galat |
|---|---|---|---|---|---|---|
| KancilBase | 2.31 | 3.18 | 1449 (1415–1486) | 21.7 | 28.0 | 0 |
| PocketBase | 1.01 | 1.74 | 2244 (2221–2488) | 12.0 | 34.1 | 0 |

### Create: `POST` 1 record, terotentikasi, respons memuat record

| Produk | p50, 1 koneksi | p95, 1 koneksi | req/dtk, 32 koneksi | p50, 32 koneksi | p95, 32 koneksi | galat |
|---|---|---|---|---|---|---|
| KancilBase | 1.44 | 2.10 | 1928 (1766–1943) | 16.3 | 20.9 | 0 |
| PocketBase | 1.00 | 1.82 | 2828 (2681–2991) | 8.8 | 29.6 | 0 |

### Auth: login email + password (hash password sengaja mahal; lihat metodologi)

| Produk | p50, 1 koneksi | p95, 1 koneksi | login/dtk, 4 koneksi | p95, 4 koneksi | galat |
|---|---|---|---|---|---|
| KancilBase | 33.99 | 43.42 | 110 (108–116) | 47.7 | 0 |
| PocketBase | 67.88 | 72.13 | 60 (60–61) | 71.8 | 0 |

### Realtime ringan: 50 pelanggan SSE, 100 record @ 20/dtk (latensi = terima − kirim)

| Produk | event diharapkan | terkirim | hilang | p50 | p95 | p99 | maks |
|---|---|---|---|---|---|---|---|
| KancilBase | 5000 | 5000 | 0 | 4.49 | 6.87 | 12.03 | 20.08 |
| PocketBase | 5000 | 5000 | 0 | 4.02 | 7.50 | 9.31 | 12.25 |

### Memori proses server (MB)

| Produk | Proses | RSS sebelum | RSS sesudah | PSS sesudah |
|---|---|---|---|---|
| KancilBase | kancil (1 proses) | 44.2 (44.2–44.3) | 35.0 (34.4–195.5) | 35.0 (34.4–195.5) |
| KancilBase | postgres (10 proses) | 112.2 (112.1–129.2) | 254.4 (246.0–255.1) | 81.8 (78.1–81.9) |
| PocketBase | pocketbase (1 proses) | 32.2 (32.1–33.6) | 102.2 (100.0–106.4) | 102.1 (100.0–106.4) |

