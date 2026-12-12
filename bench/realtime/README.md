# Uji beban realtime (P3-D2)

Skenario `-scenario realtime` dari `bench/cmd/kancilbench` (klien Go, bukan k6; lihat Deviations di PR #D2):

1. **Beban berkelanjutan**: 1.000 koneksi SSE anonim ke `/api/realtime?topics=rt_items` (rule `view` = `@public`,
   dinilai di memori) dan satu penerbit open-loop 50 event/detik (POST record oleh superuser) selama 5 menit.
   Dicatat: latency event sampai klien (p50/p95/p99/maks), event hilang dan duplikat per klien (bitset per klien per
   `seq`), koneksi yang putus tak terduga, RSS/heap/CPU server (sampel tiap 2 detik).
2. **Sapuan laju**: ulangi dengan laju lebih tinggi (100/200/400 event/detik, 15 detik) untuk melihat di mana fan-out
   1.000 subscriber mulai tertinggal.
3. **Throughput write** (16 penulis closed-loop, 20 detik, 3 putaran bergantian, median): tanpa outbox, dengan outbox
   tanpa subscriber, dan dengan outbox + 1.000 subscriber. Overhead outbox = (tanpa − dengan) / tanpa.

Latency diukur dari sesaat sebelum POST dikirim sampai klien selesai membaca event (termasuk commit write); penerbit
dan klien satu proses, jadi jamnya sama.

Batas koneksi anonim dinaikkan untuk uji dari satu mesin (`KANCIL_REALTIME_ANON_MAX=5000`,
`KANCIL_REALTIME_ANON_PER_IP=5000`; bawaan 1.000 total dan 20 per alamat, lihat `site/id/reference/realtime-sse.md`).

## Menjalankan

```bash
createdb kbbench   # KOSONG dan khusus benchmark; isinya dihapus
make -C bench realtime BENCH_DATABASE_URL='postgres://user:pass@localhost:5432/kbbench?sslmode=disable'
```

`make -C bench realtime` membangun dua binary dari pohon kerja yang sama: yang biasa, dan yang `emit()`-nya dimatikan lewat
`noutbox.patch` (hanya untuk mengukur overhead outbox; **jangan dirilis**). Tanpa patch: `make -C bench realtime NOUTBOX=0`
(overhead outbox tidak diukur). Hasil di `bench/out/realtime-results.{md,json}`. Variabel: `RT_DURATION` (bawaan 5m),
`RT_SUBSCRIBERS` (1000), `RT_RATE` (50). Workflow manual **Benchmark realtime** menjalankan hal yang sama di GitHub.

## Catatan

- Penggerak beban, server, dan Postgres berbagi CPU mesin yang sama; latency termasuk waktu penjadwalan klien.
  Dengan 1.000 klien membaca dan menguraikan JSON di mesin yang sama, angka latency adalah batas atas.
- RSS server termasuk satu kali `login` superuser: diukur, satu login menaikkan RSS ±20 MB (25,1 → 45,7 MB) karena hash password.
