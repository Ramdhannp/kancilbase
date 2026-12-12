# PRD Plan 3 — KancilBase siap production (rilis v0.5.0)

**KancilBase** — BaaS open source paling ringan berbasis PostgreSQL. *"Cilik, irit, lincah."*

Dokumen ini melanjutkan PRD utama (Revisi 5) dan PRD Plan 2 (berkas & media + SMTP). Bila ada
perbedaan untuk lingkup plan 3, dokumen ini yang berlaku. Task siap dikerjakan ada di GitHub
issue berlabel `plan-3` + `ready for agent`.

---

## 1. Kondisi awal (per 2026-12-09, branch `develop` @ `6606ddb`)

Sudah ada di `develop` (plan 1 dan plan 2 selesai):

- **v0.1**: CLI `kancil` (serve, dev, migrate up/down/snapshot, superuser, version), collections
  dan field, REST CRUD + filter/sort/expand/fields, auth email/password + JWT + refresh, access
  rules (AST → SQL berparameter), migrasi DDL + metadata dengan checksum/drift/advisory lock,
  mode dev/production, `kancil dev` dengan Postgres lokal, Dockerfile + docker-compose.
- **v0.2**: `_files`, `_file_chunks`, `_record_files`; driver lokal, Postgres, dan S3;
  `POST /api/files`, `GET /api/files/{id}`, `GET /api/files/{id}/url`; job pembersih berkas;
  SMTP (`internal/mailer`), verifikasi email, reset password.
- **v0.3**: JS hooks (goja + esbuild, hot reload), `routerAdd`, `cronAdd`, realtime SSE dengan
  `_realtime_outbox`, LISTEN/NOTIFY, evaluator rule di memori + differential test.
- **v0.4 (sebagian)**: OAuth2 Google/GitHub, pengelolaan superuser dan sesi (API).
- **v0.5 (sebagian)**: sistem plugin (hook, route, job, lifecycle) + plugin Midtrans, Xendit,
  OTP WhatsApp.

Celah yang membuat proyek **belum siap production**:

| Area | Celah |
|---|---|
| Admin UI | Seluruh halaman masih memakai data tiruan (`ui/src/data/*`, `ui/src/lib/mockServer.ts`); tidak ada satu pun panggilan HTTP ke server. Instalasi baru tidak bisa dikelola dari UI. Menu Users, Logs, Settings masih "segera". |
| Housekeeping (FR-19) | Tidak ada job berkala untuk `_sessions`/`_auth_tokens`/`_oauth_states` kedaluwarsa, sesi yatim, `_realtime_outbox` lewat TTL, retensi `_logs`, maupun baris `_cron_runs` berstatus `running` yang yatim setelah crash. |
| Berkas | `DELETE /api/files/{id}` (V02-16) belum ada; opsi field `public` dan `maxFiles > 1` belum ada di schema walau tabel `_record_files` sudah ada. |
| Jaringan | Tidak ada CORS (SDK dari origin lain tidak bisa memanggil API); IP klien di belakang load balancer tidak terbaca (`X-Forwarded-For` tidak dipercaya sama sekali), sehingga rate limit per IP menyatukan semua klien. |
| Observability | Request penting belum dicatat ke `_logs` (V04-02), belum ada endpoint baca log, belum ada `/api/metrics`. |
| Plugin | Nominal pembayaran Midtrans/Xendit dipercaya dari permintaan klien; rahasia plugin boleh masuk `_plugins.config` tanpa enkripsi; belum ada endpoint konfigurasi dan log plugin. |
| Endpoint admin yang dibutuhkan UI | Belum ada: riwayat migrasi (`GET /api/admin/migrations`), daftar berkas admin, ringkasan instance, log plugin, konfigurasi plugin. |
| Repo & CI | Belum ada LICENSE, README root, CONTRIBUTING/SECURITY/CHANGELOG, GitHub Actions (lint, test Postgres 14 + terbaru, build matrix, gate ukuran), pipeline rilis. `main` tertinggal 132 commit dari `develop`. |
| Performa & skala | Belum ada benchmark k6, uji beban realtime (V03-10), uji multi-instance (V04-04), gate rilis otomatis. |
| SDK & dokumentasi | Belum ada JS SDK, situs dokumentasi EN/ID, aplikasi contoh, benchmark pembanding. |

