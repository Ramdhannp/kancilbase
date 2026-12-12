# Audit alur mulai cepat (target < 5 menit)

Tanggal: 2026-12-07. Diuji dengan binary hasil `go build ./cmd/kancil` (UI di-embed lewat
`npm run build:embed`), database kosong, Linux amd64.

## Hasil per langkah

| Langkah | Hasil | Waktu |
| --- | --- | --- |
| `kancil dev`, pemakaian pertama (unduh Postgres 16 + initdb) | OK | ±3,5 dtk (jaringan cepat) |
| `kancil dev`, pemakaian berikutnya (data dipakai ulang) | OK | < 1 dtk |
| Server siap sampai `/api/health` membalas | OK | ±0,1 dtk (target < 1 dtk) |
| Pesan startup: alamat admin UI, API, status superuser, migrasi, hooks | OK | — |
| Buka `http://localhost:8090` → diarahkan ke `/_/`, admin UI tampil tanpa error konsol | OK (setelah perbaikan 1) | — |
| Superuser pertama: `POST /api/admin/setup` atau `kancil superuser create` | OK | — |
| Buat collection `posts`, field `title`, atur rule | OK; tiga file migrasi tertulis di `./migrations` | — |
| Contoh curl "Coba API" | OK setelah perbaikan 3 (sebelumnya 401) | — |
| `docker compose up` | Tidak bisa diuji di lingkungan audit (tanpa Docker daemon); `docker compose config` valid dan setiap tahap Dockerfile diulang manual | — |

Total jalur B, dari binary sampai record pertama lewat API: jauh di bawah 5 menit, waktu
terbanyak dipakai membaca dan mengetik.

## Temuan yang diperbaiki

1. **Admin UI tidak disajikan server.** Pesan startup dan panduan menunjuk `/_/`, tapi binary
   belum membawa UI. Sekarang `internal/webui` meng-embed hasil build (cache immutable untuk
   `assets/`, fallback SPA ke `index.html`); `GET /` diarahkan ke `/_/` bila tidak ada route
   hooks di `/`. Binary tanpa UI menampilkan petunjuk cara membangunnya (503), bukan 404.
2. **"Migrasi dijalankan otomatis" pada `kancil dev` belum benar.** Hanya migrasi sistem yang
   jalan. Sekarang `kancil dev` menjalankan file proyek yang tertunda saat start (mis. setelah
   `git pull`); file destruktif atau berkonflik hanya diberi tahu, server tetap menyala.
3. **Contoh curl gagal 401.** Langkah sebelumnya menyuruh create = `@request.auth.id != ""`,
   tapi contoh curl tanpa token. Panduan sekarang memakai header `Authorization`, menjelaskan
   bahwa collection `users` juga terkunci (user pertama dibuat dari admin UI atau rule create
   `users = @public`), dan list publik tidak butuh token.
4. **"Admin UI terbuka sendiri"** tidak sesuai (browser tidak dibuka otomatis). Diganti menjadi
   "Buka admin UI" dengan alamat yang dicetak saat start.
5. **Admin UI memakai data tiruan.** Sebelumnya halaman dibangun di atas `ui/src/data/*` dan
   `ui/src/lib/*` tiruan, jadi instalasi baru menampilkan login tiruan dan perubahan dari UI tidak
   sampai ke database. Plan 3 Fase C menyambungkan semua halaman ke `/api/admin/*`,
   `/api/collections/*`, `/api/files`, dan `/api/realtime`, menghapus modul tiruan, menambah
   pemeriksaan bundle (`npm run check:nomock`), dan tes e2e Playwright terhadap binary nyata
   (`ui/e2e/`, job `e2e` di workflow UI). Langkah 4–6 panduan kini bisa dilakukan dari UI.

## Temuan terbuka

- ~~`docker compose up` perlu diuji di mesin dengan Docker~~ — selesai di P3-G2 (lihat Pembaruan di bawah).

## Pembaruan (P3-G4)

- Temuan terbuka pertama di atas (admin UI memakai data tiruan) sudah tidak berlaku: lapisan data
  UI tersambung ke `/api/admin/*` dan `/api/collections/*` (P3-C1 sampai P3-C18), dan bundle diperiksa
  bebas data tiruan di CI.
- Langkah 1–4 panduan kini diuji lewat admin UI tertanam oleh `scripts/quickstart-smoke.sh`
  (job CI `Quickstart`, anggaran total < 5 menit di luar unduhan Postgres pertama). Panduan
  EN dan ID memuat jalur admin UI di samping contoh curl.
- Uji dengan 3 developer baru: formulir di [`quickstart-trial.md`](quickstart-trial.md), diisi maintainer.
- `docker compose up` (Jalur A) diuji di CI oleh `scripts/compose-smoke.sh` (workflow `compose.yml`, P3-G2): build image,
  `/api/health`, superuser lewat CLI di container, collection + record lewat API, `down -v`. Temuan yang diperbaiki:
  folder `./migrations` milik uid selain 1000 (runner CI = 1001) membuat penulisan file migrasi gagal
  "permission denied" (hanya dicatat di log, API tetap 200); compose kini menerima `KANCIL_UID`/`KANCIL_GID`.
  Service `kancil` mendapat healthcheck readiness.
