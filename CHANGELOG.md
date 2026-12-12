# Changelog

Semua perubahan penting proyek ini dicatat di sini. Format mengikuti
[Keep a Changelog](https://keepachangelog.com/id-ID/1.1.0/) dan proyek ini memakai
[Semantic Versioning](https://semver.org/lang/id/).

Tidak ada tag v0.1 sampai v0.4 yang terpisah. Rilis pertama yang diterbitkan adalah **v0.5.0**,
yang merangkum seluruh isi v0.1 sampai v0.5. Isinya disusun dari riwayat git `develop` dan
dokumen [plan 3](docs/plans/plan-3.md). Bagian `[0.5.0]` dibaca oleh
`.github/scripts/release-notes.sh` untuk catatan GitHub Release; jangan ubah format judulnya.

## [Unreleased]

## [0.5.0] - 2026-12-12

**Rilis pertama KancilBase, dinyatakan siap production.** Rilis ini merangkum seluruh isi v0.1 sampai v0.5
(tidak pernah ada tag terpisah) dan pekerjaan plan 3: berkas open source dan CI, pengerasan backend, admin UI
yang tersambung ke API, benchmark dan gate rilis, JS SDK, situs dokumentasi (dibaca di folder `site/`, tidak
di-hosting), serta pipeline rilis.

**Baca bagian [Breaking](#breaking) sebelum memperbarui dari build `develop` sebelumnya.**

Artefak rilis: binary `kancil` untuk linux/darwin (amd64, arm64) dan windows (amd64) dengan checksum dan SBOM,
image `ghcr.io/ramdhannp/kancilbase:v0.5.0` (amd64 + arm64), dan paket npm `kancilbase@0.5.0`.

### Ditambahkan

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

#### Fase A: fondasi open source dan CI
- Berkas open source: `LICENSE` (MIT), `README.md` dan `README.id.md`, `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `SECURITY.md`, `CHANGELOG.md`, serta template issue dan PR (P3-A1).
- CI Go: gofmt, `go vet`, golangci-lint, govulncheck, dan `go test` terhadap PostgreSQL 14 dan 17 (P3-A2).
- CI UI: typecheck, build, anggaran admin UI ≤ 1,5 MB gzip, dan pemeriksaan `internal/webui/dist` sama dengan hasil build (P3-A3).
- CI build matrix 5 platform dan gerbang ukuran binary (< 30 MB; kenaikan > 10% memblokir) (P3-A4).
- `scripts/build.sh` (satu-satunya definisi flag rilis), admin UI tertanam sebagai gzip, dan build tag `noesbuild` untuk build minimal tanpa TypeScript; binary linux/amd64 dengan UI tertanam ±27,5 MB (P3-A5, `docs/binary-size.md`).

#### Fase B: pengerasan backend production
- Job housekeeping: tabel auth (sesi, token, oauth state, sesi dan token yatim), `_realtime_outbox` per TTL (`KANCIL_REALTIME_OUTBOX_TTL`, bawaan 5 menit) dengan watermark replay, baris `_cron_runs` yatim, dan retensi `_logs` (bawaan 30 hari) lewat `GET/PATCH /api/admin/settings/logs`; interval `KANCIL_HOUSEKEEPING_INTERVAL` (P3-B1 sampai B3).
- `DELETE /api/files/{id}`; opsi field `file`: `public` (akses tanpa token, `ETag`, `Cache-Control` publik) dan `maxFiles > 1` lewat `_record_files` (P3-B4 sampai B6).
- `KANCIL_TRUSTED_PROXIES` (IP dan skema klien di belakang proxy tepercaya) dan CORS lewat `KANCIL_CORS_ORIGINS` (bawaan mati; `/api/admin/*` tidak pernah diberi header CORS) (P3-B7, B8).
- Pencatatan request ke `_logs` (asinkron, antrean terbatas) dan `GET /api/admin/logs`; `GET /api/metrics` (Prometheus, opt-in lewat `KANCIL_METRICS_TOKEN`); readiness terpisah dari liveness (`/api/health/ready`) (P3-B9, B10).
- Pengerasan auth: `KANCIL_SETUP_TOKEN` untuk setup di production, kebijakan password bersama, superuser mengganti password/email sendiri lewat `PATCH /api/admin/me`; verifikasi email kini memicu hook dan event realtime (P3-B11, B12).
- Plugin: konfigurasi non-rahasia lewat `PATCH /api/admin/plugins/{name}/config`, endpoint log pembayaran dan OTP dengan paginasi server dan nomor tersamar (P3-B14, B15).
- Endpoint admin untuk UI: `GET /api/admin/migrations`, `GET /api/admin/files`, `GET /api/admin/overview` (P3-B16 sampai B18).

#### Fase C: admin UI tersambung ke API
- Klien HTTP admin dengan refresh berotasi; alur setup, login superuser, OAuth2, menu sesi, dan logout; halaman akun publik (verifikasi email dan reset password) (P3-C1 sampai C3).
- Collections, field, record, aturan akses (validasi, riwayat, audit, simulasi), API Explorer dan Access Tester, migrasi (pratinjau, jalankan, snapshot, drift), JS hooks dan cron, realtime (EventSource sungguhan), plugin, berkas dan media, akses admin, Beranda dan Mulai cepat, semuanya memakai API server (P3-C4 sampai C14).
- Halaman baru Settings, Users, dan Logs (P3-C15 sampai C17).
- Lapisan data tiruan dihapus dari bundle production; tes e2e Playwright terhadap server sungguhan di CI (P3-C18).

#### Fase D: performa, skala, dan gate rilis
- Benchmark `bench/` (RAM idle, ukuran binary, startup, latency list, throughput baca, unggah 5 MB) dan hasilnya di `bench/RESULTS.md` (P3-D1).
- Uji beban realtime 1.000 koneksi SSE @ 50 event/detik dan throughput write dengan/tanpa subscriber (P3-D2).
- Uji multi-instance: 2 instance + nginx + Postgres + server S3 di CI (workflow `Multi-instance`) (P3-D3).
- Gate rilis otomatis (ukuran binary, startup, RAM idle, ukuran UI gzip) untuk PR ke `main` dan tag; ambang di `.github/release-gate.env` (P3-D4).

#### Fase E: JS SDK `kancilbase`
- Paket `sdk/js` (TypeScript, ESM + CJS + d.ts, tanpa dependensi runtime) dengan modul auth (password, refresh berotasi, OAuth2, verifikasi/reset, penyimpanan token), records (CRUD, list berhalaman, pembangun filter aman, expand, fields, error bertipe), realtime (sambung ulang + `Last-Event-ID`, Node dan peramban), dan berkas (upload, URL berkas, hapus) (P3-E1 sampai E5).
- Tes integrasi terhadap server sungguhan dan workflow `sdk-publish.yml` yang menerbitkan ke npm saat tag `v*` (membutuhkan secret `NPM_TOKEN`) (P3-E6).

#### Fase F: dokumentasi dan contoh
- Situs VitePress `site/` (EN + ID) dengan panduan (quickstart, collections, rules, auth, berkas, hooks, realtime, plugin, SDK, CLI) dan panduan production (referensi env lengkap, Docker, migrasi saat deploy, multi-instance, backup/restore, checklist keamanan). Pemeriksa kelengkapan terjemahan EN ↔ ID dan pemeriksa referensi env berjalan di CI (P3-F1 sampai F4).
- `examples/notes`: aplikasi Vite + SDK `kancilbase` (login, catatan milik sendiri dengan rule `owner = @request.auth.id`, realtime, lampiran berkas), migrasi contoh, uji e2e Playwright, workflow `examples.yml`, dan GIF demo di README (P3-F5).
- `bench/compare/` + `bench/cmd/comparebench`: benchmark pembanding KancilBase vs PocketBase vs Supabase (list, create, login, realtime ringan, memori) yang bisa direproduksi, workflow manual `bench-compare.yml`, dan hasil apa adanya di `bench/COMPARE.md` (KancilBase dan PocketBase terukur; Supabase belum terukur, skrip dan compose siap) (P3-F6).

#### Fase G: rilis
- `.goreleaser.yaml` + `release.yml`: pada tag `v*`, setelah gate rilis lulus, GoReleaser membangun binary 5 platform tanpa CGO dengan UI tertanam (flag sama dengan `scripts/build.sh`), arsip + `checksums.txt` + SBOM, GitHub Release dengan catatan dari CHANGELOG, dan image multi-arch (amd64 + arm64) `ghcr.io/ramdhannp/kancilbase` (tag versi + `latest`). PR yang menyentuh berkas rilis menjalankan snapshot tanpa publish dan memeriksa bahwa binary-nya identik dengan `scripts/build.sh` (P3-G1).
- `kancil version` menampilkan versi, commit, dan tanggal build (`-ldflags` dari `scripts/build.sh` dan GoReleaser; tanpa ldflags memakai info VCS Go).
- `compose.yml` + `scripts/compose-smoke.sh`: `docker compose up -d --build`, tunggu `/api/health`, superuser lewat CLI di container, collection + record lewat API, `docker compose down -v`, dijalankan di CI (P3-G2).
- Audit keamanan pra-rilis OWASP API Top 10 per endpoint, di `docs/security-audit-v0.5.md` (P3-G3); fuzz `FuzzCompileClientFilter` untuk filter dari klien.
- `scripts/quickstart-smoke.sh` + workflow `Quickstart` (uji quickstart mesin bersih < 5 menit) dan formulir uji untuk 3 developer baru di `docs/quickstart-trial.md` (P3-G4).

### Diubah
- Situs dokumentasi (`site/`) tidak di-hosting di GitHub Pages (keputusan maintainer): workflow `site.yml` hanya memeriksa env-docs, terjemahan EN ↔ ID, dan build tanpa tautan rusak. Dokumentasi dibaca di folder `site/` atau dijalankan lokal dengan `cd site && npm ci && npm run dev`.
- Format respons error diseragamkan untuk 404/405, 413, body ganda, dan panic; respons membuang rahasia internal dan menambahkan header keamanan.
- Build rilis memakai `scripts/build.sh` (`-trimpath`, `-s -w`, `CGO_ENABLED=0`, tag `nethttpomithttp2`): server melayani HTTP/1.1 saja. `go build ./cmd/kancil` biasa tetap jalan, ±2,5 MB lebih besar.
- Replay realtime lewat `Last-Event-ID` dibatasi jendela TTL outbox (bawaan 5 menit, `KANCIL_REALTIME_OUTBOX_TTL`). Klien yang tersambung ulang lebih lama dari itu (atau tertinggal lebih dari 1000 event) menerima event `reset` dan harus memuat ulang datanya.
- Housekeeping berjalan otomatis di `serve` dan `dev`: `_logs` yang lebih tua dari 30 hari (bawaan) dihapus. Ubah dengan `PATCH /api/admin/settings/logs` (`retentionDays`; `0` = simpan selamanya).
- Verifikasi email kini lewat jalur update record, sehingga hook `before`/`after update` (berjalan dalam konteks sistem) dan event realtime `update` ikut terpicu (P3-B12).
- `docker-compose.yml`: healthcheck readiness untuk service `kancil`, dan `KANCIL_UID`/`KANCIL_GID` supaya folder `./migrations` milik uid selain 1000 tetap bisa ditulis container.
- `release-gate.yml` tidak lagi punya trigger tag sendiri; pada tag ia dipanggil dari `release.yml`.
- Toolchain Go naik ke **1.27** (`go.mod`, Dockerfile, CI); lihat **Breaking**.

### Breaking
Tidak ada yang pernah dirilis sebelum v0.5.0, jadi daftar ini berlaku untuk siapa pun yang sudah menjalankan build `develop` sebelumnya. Pemasang baru tidak terdampak.

- **Go 1.27 untuk membangun dari sumber.** `go.mod` mensyaratkan `go 1.27.0` (toolchain `go1.27.5`); membangun dengan Go 1.25 atau 1.26 (dan `GOTOOLCHAIN=local`) kini gagal. Pengguna binary dan image rilis tidak terdampak. Alasannya: toolchain Go 1.25 tidak punya patch untuk 17 celah pustaka standar yang terjangkau kode kita (temuan audit F-01, #265).
- **`oldPassword` wajib saat mengganti password atau email akun auth.** `PATCH /api/collections/{auth}/records/{id}` oleh non-superuser yang mengubah `password`, atau `email` ke alamat lain, kini wajib menyertakan `oldPassword` (password akun saat ini). Tanpa atau salah → `400` dengan galat per field `oldPassword`; percobaan salah memakai pembatas laju login dan setelah batas → `429`. Email yang sama (beda huruf besar-kecil saja), field lain, superuser, dan reset lewat email tidak terkena aturan ini. Pemanggil non-pemilik yang lolos rule kustom tetap butuh password akun target. `oldPassword` tidak pernah disimpan, dikembalikan, atau dicatat. JS SDK: `update()` menerima `oldPassword` (tipe `AuthCredentialUpdate`). Klien yang mengganti password/email tanpa `oldPassword` harus diperbarui (temuan audit F-04, #266).
- **Password minimal 10 karakter** (sebelumnya 8), berlaku sama untuk pengguna dan superuser (pendaftaran, setup, ganti, dan reset). Password yang sudah tersimpan tetap bisa masuk; yang baru ditolak bila kurang dari 10 karakter, mengandung email, atau ada di daftar password umum (P3-B11).
- **Rahasia plugin hanya dari variabel lingkungan** `KANCIL_PLUGIN_<PLUGIN>_<KEY>` (Midtrans `server_key`, Xendit `secret_key` dan `callback_token`, OTP WhatsApp `api_key`). Nilai rahasia lama di `_plugins.config` dihapus otomatis saat server start (dengan peringatan log tanpa nilai): **isi variabel lingkungannya sebelum upgrade** agar plugin tetap aktif. Setelan non-rahasia diubah lewat `PATCH /api/admin/plugins/{name}/config`, yang menolak kunci rahasia (P3-B14).
- **Checkout Midtrans dan Xendit tanpa `amount_source` ditolak `503` `payment_not_configured`.** Setel `amount_source=collection` (nominal dibaca server dari record pesanan lewat `order_collection` dan `order_amount_field`; untuk production) atau `amount_source=client` (hanya di `KANCIL_ENV=dev`). Callback juga dibatasi laju per IP klien dan Xendit memverifikasi ulang status invoice ke penyedia (P3-B13).

### Keamanan
- Access token yang dicuri tidak lagi cukup untuk mengambil alih akun pengguna: ganti password/email butuh password saat ini (F-04, #266; lihat **Breaking**).
- Toolchain Go 1.27.5 menutup 17 celah pustaka standar yang terjangkau kode kita (F-01, #265). Job govulncheck di CI dipatok ke toolchain di `go.mod`, jadi tidak lagi hijau palsu karena beralih diam-diam ke Go yang lebih baru.
- Mengganti email akun auth menurunkan `verified` (F-02); admin UI mengirim `X-Frame-Options: DENY` dan `frame-ancestors 'none'` (F-03).
- Rahasia internal disaring dari respons dan log; batas laju login per IP; callback pembayaran dibatasi laju.
- `KANCIL_SETUP_TOKEN` (opsional, minimal 16 karakter) melindungi `POST /api/admin/setup`; startup production tanpa superuser dan tanpa token mencetak peringatan. Superuser mengganti password/email sendiri lewat `PATCH /api/admin/me` (P3-B11).
- Rule `view` yang membaca field `hidden` hanya berlaku untuk superuser; nilai field `hidden` dibuang dari outbox saat skema berubah.
- Audit pra-rilis OWASP API Top 10 (2023) per endpoint, fuzz parser rule/filter (22,5 juta dan 19,0 juta eksekusi tanpa panic), dan `npm audit` bersih di `ui`, `sdk/js`, dan `examples/notes`. Rincian, temuan F-01 sampai F-08, dan risiko yang diterima ada di [`docs/security-audit-v0.5.md`](docs/security-audit-v0.5.md).

### Diperbaiki
- `docker-compose.yml`: penulisan file migrasi gagal "permission denied" tanpa error di API bila folder `./migrations` milik uid selain 1000 (kini ada `KANCIL_UID`/`KANCIL_GID`).
- Peringatan startup collection menyebut `kancil migrate status` (bukan `preview`), dan banner `kancil dev` serta halaman Mulai cepat disamakan dengan panduan quickstart.
- Tes yang tidak stabil (startup `serve` yang membatalkan di tengah migrasi sistem, hot reload hooks, scheduler) dibuat deterministik.

### Diketahui
Tidak ada yang menghalangi rilis; ketiganya dilacak sebagai issue backlog.
- Overhead outbox realtime pada throughput write ±22,5% pada beban sintetis, di atas target 10% ([#247](https://github.com/Ramdhannp/kancilbase/issues/247)). Tidak ada optimasi yang aman; analisis dan opsi ada di `bench/RESULTS.md`.
- Validator rule memberi peringatan palsu "tidak pernah lolos" untuk `@request.body.x = @request.auth.id` ([#255](https://github.com/Ramdhannp/kancilbase/issues/255)).
- Mode dev: gagal menulis file migrasi tidak dilaporkan, API tetap `200` ([#267](https://github.com/Ramdhannp/kancilbase/issues/267)).
- Batas laju login dihitung per instance, bukan global; pendaftaran publik dan hashing password tanpa batas laju bawaan (F-05 di audit; didokumentasikan di `site/production/multi-instance.md` dan `site/production/security.md`). Pasang pembatas di load balancer bila perlu.
- Benchmark Supabase di `bench/COMPARE.md` belum terukur; workflow Benchmark dan Realtime (`workflow_dispatch`) baru bisa dijalankan dari `main` setelah rilis.

[Unreleased]: https://github.com/Ramdhannp/kancilbase/compare/v0.5.0...develop
[0.5.0]: https://github.com/Ramdhannp/kancilbase/releases/tag/v0.5.0
