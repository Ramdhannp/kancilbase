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

## Temuan terbuka

- **Admin UI masih memakai data tiruan.** Halaman (login, setup, collections, rules, migrasi,
  hooks) dibangun frontend-first di atas `ui/src/lib/*` dan `ui/src/data/*` yang belum
  memanggil API server. Akibatnya instalasi baru menampilkan halaman login tiruan, bukan halaman
  setup, dan perubahan dari UI tidak sampai ke database. Langkah 4–6 panduan saat ini hanya
  bisa dilakukan lewat API/CLI. Perlu task lanjutan: sambungkan lapisan data UI ke endpoint
  `/api/admin/*` dan `/api/collections/*`.
- `docker compose up` perlu diuji di mesin dengan Docker (build image tiga tahap + compose).