## 2. Tujuan plan 3

1. **Siap production**: satu instalasi baru bisa disiapkan, dikelola, dipantau, dan di-scale
   tanpa menyentuh database secara manual.
2. **Semua target metrik PRD 1.3 diukur otomatis** dan menjadi gate rilis.
3. **Rilis `v0.5.0`** (binary 5 platform + image Docker multi-arch + paket npm `kancilbase` +
   situs dokumentasi), `main` sinkron dengan `develop`.

## 3. Keputusan plan 3

| Topik | Keputusan |
|---|---|
| Versi rilis | Rilis akhir plan 3 = **`v0.5.0`**, dinyatakan siap production. Tidak ada tag v0.2–v0.4 terpisah; CHANGELOG merangkum isi v0.1–v0.5. Label "belum siap production" dihapus. |
| Rahasia plugin | **Hanya dari environment variable** (`KANCIL_PLUGIN_<NAMA>_<KUNCI>`), sesuai PRD 6.1. `_plugins.config` hanya menyimpan setelan non-rahasia. API menolak menyimpan kunci rahasia; nilai rahasia lama di database dipindahkan oleh migrasi dengan peringatan startup. UI menampilkan status "terisi dari env" dan nama variabelnya, tanpa kolom isian. |
| Lokasi SDK & docs | **Monorepo**: `sdk/js` (npm `kancilbase`, TypeScript, ESM + CJS) dan `site/` (VitePress, EN + ID; tidak di-hosting, dibaca di repo atau dijalankan lokal), satu CI. |
| Data tiruan UI | Dihapus dari bundle production. Fixture boleh tetap ada khusus tes. |
| Nominal pembayaran | Default **ditolak** bila plugin tidak dikonfigurasi dengan sumber harga server (resolver dari collection pesanan). Mode "percayai nominal klien" hanya lewat setelan eksplisit dan hanya di `KANCIL_ENV=dev`. |
| CORS | Default mati (same-origin). `KANCIL_CORS_ORIGINS` berisi daftar origin yang diizinkan; `*` hanya tanpa kredensial. `/api/admin/*` tidak pernah diberi header CORS. |
| Proxy tepercaya | `KANCIL_TRUSTED_PROXIES` (daftar CIDR). `X-Forwarded-For`/`X-Forwarded-Proto` hanya dibaca bila koneksi langsung datang dari CIDR itu. Tanpa setelan, perilaku lama dipertahankan. |
| Ukuran binary | Batas **30 MB desimal** (30.000.000 byte) untuk binary rilis linux/amd64 dengan UI tertanam; target kerja ≈ 27 MB (P3-A5; ±27,1 MB diterima, pgx sengaja tidak memakai `-l`) agar fase berikutnya punya ruang. Build rilis dibuat lewat `scripts/build.sh`; build tag `noesbuild` (tanpa TypeScript) hanya sebagai build minimal opsional. Lihat `docs/binary-size.md`. |
| Branch | Semua PR plan 3 ke `develop`. `main` hanya diperbarui lewat PR rilis. |

## 4. Fase & task

Urutan pengerjaan mengikuti fase. Dalam satu fase, task boleh paralel kecuali ada dependensi
yang ditulis di issue.

### Fase A — Fondasi open source & CI (`infra`)
- `P3-A1` LICENSE MIT, README root, CONTRIBUTING, CODE_OF_CONDUCT, SECURITY, CHANGELOG, template issue/PR.
- `P3-A2` CI Go: gofmt, go vet, golangci-lint, govulncheck, `go test` terhadap Postgres 14 dan 17.
- `P3-A3` CI UI: typecheck, build, anggaran ≤ 1,5 MB gzip, cek `internal/webui/dist` sama dengan hasil build.
- `P3-A4` CI build matrix 5 platform + gate ukuran binary (< 30 MB, regresi > 10% memblokir).
- `P3-A5` Kurangi ukuran binary: UI tertanam gzip, `scripts/build.sh` (flag penghemat ukuran), build tag `noesbuild`; target linux/amd64 rilis ≈ 27 MB. Rincian: `docs/binary-size.md`.

