# Uji quickstart dengan 3 developer baru

Formulir ini mengukur metrik PRD V01-20: developer yang belum pernah memakai KancilBase sampai
**record pertama** dalam **kurang dari 5 menit**. Skrip otomatis ([`scripts/quickstart-smoke.sh`](../scripts/quickstart-smoke.sh),
job CI `Quickstart`) hanya menjadi batas bawah: ia tidak membaca panduan, tidak salah ketik, dan
tidak bingung. Angka yang berarti datang dari orang sungguhan, dan **diisi oleh maintainer**.

Yang diikuti peserta adalah halaman quickstart saja: [`site/guide/quickstart.md`](../site/guide/quickstart.md)
(EN) atau [`site/id/guide/quickstart.md`](../site/id/guide/quickstart.md) (ID), sesuai pilihan peserta.

## Sebelum mulai (maintainer)

- [ ] Pilih 3 developer yang **belum pernah** memakai KancilBase dan belum membaca kodenya. Usahakan
      beragam: minimal satu di macOS atau Windows, minimal satu yang belum pernah memakai Postgres,
      minimal satu yang lebih nyaman dengan bahasa Inggris.
- [ ] Pakai mesin peserta sendiri (atau mesin bersih yang setara). Catat prasyarat yang sudah ada.
- [ ] Tentukan jalur. Sebelum `v0.5.0` belum ada binary rilis, jadi pakai **Jalur B** (bangun dari
      sumber: butuh Go 1.27+ dan Node.js 22+ terpasang) atau **Jalur A** (`docker compose up`). Setelah
      `v0.5.0`, uji juga unduhan binary rilis. Catat jalur yang dipakai di formulir.
- [ ] Siapkan pencatat waktu. Mulai saat peserta membuka halaman quickstart; berhenti saat record
      pertama muncul **dan** terbaca lewat API sebagai anonim (langkah 4).
- [ ] Jalankan skrip otomatis lebih dulu pada commit yang sama dan catat totalnya sebagai pembanding:
      `scripts/quickstart-smoke.sh` (lihat bagian "Skrip otomatis" di bawah).

## Aturan selama uji

- Peserta **berpikir sambil bersuara**; maintainer hanya mengamati dan mencatat.
- **Jangan membantu.** Bila peserta tersendat lebih dari 1 menit atau meminta bantuan, catat titiknya,
  hitung sebagai "tersendat", lalu beri petunjuk sekecil mungkin dan catat petunjuknya.
- Waktu **unduhan Postgres pertama** dan waktu build dicatat terpisah (kolom "Catatan"): keduanya
  bergantung pada jaringan dan mesin, bukan pada kejelasan panduan.
- Jangan mengoreksi panduan di tengah uji. Perbaikan dikerjakan sesudah ketiganya selesai.

## Skrip otomatis (pembanding)

```bash
(cd ui && npx playwright install --with-deps chromium)   # sekali
scripts/quickstart-smoke.sh
```

Skrip dijalankan sebagai user biasa (Postgres tertanam menolak root) dan mencetak waktu tiap
langkah. Mode lain: `QUICKSTART_BIN=<binary>` (binary yang sudah ada), `QUICKSTART_BINARY_URL=<url>`
atau `QUICKSTART_VERSION=<vX.Y.Z>` (artefak rilis). Bagian awal berkas skrip menjelaskan semua variabel.

| Commit | Mode | Total (dtk) | Unduhan Postgres (dtk) | Tanggal | Diisi oleh |
| --- | --- | ---: | ---: | --- | --- |
|  |  |  |  |  |  |

## Formulir per peserta

Salin satu blok "Peserta N" per developer. Isi **waktu** dalam menit:detik. Kolom "Tersendat?" diisi
`ya` bila peserta berhenti lebih dari 30 detik, salah jalan, atau meminta bantuan.

### Peserta 1

| Data | Isi |
| --- | --- |
| Tanggal dan penguji |  |
| Sistem operasi, arsitektur |  |
| Pengalaman (backend / Postgres / BaaS lain) |  |
| Bahasa panduan (EN / ID) |  |
| Jalur (A Docker / B `kancil dev` / binary rilis) |  |
| Commit atau versi yang diuji |  |

| # | Langkah (sesuai panduan) | Mulai | Selesai | Durasi | Tersendat? | Titik tersendat, pesan error, atau petunjuk yang diberikan |
| --- | --- | --- | --- | --- | --- | --- |
| 0 | Menyiapkan binary: clone + build, atau `docker compose up`, atau unduh binary |  |  |  |  |  |
| 0a | `kancil dev` siap (alamat admin UI tercetak). Unduhan Postgres pertama dicatat di sini, **di luar total** |  |  |  |  |  |
| 1 | Buat superuser pertama (halaman setup) |  |  |  |  |  |
| 2 | Buat collection `posts` dan field `title` |  |  |  |  |  |
| 3 | Buka akses baca dengan rule (`list` + `view` = publik) |  |  |  |  |  |
| 4 | Buat record, lalu baca sebagai anonim lewat API |  |  |  |  |  |
|  | **Total sampai record pertama (tanpa unduhan Postgres)** |  |  | **mm:ss** |  |  |

- Berhasil sampai record pertama tanpa bantuan? `ya` / `tidak`
- Bagian panduan yang membingungkan (kutip kalimatnya):
- Hal yang peserta harapkan ada tetapi tidak ada:
- Satu perubahan yang paling mempercepat menurut peserta:

### Peserta 2

(Salin struktur "Peserta 1".)

### Peserta 3

(Salin struktur "Peserta 1".)

## Ringkasan (diisi setelah ketiganya selesai)

| Peserta | Jalur | Total (mm:ss) | < 5 menit? | Tanpa bantuan? | Titik tersendat utama |
| --- | --- | ---: | :---: | :---: | --- |
| 1 |  |  |  |  |  |
| 2 |  |  |  |  |  |
| 3 |  |  |  |  |  |
| **Median** |  |  |  |  |  |

**Kriteria lulus:** median total < 5 menit **dan** setidaknya 2 dari 3 peserta sampai record pertama
tanpa bantuan. Bila tidak lulus, buka issue per titik tersendat (label `documentation` bila
penyebabnya panduan, `bug` bila penyebabnya produk), perbaiki, dan ulangi dengan developer baru.

- Keputusan: lulus / tidak lulus
- Issue yang dibuat dari temuan:
- Tanggal selesai dan penguji:
