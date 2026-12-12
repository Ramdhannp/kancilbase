# KancilBase

[![Go CI](https://github.com/Ramdhannp/kancilbase/actions/workflows/go.yml/badge.svg)](https://github.com/Ramdhannp/kancilbase/actions/workflows/go.yml)
[![UI CI](https://github.com/Ramdhannp/kancilbase/actions/workflows/ui.yml/badge.svg)](https://github.com/Ramdhannp/kancilbase/actions/workflows/ui.yml)
[![Lisensi: MIT](https://img.shields.io/badge/lisensi-MIT-blue.svg)](LICENSE)

**BaaS open source paling ringan berbasis PostgreSQL.** *"Cilik, irit, lincah."*

> 🇬🇧 English version: [README.md](README.md)

*Kancil* adalah si pintar dari dongeng Nusantara: kecil, tetapi bisa mengakali semua. KancilBase
mengikuti semangat itu: satu binary Go statis (tanpa CGO), admin UI tertanam, dan PostgreSQL
sebagai satu-satunya dependensi. Tidak ada layanan tambahan yang harus dijalankan.

> **Status:** `v0.5.0` adalah rilis pertama dan siap production. Isinya dan perubahan di dalamnya
> (termasuk perubahan yang tidak kompatibel) ada di [CHANGELOG.md](CHANGELOG.md); tinjauan keamanannya di
> [`docs/security-audit-v0.5.md`](docs/security-audit-v0.5.md).
>
> Admin UI di `/_/` sudah tersambung ke API sungguhan: instalasi baru menampilkan halaman setup,
> dan setiap perubahan sampai ke database.

<p align="center">
  <img src="docs/assets/notes-demo.gif" alt="Demo: kancil dev dengan migrasi contoh, lalu aplikasi catatan (daftar, catatan milik sendiri, lampiran berkas, realtime antartab)" width="720">
  <br><em>Dari <code>kancil dev</code> sampai aplikasi berjalan: <a href="examples/notes">examples/notes</a> (SDK, rule pemilik, realtime, lampiran).</em>
</p>

## Fitur

| Area | Isi |
| --- | --- |
| Collections | Collection dan field bertipe, REST CRUD dengan filter, sort, `expand`, dan `fields`. |
| Aturan akses | Rule per operasi dalam bahasa ekspresi kecil, dikompilasi menjadi SQL berparameter. |
| Auth | Email/password, JWT dengan refresh berotasi, OAuth2 (Google, GitHub) dengan PKCE, verifikasi email dan reset password lewat SMTP. |
| Migrasi | Migrasi DDL + metadata dengan checksum, deteksi drift, advisory lock, `migrate up/down/status/snapshot`, dan kunci skema di production. |
| Berkas & media | Driver penyimpanan lokal, PostgreSQL, dan S3, URL bertanda tangan, batas ukuran, kuota, pembersihan berkala. |
| JS hooks | `kb_hooks/` dengan hook before/after record, `routerAdd`, `cronAdd`; TypeScript lewat esbuild tertanam, hot reload di dev. |
| Realtime | Server-Sent Events dengan outbox, `LISTEN/NOTIFY`, replay lewat `Last-Event-ID`, dan penyebaran yang dicek rule. Field hidden tidak pernah keluar dari server. |
| Plugin | Plugin Go yang dikompilasi ke binary (hook, route, job) dengan plugin resmi Midtrans, Xendit, dan OTP WhatsApp. |
| Admin UI | Panel admin React tertanam di binary, disajikan di `/_/` (halaman setup, collections, rule, record, berkas, log, dan lainnya). |

Daftar fitur per rilis ada di [CHANGELOG.md](CHANGELOG.md).

## Mulai cepat

PostgreSQL 14 atau lebih baru dibutuhkan untuk production. Untuk mencoba, Anda tidak perlu
memasangnya: kedua jalur di bawah menyalakannya sendiri.

### Jalur A: Docker Compose

```bash
git clone https://github.com/Ramdhannp/kancilbase.git
cd kancilbase
docker compose up
```

Perintah ini menyalakan PostgreSQL, menerapkan migrasi, dan menyajikan KancilBase di
<http://localhost:8090>. Buat superuser pertama dari terminal, atau buka admin UI di <http://localhost:8090/_/>
dan pakai halaman setupnya:

```bash
docker compose exec kancil kancil superuser create --email admin@contoh.id
```

Untuk menjalankan image rilis tanpa membangunnya, pakai `ghcr.io/ramdhannp/kancilbase:v0.5.0`
(multi-arch: amd64 dan arm64). Rincian: [site/id/production/docker.md](site/id/production/docker.md).

### Jalur B: `kancil dev`

Binary siap pakai untuk Linux dan macOS (amd64, arm64) serta Windows (amd64) dilampirkan di setiap
[GitHub Release](https://github.com/Ramdhannp/kancilbase/releases) sebagai arsip `kancil_<versi>_<os>_<arch>`
beserta `checksums.txt` dan SBOM. Ekstrak satu arsip lalu jalankan `./kancil dev`.

Untuk membangun dari sumber, Anda butuh Go 1.27+ dan Node.js 22+:

```bash
git clone https://github.com/Ramdhannp/kancilbase.git
cd kancilbase
(cd ui && npm ci && npm run build:embed)
go run ./cmd/kancil dev
```

Bila `DATABASE_URL` kosong, `kancil dev` mengunduh Postgres 16 lokal sekali ke `~/.kancilbase/`
(butuh internet pada pemakaian pertama), menyimpan data proyek di `./kb_data`, menerapkan migrasi
yang tertunda, lalu mencetak alamat admin UI dan API.

Buat superuser pertama selagi server berjalan. URL koneksi Postgres lokal tidak dicetak, jadi
pakai endpoint setup sekali pakai (menjawab `403` begitu superuser ada):

```bash
curl -X POST http://localhost:8090/api/admin/setup \
  -H 'Content-Type: application/json' \
  -d '{"email":"admin@contoh.id","password":"pilih-password-yang-kuat"}'
```

Respons berisi token untuk header `Authorization: Bearer <token>` pada `/api/admin/*`.
(Bila `kancil dev` dijalankan dengan `DATABASE_URL` sendiri, `kancil superuser create --email …`
juga bisa dipakai.)

Di mode dev, perubahan skema lewat API admin (`/api/admin/collections`) ditulis sebagai file ke
`./migrations` (juga bila perubahan dibuat dari admin UI), dan JS hooks di `./kb_hooks`
dimuat ulang otomatis.

Jalankan `kancil --help` atau `kancil <perintah> --help` untuk semua perintah dan flag.

## Dokumentasi

Dokumentasi (Inggris dan Indonesia, sumber VitePress di [`site/`](site)) tidak di-hosting di
mana pun: folder `site/` adalah dokumentasinya. Baca sebagai Markdown di folder [`site/`](site) repositori ini, atau jalankan lokal dengan
`cd site && npm ci && npm run dev`. Halaman utamanya:

- Panduan: [Quickstart](site/id/guide/quickstart.md), [Collections](site/id/guide/collections.md), [Access rules](site/id/guide/rules.md), [Auth](site/id/guide/auth.md), [Berkas](site/id/guide/files.md), [JS hooks](site/id/guide/hooks.md), [Realtime](site/id/guide/realtime.md), [Plugin](site/id/guide/plugins.md), [JS SDK](site/id/guide/sdk.md), [CLI reference](site/id/guide/cli.md)
- Produksi: [Docker dan deploy](site/id/production/docker.md), [referensi environment](site/id/production/env.md), [migrasi saat deploy](site/id/production/migrations.md), [reverse proxy](site/id/production/proxy.md), [CORS](site/id/production/cors.md), [beberapa instance](site/id/production/multi-instance.md), [observabilitas](site/id/production/observability.md), [log request](site/id/production/logs.md), [pembersihan berkala](site/id/production/housekeeping.md), [backup dan restore](site/id/production/backup.md), [checklist keamanan](site/id/production/security.md)
- Referensi: [Realtime SSE](site/id/reference/realtime-sse.md), [menulis plugin Go](site/id/reference/plugin-authoring.md), [hook plugin](site/id/reference/plugin-hooks.md), [skema `_plugins`](site/id/reference/plugins-schema.md), [Midtrans](site/id/reference/plugin-midtrans.md), [Xendit](site/id/reference/plugin-xendit.md), [OTP WhatsApp](site/id/reference/plugin-otp-whatsapp.md)
- [Audit alur mulai cepat](docs/quickstart-audit.md) (internal)
- [Admin UI](ui/README.md)

## Berkontribusi dan keamanan

- Kontribusi disambut: baca [CONTRIBUTING.md](CONTRIBUTING.md) dan [Kode Etik](CODE_OF_CONDUCT.md).
- Menemukan kerentanan? **Jangan** buka issue publik. Ikuti [SECURITY.md](SECURITY.md).

## Lisensi

[MIT](LICENSE)
