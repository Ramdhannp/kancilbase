# Situs dokumentasi KancilBase

VitePress dengan dua bahasa: Inggris (`en`, di akar) dan Indonesia (`id`, di `/id/`).
Situs ini **tidak di-hosting** (keputusan maintainer): baca sebagai Markdown di folder `site/` repositori,
atau jalankan lokal dengan `npm run dev`. Workflow `.github/workflows/site.yml` hanya memeriksa dan
mem-build situs di PR (env-docs, terjemahan, tautan rusak); tidak ada langkah deploy.

```bash
cd site
npm ci
npm run dev        # pratinjau di http://localhost:5173/kancilbase/
npm run build      # build untuk pemeriksaan; gagal bila ada tautan rusak
SITE_BASE=/ npm run dev     # pratinjau dengan base '/' (http://localhost:5173/)
```

## Struktur

| Path | Isi |
| --- | --- |
| `index.md`, `guide/`, `production/`, `reference/` | Halaman bahasa Inggris |
| `id/…` | Terjemahan Indonesia dengan struktur yang sama persis |
| `.vitepress/config.mts` | Konfigurasi, navigasi, pencarian lokal |
| `.vitepress/theme/` | Tema (token dari `docs/design/tokens.json`) |

Aturan: setiap halaman `en` punya pasangan `id` di path yang sama (dan sebaliknya).
`docs/` hanya untuk dokumen internal (plans, design, audit).

## Menambah atau mengubah halaman

1. Tulis halaman EN di `site/<bagian>/<nama>.md` **dan** terjemahannya di `site/id/<bagian>/<nama>.md`
   (path sama persis). Contoh kode tidak diterjemahkan, tetapi harus ada di kedua versi.
2. Daftarkan di `groups` pada `.vitepress/config.mts` (satu daftar dipakai kedua bahasa).
3. Jalankan `cd site && npm run check` sebelum membuka PR.

Terjemahan yang disusun tidak harus kata per kata, tetapi struktur headingnya (level 1 dan 2) harus
sama: pemeriksa membandingkan jumlahnya, jadi bagian yang belum diterjemahkan langsung ketahuan.

## Pemeriksaan otomatis

- **Tautan rusak** menggagalkan `npm run build`.
- **Terjemahan EN ↔ ID** (`npm run check:i18n`, tesnya `npm run test:i18n`): setiap halaman punya pasangan di bahasa lain
  dengan jumlah heading level-1/2, blok kode, dan tombol/kartu beranda yang sama, dan daftar halaman di
  `.vitepress/config.mts` cocok dengan berkasnya. `npm run check` menjalankan semuanya.
- **Referensi env** (`production/env.md`, EN dan ID) harus memuat setiap variabel `KANCIL_*` yang dibaca kode
  dan setiap pengaturan plugin bawaan, dan tidak boleh memuat variabel yang sudah tidak ada di kode:
  `go run ./scripts/envdocs` (juga dijalankan oleh `go test ./scripts/envdocs` dan workflow `site.yml`).
  Menambah variabel di kode berarti menambah barisnya di kedua halaman. `go run ./scripts/envdocs -list`
  mencetak semua variabel yang dikenal kode.
