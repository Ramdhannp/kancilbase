# Changelog

Semua perubahan penting proyek ini dicatat di sini. Format mengikuti
[Keep a Changelog](https://keepachangelog.com/id-ID/1.1.0/) dan proyek ini memakai
[Semantic Versioning](https://semver.org/lang/id/).

Tidak ada tag v0.1 sampai v0.4 yang terpisah. Rilis pertama yang diterbitkan adalah **v0.5.0**,
yang merangkum seluruh isi di bawah. Bagian *Unreleased* disusun dari riwayat git `develop` dan
dokumen [plan 3](docs/plans/plan-3.md); isinya dipindah ke bagian `[0.5.0]` saat rilis.

## [Unreleased]

Menuju **v0.5.0** (siap production). Pekerjaan plan 3: berkas open source dan CI, pengerasan
backend, admin UI tersambung ke API, benchmark, JS SDK, situs dokumentasi, dan pipeline rilis.

### Ditambahkan

#### Uji compose di CI (P3-G2)
- `compose.yml` + `scripts/compose-smoke.sh`: `docker compose up -d --build`, tunggu `/api/health`, superuser lewat CLI di container, collection + record lewat API, `docker compose down -v` (tanpa MinIO; image dasar ditarik dengan ulang karena Docker Hub kadang 5xx).
- `docker-compose.yml`: healthcheck readiness untuk service `kancil`, dan `KANCIL_UID`/`KANCIL_GID` supaya folder `./migrations` milik uid selain 1000 tetap bisa ditulis container (sebelumnya penulisan migrasi gagal "permission denied" tanpa error di API).

#### Pipeline rilis (P3-G1)
- `.goreleaser.yaml` + `release.yml`: pada tag `v*`, setelah gate rilis lulus, GoReleaser membangun binary 5 platform tanpa CGO dengan UI tertanam (flag sama dengan `scripts/build.sh`), arsip + `checksums.txt` + SBOM, GitHub Release dengan catatan dari CHANGELOG, dan image multi-arch (amd64 + arm64) `ghcr.io/ramdhannp/kancilbase` (tag versi + `latest`). PR yang menyentuh berkas rilis menjalankan snapshot tanpa publish dan memeriksa bahwa binary-nya identik dengan `scripts/build.sh`.
- `kancil version` kini menampilkan versi, commit, dan tanggal build (`-ldflags` dari `scripts/build.sh` dan GoReleaser; tanpa ldflags memakai info VCS Go).
- `release-gate.yml` tidak lagi punya trigger tag sendiri; pada tag ia dipanggil dari `release.yml`.

#### Contoh aplikasi (P3-F5)
- `examples/notes`: aplikasi Vite + SDK `kancilbase` (login, catatan milik sendiri dengan rule `owner = @request.auth.id`, realtime, lampiran berkas), migrasi contoh, uji e2e Playwright, workflow `examples.yml`, dan GIF demo di README.

#### Benchmark pembanding (P3-F6)
- `bench/compare/` + `bench/cmd/comparebench`: benchmark pembanding KancilBase vs PocketBase vs Supabase (list, create, login, realtime ringan, memori) yang bisa direproduksi, workflow manual `bench-compare.yml`, dan hasil apa adanya di `bench/COMPARE.md` (KancilBase dan PocketBase terukur; Supabase belum terukur, skrip dan compose siap).

#### Cakupan v0.1: inti backend
- CLI `kancil`: `serve`, `dev`, `migrate` (`up`, `down`, `status`, `snapshot`), `superuser create`, `version`, dengan bantuan `--help` per perintah.
- `kancil dev` menyalakan Postgres 16 lokal otomatis (diunduh sekali ke `~/.kancilbase`, data proyek di `kb_data`) bila `DATABASE_URL` kosong, menerapkan migrasi tertunda, dan mencetak alamat admin UI dan API.
- Collection dan field bertipe, metadata skema, ubah tipe field yang aman, dan relasi dengan `expand` (termasuk relasi balik `<collection>_via_<field>`).
- REST CRUD record dengan filter, sort, `expand`, `fields`, dan paginasi `page`/`perPage`; format error baku `{code, message, data}`.
- Aturan akses per operasi (AST dikompilasi menjadi SQL berparameter), riwayat perubahan rule, dan peringatan untuk rule publik.
- Autentikasi email/password, JWT dengan refresh token berotasi, logout, pengelolaan sesi, dan batas laju login.
- Migrasi DDL + metadata dengan checksum, deteksi drift, advisory lock, pratinjau dampak, riwayat, dan kunci perubahan skema di production.
- Mode `dev` dan `production` (`KANCIL_ENV`), Dockerfile multi-tahap, dan `docker-compose.yml` (aplikasi + Postgres + migrasi).
- Admin UI React yang tertanam di binary dan disajikan di `/_/`.

#### Cakupan v0.2: berkas dan email
- Tabel `_files`, `_file_chunks`, `_record_files`; driver penyimpanan lokal, PostgreSQL, dan S3.
- `POST /api/files`, `GET /api/files/{id}`, `GET /api/files/{id}/url` (URL bertanda tangan), batas ukuran, deteksi jenis, kuota, dan job pembersih berkas.
- SMTP (`internal/mailer`), verifikasi email, dan reset password.

#### Cakupan v0.3: hooks dan realtime
- JS hooks (goja + esbuild) di `kb_hooks/`: hook before/after record dalam transaksi yang sama, `routerAdd`, `cronAdd`, TypeScript, hot reload, dan log eksekusi.
- Realtime SSE dengan `_realtime_outbox`, `LISTEN/NOTIFY` yang dikirim setelah COMMIT, replay lewat `Last-Event-ID`, evaluator rule di memori (diuji diferensial terhadap SQL), batas koneksi dan topik. Field `hidden` tidak pernah keluar.

#### Cakupan v0.4 (sebagian): identitas
- Login OAuth2 Google dan GitHub dengan PKCE.
- Pengelolaan superuser (dengan penjaga superuser terakhir) dan sesi lewat API, setup superuser pertama (`POST /api/admin/setup`).

#### Cakupan v0.5 (sebagian): plugin
- Sistem plugin Go (hook, route, job, siklus hidup) dengan tabel `_plugins`, log OTP dan pembayaran.
- Plugin resmi Midtrans, Xendit, dan OTP WhatsApp.

#### Plan 3 (sedang berjalan)
- Berkas open source: `LICENSE` (MIT), `README.md` dan `README.id.md`, `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `SECURITY.md`, `CHANGELOG.md`, serta template issue dan PR (P3-A1).

### Diubah
- Situs dokumentasi (`site/`) tidak di-hosting di GitHub Pages (keputusan maintainer): workflow `site.yml` tidak lagi punya langkah deploy dan hanya memeriksa env-docs, terjemahan EN ↔ ID, dan build tanpa tautan rusak. Dokumentasi dibaca di folder `site/` atau dijalankan lokal dengan `cd site && npm ci && npm run dev`.
- Format respons error diseragamkan untuk 404/405, 413, body ganda, dan panic; respons membuang rahasia internal dan menambahkan header keamanan.

- **Breaking:** panjang minimal password naik dari 8 menjadi 10 karakter, berlaku sama untuk pengguna dan superuser (pendaftaran, setup, ganti, dan reset). Password yang sudah tersimpan tetap bisa masuk; yang baru ditolak bila kurang dari 10 karakter, mengandung email, atau ada di daftar password umum (P3-B11).
- **Breaking:** rahasia plugin (Midtrans `server_key`, Xendit `secret_key` dan `callback_token`, OTP WhatsApp `api_key`) hanya dibaca dari variabel lingkungan `KANCIL_PLUGIN_<PLUGIN>_<KEY>`. Nilai rahasia lama yang tersimpan di `_plugins.config` dihapus otomatis saat server start (dengan peringatan log tanpa nilai); isi variabel lingkungannya sebelum upgrade agar plugin tetap aktif. Setelan non-rahasia diubah lewat `PATCH /api/admin/plugins/{name}/config` (P3-B14).
- **Breaking:** checkout plugin pembayaran (Midtrans dan Xendit) tanpa setelan `amount_source` kini ditolak **503** `payment_not_configured`. Setel `amount_source=collection` (nominal dibaca server dari record pesanan lewat `order_collection` dan `order_amount_field`; untuk production) atau `amount_source=client` (hanya di `KANCIL_ENV=dev`). Callback juga dibatasi laju per IP klien dan Xendit memverifikasi ulang status invoice ke penyedia (P3-B13).
- **Breaking:** mengganti `password`, atau mengganti `email` ke alamat lain, pada record collection auth lewat `PATCH /api/collections/{auth}/records/{id}` kini wajib menyertakan `oldPassword` (password akun saat ini) bila pemanggilnya bukan superuser. Tanpa atau salah → `400` dengan galat per field `oldPassword`; percobaan salah memakai pembatas laju login dan setelah batas → `429`. Email yang sama (beda huruf besar-kecil saja), field lain, dan superuser tidak terkena aturan ini. Pemanggil non-pemilik yang lolos rule kustom tetap butuh password akun target. `oldPassword` tidak pernah disimpan, dikembalikan, atau dicatat. JS SDK: `update()` menerima `oldPassword` (tipe `AuthCredentialUpdate`). Klien yang mengganti password/email tanpa `oldPassword` harus diperbarui; reset lewat email tidak berubah (temuan audit F-04, #266).

### Keamanan
- Access token yang dicuri tidak lagi cukup untuk mengambil alih akun pengguna: ganti password/email butuh password saat ini (F-04, #266; lihat **Breaking** di atas).
- Rahasia internal disaring dari respons dan log; batas laju login per IP.
- `KANCIL_SETUP_TOKEN` (opsional, minimal 16 karakter) melindungi `POST /api/admin/setup`; startup production tanpa superuser dan tanpa token mencetak peringatan. Superuser mengganti password/email sendiri lewat `PATCH /api/admin/me` (P3-B11).
- Rule `view` yang membaca field `hidden` hanya berlaku untuk superuser; nilai field `hidden` dibuang dari outbox saat skema berubah.

### Diketahui
- Admin UI masih memakai data tiruan dan belum tersambung ke API server (dikerjakan di Fase C plan 3).
- Belum ada CORS, dukungan `X-Forwarded-For` dari proxy tepercaya, `DELETE /api/files/{id}`, housekeeping tabel auth, dan JS SDK (dikerjakan di plan 3).

[Unreleased]: https://github.com/Ramdhannp/kancilbase/commits/develop
