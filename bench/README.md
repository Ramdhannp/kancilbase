# Benchmark KancilBase

Skrip yang bisa direproduksi untuk mengukur metrik teknis PRD 1.3. Hasil terbaru dan interpretasinya ada di
[`RESULTS.md`](RESULTS.md).

Perbandingan dengan PocketBase dan Supabase (skrip terpisah di [`compare/`](compare/README.md)): [`COMPARE.md`](COMPARE.md).

## Menjalankan

Butuh Go, Node 22 (untuk membangun UI yang tertanam di binary), dan Postgres 14+ yang **kosong** dan khusus
benchmark: isinya dihapus (`DROP SCHEMA public CASCADE`) di awal setiap jalan.

```bash
createdb kbbench
make -C bench all BENCH_DATABASE_URL='postgres://user:pass@localhost:5432/kbbench?sslmode=disable'
```

`all` = `build` (UI + `scripts/build.sh`, binary yang sama dengan rilis) + `run` (seluruh skenario). Angka resmi
memakai jeda idle 5 menit (bawaan); untuk percobaan cepat: `make -C bench run IDLE=20s UPLOADS=5 ...`
(JANGAN dicatat sebagai angka resmi). Hasil: `bench/out/results.md`, `results.json`, dan log tiap server.
Variabel lain ada di komentar `Makefile`.

Workflow manual **Benchmark** (`.github/workflows/bench.yml`, `workflow_dispatch`) menjalankan hal yang sama di
runner GitHub dan mengunggah hasilnya sebagai artefak. Benchmark berat tidak berjalan di setiap PR.

## Yang diukur

| Metrik | Cara ukur |
|---|---|
| Ukuran binary | `stat` binary `scripts/build.sh` linux/amd64 dengan UI tertanam. |
| Startup | Waktu dari `exec` `kancil serve` sampai `GET /api/health` pertama menjawab 200 (polling tiap 2 ms). *Dingin* = database kosong (migrasi sistem ikut berjalan); *warm* = migrasi sudah diterapkan, diulang 10 kali. |
| RAM idle | `VmRSS` proses `kancil serve` (mode production, 1.000 record di database) 5 menit setelah start, tanpa trafik. Dicatat juga `VmHWM`, PSS, dan heap Go (`/api/metrics`). Postgres tidak ikut dihitung. |
| Latency list | 1 koneksi berurutan, 200 request per skenario setelah pemanasan, persentil nearest-rank. `perPage` maksimum server 500, jadi "list 1.000 record" = 2 halaman × `perPage=500` berurutan. |
| Throughput baca | 32 koneksi bersamaan, 15 detik per endpoint: `/api/health`, view satu record, list `perPage=30`; rule `@public` jadi tanpa token. |
| Unggah 5 MB | 20 unggahan multipart berurutan (byte acak) ke field berkas, tiap berkas dipasang ke satu record (supaya kuota pending 10 tidak tercapai). Heap Go in-use dan RSS dibaca tiap 20 ms selama unggahan; yang dilaporkan sebelum, puncak, sesudah. |

## Catatan metodologi

- Penggerak beban (`bench/cmd/kancilbench`) dan Postgres berjalan di mesin yang sama dengan server, jadi berbagi CPU.
  Angka throughput adalah batas bawah untuk mesin ini, bukan tolok ukur absolut. Lingkungan (CPU, RAM, versi, commit)
  dicatat otomatis di setiap hasil.
- Seed data dibuat lewat API (collection `bench_items`: 4 field, 1.000 record; `bench_files`: field berkas) dengan
  server mode `dev`; semua pengukuran memakai server mode `production`.
- Ukuran/latency/RSS dibaca dari proses nyata. Tidak ada angka yang diisi tangan.
- Pengambilan sampel heap tiap 20 ms bisa melewatkan puncak yang lebih singkat; lonjakan nyata bisa sedikit lebih tinggi.
- Penyimpangan dari issue #174: penggerak beban ditulis dalam Go (satu modul dengan repo, tanpa dependensi baru), bukan
  skrip k6. Lihat bagian *Deviations from spec* di PR.
