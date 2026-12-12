# Berkontribusi ke KancilBase

*English summary: branch from `develop` as `feat/*` or `fix/*`, open the PR against `develop`
(never `main`), keep `gofmt`, `go vet`, and the tests green, and read the rules for system
migrations below. Commit messages and PR text are in Indonesian; English is fine for issues and
discussion.*

Terima kasih sudah mau membantu. Dokumen ini menjelaskan alur kerja, cara menjalankan tes, dan
aturan yang dijaga proyek ini. Dengan berkontribusi, Anda setuju kontribusi Anda dirilis di bawah
[lisensi MIT](LICENSE) dan mematuhi [Kode Etik](CODE_OF_CONDUCT.md).

Menemukan kerentanan keamanan? Jangan buka issue publik; ikuti [SECURITY.md](SECURITY.md).

## Alur branch

```
feat/* atau fix/*  →  develop  →  main
```

- `develop` adalah cabang integrasi. **Semua PR ditujukan ke `develop`.**
- `main` hanya diperbarui lewat PR rilis dari `develop` oleh maintainer.
- Buat branch dari `develop` terbaru dengan nama `feat/<slug>`, `fix/<slug>`, atau `docs/<slug>`.
  Pekerjaan Plan 3 memakai `feat/p3-<id>-<slug>` (mis. `feat/p3-b4-hapus-berkas`).
- Satu PR untuk satu perubahan yang bisa direview utuh. Pecah pekerjaan besar menjadi PR kecil.
- Mulai dari issue: pilih issue terbuka, atau buka issue baru bila perubahan Anda belum punya
  issue. Tulis `Refs #<nomor>` atau `Closes #<nomor>` di deskripsi PR.
- Maintainer yang melakukan merge dan menutup issue setelah review.

## Menyiapkan lingkungan

Dibutuhkan Go 1.27+, Node.js 22+, dan PostgreSQL 14 atau lebih baru untuk tes.

```bash
git clone https://github.com/Ramdhannp/kancilbase.git
cd kancilbase
```

### Tes Go

Tes yang menyentuh database dilewati bila `KANCIL_TEST_DATABASE_URL` kosong, jadi isi variabel
ini agar seluruh tes berjalan. Setiap tes membuat database sementara bernama `kancil_test_*`
di server itu dan menghapusnya setelah selesai, sehingga role yang dipakai harus boleh
`CREATE DATABASE`. Arahkan ke server Postgres khusus tes (mis. container di bawah), jangan ke
server yang berisi data Anda.

```bash
docker run -d --name kancil-test-pg -p 5432:5432 -e POSTGRES_PASSWORD=test postgres:17-alpine
```

```bash
export KANCIL_TEST_DATABASE_URL='postgres://postgres:test@localhost:5432/postgres?sslmode=disable'
gofmt -l .        # harus tidak mencetak apa pun
go vet ./...
golangci-lint run ./...   # v2.16.0, konfigurasi di .golangci.yml
go test -race ./...
```

Tanpa Docker, pasang PostgreSQL 14+ sendiri dan arahkan `KANCIL_TEST_DATABASE_URL` ke sana.
`KANCIL_TEST_EMBEDDED_PG=1` hanya mengaktifkan tes unduhan Postgres untuk `kancil dev`
(`internal/devpg`), bukan database untuk tes lain.

### Admin UI

```bash
cd ui
npm ci
npm run typecheck
npm run build
```

Binary Go menyajikan UI dari `internal/webui/dist`. Setelah mengubah UI, jalankan
`npm run build:embed` agar binary memakai hasil terbaru (berkas disimpan sebagai `.gz`; server
menyajikannya dengan `Content-Encoding: gzip`). Anggaran ukuran admin UI: **≤ 1,5 MB gzip**.

### Menjalankan aplikasi

```bash
(cd ui && npm run build:embed)
go run ./cmd/kancil dev
```

## Konvensi commit

Pesan commit berbahasa Indonesia, gaya Conventional Commits:

```
feat(area): kalimat singkat dalam bentuk perintah
fix(area): ...
docs(area): ...
test(area): ...
chore(area): ...
```

`area` mengikuti paket atau bagian yang diubah (`auth`, `files`, `migrate`, `realtime`, `ui`,
`cli`, `docker`, ...). Commit kecil dan fokus lebih disukai daripada satu commit besar.

## Aturan kode

- Ikuti struktur paket `internal/*` dan gaya kode di sekitar yang Anda ubah.
- Pesan galat untuk pengguna berbahasa Indonesia. Respons error API berformat
  `{code, message, data}` dengan status 401/403/404 baku.
- Perubahan perilaku disertai tes yang gagal tanpa perubahan itu. Untuk logika keamanan
  (otorisasi, rate limit, penyaringan field rahasia) uji juga bahwa tes benar-benar gagal bila
  bagian pentingnya dimatikan.
- Jangan melonggarkan, melewati, atau mematikan tes agar CI hijau; perbaiki penyebabnya.
- Pertahankan jaminan yang sudah ada: field `hidden` tidak pernah keluar (REST, SSE, outbox),
  efek samping dijalankan setelah `COMMIT`, advisory lock untuk job multi-instance.
- Jangan menambah dependensi besar tanpa alasan; sebutkan dampaknya pada ukuran binary
  (target < 30 MB, kerja ≈ 27 MB) di PR. CI (`build.yml`) membangun binary untuk 5
  platform dan memblokir PR bila binary linux/amd64 mencapai 30 MB atau naik lebih dari 10%
  dari branch dasar. Daftar platform ada di `.github/build-platforms.txt` dan harus sama dengan
  `devpg.Platforms()`. Binary rilis dibangun dengan `scripts/build.sh` (flag penghemat ukuran;
  rincian dan alat ukur di [`docs/binary-size.md`](docs/binary-size.md)).
- Build tag `noesbuild` (`MINIMAL=1 scripts/build.sh`) membuang esbuild: file `.ts` di `kb_hooks/`
  ditolak dengan pesan jelas, `.js` tetap jalan. Kode hook yang bergantung pada kompilasi TS
  harus tetap lolos `go vet -tags noesbuild ./...` dan `go test -tags noesbuild ./internal/hooks/...`
  (keduanya dijalankan CI).
- Jangan menulis rahasia, token, atau isi `.env*` ke kode, log, komentar, atau PR.

## Aturan migrasi sistem

Skema tabel internal (`_superusers`, `_files`, `_plugins`, dan seterusnya) dikelola oleh file SQL
bernomor di `internal/migrate/system/`.

- **Tambahkan file baru dengan nomor berikutnya** (mis. `0016_nama_singkat.sql`).
- **Jangan pernah mengubah file migrasi yang sudah ada.** Checksum-nya tercatat di database yang
  sudah berjalan; mengubahnya menghentikan startup. Koreksi dilakukan dengan migrasi baru.
- Migrasi harus aman dijalankan pada database yang sudah berisi data, dan diuji pada Postgres 14.
- Migrasi proyek pengguna ada di folder `migrations/` dan tidak dicampur dengan migrasi sistem.

## Isi PR

Template PR di `.github/pull_request_template.md` otomatis muncul. Isi seluruh bagiannya:
**Ringkasan**, **As built**, **Deviations from spec**, **Verifikasi**, dan **Refs**. Jika
perubahan Anda berbeda dari isi issue, tulis di *Deviations from spec* beserta alasannya.