### Fase B — Pengerasan backend production (`backend`)
- `P3-B1` Job housekeeping tabel auth: sesi kedaluwarsa/dicabut, token, oauth state, sesi & token yatim.
- `P3-B2` Job housekeeping `_realtime_outbox` (TTL) dan `_cron_runs` `running` yatim.
- `P3-B3` Retensi `_logs` yang bisa diatur (`logs.retention_days`) + job.
- `P3-B4` `DELETE /api/files/{id}` (V02-16).
- `P3-B5` Opsi field `file`: `public` (akses tanpa token + `ETag`/`Cache-Control`).
- `P3-B6` Opsi field `file`: `maxFiles > 1` lewat `_record_files`.
- `P3-B7` Proxy tepercaya (`KANCIL_TRUSTED_PROXIES`) untuk IP klien dan skema.
- `P3-B8` CORS (`KANCIL_CORS_ORIGINS`).
- `P3-B9` Pencatatan request ke `_logs` + `GET /api/admin/logs` (V04-02).
- `P3-B10` `/api/metrics` (Prometheus, opt-in) + readiness terpisah dari liveness.
- `P3-B11` Pengerasan auth: token setup opsional di production, kebijakan password pendaftaran, superuser ubah password/email sendiri.
- `P3-B12` Verifikasi email memicu hook dan event realtime.
- `P3-B13` Plugin pembayaran: nominal dari sumber server, pembatasan laju callback, verifikasi ulang status ke penyedia.
- `P3-B14` Rahasia plugin hanya dari env + `PATCH /api/admin/plugins/{name}/config` untuk setelan non-rahasia.
- `P3-B15` Endpoint log plugin (`/api/admin/plugins/logs/payments`, `/otp`) dengan paginasi server dan nomor tersamar.
- `P3-B16` `GET /api/admin/migrations` (riwayat + status per file).
- `P3-B17` `GET /api/admin/files` (daftar berkas admin) + hapus oleh superuser.
- `P3-B18` `GET /api/admin/overview` (ringkasan instance untuk Beranda & Mulai cepat).

### Fase C — Admin UI tersambung ke API (`frontend`)
- `P3-C1` Klien HTTP admin: token, refresh berotasi, format error baku, proxy dev Vite.
- `P3-C2` Alur masuk admin: status setup, setup pertama, login superuser, OAuth2, menu sesi, logout.
- `P3-C3` Halaman akun publik: verifikasi email & reset password ke endpoint confirm.
- `P3-C4` Collections & field ke `/api/admin/collections*` (termasuk kunci skema production).
- `P3-C5` Tabel & form record ke `/api/collections/{c}/records` (filter, sort, paginasi, expand, relasi).
- `P3-C6` Aturan Akses: validasi, simpan, riwayat, audit, simulasi.
- `P3-C7` API Explorer & Access Tester ke `api-preview` dan `rules/simulate`.
- `P3-C8` Migrasi: pratinjau, jalankan, kunci, laporan startup, drift rule, snapshot/ekspor, riwayat.
- `P3-C9` JS Hooks: daftar, log eksekusi, muat ulang, riwayat & jalankan cron.
- `P3-C10` Realtime: EventSource sungguhan, panel langganan, feed, indikator koneksi.
- `P3-C11` Plugin: daftar & saklar, konfigurasi non-rahasia + status env, log pembayaran/OTP.
- `P3-C12` Berkas & Media: daftar, unggah, detail, URL bertanda tangan, hapus, pengaturan storage.
- `P3-C13` Akses Admin: superuser & sesi.
- `P3-C14` Beranda & Mulai cepat dari `/api/admin/overview`.
- `P3-C15` Halaman Settings baru: email + kirim tes, OAuth2, storage, mode skema, retensi log, CORS/proxy (baca saja).
- `P3-C16` Halaman Users baru: daftar pengguna collection auth, status verifikasi, cabut sesi, kirim reset.
- `P3-C17` Halaman Logs baru: penampil `_logs` dengan saringan.
- `P3-C18` Hapus lapisan tiruan dari bundle + tes e2e Playwright terhadap server sungguhan di CI.

### Fase D — Performa & skala (`infra`)
- `P3-D1` Benchmark k6 + `bench/RESULTS.md`: RAM idle, ukuran binary, startup, latency, throughput, upload 5 MB.
- `P3-D2` Uji beban realtime 1.000 koneksi @ 50 event/detik + throughput write dengan/tanpa subscriber (V03-10).
- `P3-D3` Uji multi-instance: 2 instance + load balancer + Postgres + MinIO (V04-04).
- `P3-D4` Gate rilis otomatis (binary, RAM idle, startup, UI gzip) sebagai job CI.

### Fase E — JS SDK `kancilbase` (`sdk`)
- `P3-E1` Kerangka `sdk/js` (TypeScript, tsup ESM + CJS + d.ts, vitest, CI).
- `P3-E2` Modul auth: password, refresh berotasi, logout, OAuth2, verifikasi/reset, penyimpanan token.
- `P3-E3` Modul records: CRUD, list berhalaman, pembangun filter aman, expand, fields, error bertipe.
- `P3-E4` Modul realtime: subscribe per collection/record, sambung ulang + `Last-Event-ID`, Node & browser.
- `P3-E5` Modul berkas: upload (browser & Node stream), URL berkas, hapus.
- `P3-E6` Tes integrasi SDK terhadap server sungguhan + workflow publish npm saat tag.

### Fase F — Dokumentasi & situs (`documentation`)
- `P3-F1` Kerangka `site/` VitePress EN + ID (tanpa deploy GitHub Pages: situs tidak di-hosting); pindahkan `docs/*.md` yang relevan.
- `P3-F2` Konten panduan: quickstart, collections & rules, auth, berkas, hooks & realtime, plugin, SDK.
- `P3-F3` Panduan production: referensi env lengkap, Docker, alur migrasi saat deploy, multi-instance, backup/restore, checklist keamanan (V04-05).
- `P3-F4` Pemeriksa kelengkapan terjemahan EN ↔ ID di CI.
- `P3-F5` Aplikasi contoh `examples/notes` memakai SDK + GIF demo di README (V05-06).
- `P3-F6` Benchmark pembanding vs PocketBase & Supabase, reproducible (V05-07).

### Fase G — Rilis v0.5.0 (`infra`)
- `P3-G1` Pipeline rilis GoReleaser: binary 5 platform + checksum + SBOM, image Docker multi-arch ke GHCR, versi lewat ldflags.
- `P3-G2` Uji `docker compose up` di CI sampai `/api/health` OK dan CRUD pertama berhasil.
- `P3-G3` Audit keamanan pra-rilis (checklist OWASP API Top 10 per endpoint) + perbaikan temuan.
- `P3-G4` Skrip uji quickstart mesin bersih + panduan uji ke 3 developer baru (V01-20).
- `P3-G5` PR rilis: `develop` → `main`, CHANGELOG `v0.5.0`, catatan rilis, siap di-tag.

## 5. Kriteria selesai plan 3 (Definition of Done)

- Semua issue `plan-3` tertutup lewat PR yang di-merge ke `develop`, dan PR rilis ke `main` di-merge.
- Instalasi baru: `docker compose up` atau `kancil dev` → halaman setup UI → buat collection,
  rule, record, unggah berkas, kirim email tes, semua dari admin UI tanpa data tiruan.
- CI hijau: lint, test Postgres 14 & 17, UI build + e2e, SDK, gate rilis (binary < 30 MB,
  RAM idle < 50 MB, startup < 1 detik, UI ≤ 1,5 MB gzip).
- `bench/RESULTS.md` memuat hasil terbaru untuk semua metrik PRD 1.3, termasuk realtime dan multi-instance.
- Situs dokumentasi EN + ID terbit, paket npm `kancilbase` siap publish, image GHCR + binary rilis siap dari tag `v0.5.0`.

## 6. Di luar lingkup plan 3

Rate limit global berbasis Postgres, full-text search, pgvector, thumbnail/transformasi gambar,
alat migrasi berkas antar-driver, enkripsi rahasia di database, GraphQL, multi-tenant/cloud.

## 7. Hal yang butuh tindakan maintainer (tidak bisa dikerjakan agent)

- Menambahkan secret repo: `NPM_TOKEN` (publish SDK); izin GHCR untuk Actions.
- Mengatur branch protection `main`/`develop` dengan status check CI wajib.
- Menjalankan uji quickstart dengan 3 developer baru (P3-G4 menyiapkan skripnya).
- Mendorong tag `v0.5.0` setelah PR rilis di-merge.
