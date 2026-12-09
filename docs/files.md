# Berkas: field `file`, penghapusan, dan akses publik

Berkas diunggah dulu lewat `POST /api/files?collection=&field=` (status `pending`), lalu id-nya diisikan
ke field `file` saat membuat atau mengubah record (status `attached`). Berkas yang tidak pernah dipasang
dibersihkan otomatis (`files.orphan_ttl_hours`).

## Opsi field `file`

| Opsi | Bawaan | Keterangan |
|---|---|---|
| `maxSizeMB` | 5 | Batas ukuran per berkas (maksimum 100). |
| `mimeTypes` | semua | Whitelist jenis hasil deteksi isi (`image/*`, `application/pdf`, …). |
| `public` | `false` | Berkas yang sudah terpasang boleh diunduh **tanpa token**. Lihat di bawah. |

Opsi diubah lewat `PATCH /api/admin/collections/{id}/fields/{field}` (kirim definisi field utuh) atau
file migrasi; `public` ikut tertulis di metadata migrasi. Mengubah `public` memperbarui bendera berkas yang
sudah ada di transaksi yang sama, dua arah (berkas `pending` dan `attached`). `public` hanya berlaku untuk
field `file` dan dibuang untuk tipe lain.

## Akses `GET /api/files/{id}`

1. Berkas **publik** dan sudah `attached`: tanpa token apa pun. Respons membawa `ETag` (SHA-256 isi) dan
   `Cache-Control: public, max-age=3600`; `If-None-Match` yang cocok dibalas `304`, `Range` didukung.
   Berkas publik yang belum dipasang, atau sudah dilepas/dihapus, tidak bisa diakses siapa pun.
2. `?token=` dari `GET /api/files/{id}/url` (URL bertanda tangan berumur pendek).
3. Header `Authorization`: rule `view` record pemilik dinilai setiap request. Berkas privat dijawab
   `Cache-Control: private, no-cache` (selalu divalidasi ulang, tetap bisa `304` setelah lolos pemeriksaan akses)
   dan tanpa akses = `404`, sama dengan berkas yang tidak ada.

SVG, HTML, XML, dan jenis aktif lain **selalu diunduh** (`Content-Disposition: attachment`) walau publik,
dan semua respons berkas membawa `X-Content-Type-Options: nosniff` serta CSP `sandbox`, supaya unggahan
tidak bisa menjalankan skrip di origin API. Driver S3 mengalihkan (`302`) ke URL S3 berumur pendek.

## Menghapus berkas: `DELETE /api/files/{id}`

`204` bila berhasil. Isi fisik dihapus pembersih (job berkala) **setelah** perubahan di database di-COMMIT.

| Keadaan berkas | Siapa yang boleh | Selain itu |
|---|---|---|
| `pending` | pengunggah, atau superuser | `404` |
| `attached` | akses record pemilik: rule `view` lolos **dan** rule `update` lolos | tanpa `view` → `404`; `view` lolos tapi `update` ditolak → `403` |
| `attached` tanpa record pemilik (collection/field sudah dihapus) | pengunggah, atau superuser | `404` |

- Belum login → `401`. Sudah dihapus atau sedang dihapus → `404`.
- Untuk berkas `attached`, penghapusan adalah **update record** yang mengosongkan field itu: berkas dilepas
  dari record dan ditandai `pending_delete` dalam satu transaksi, hook `update` berjalan, dan event realtime
  `update` dikirim untuk record pemilik. Snapshot realtime hanya membawa id berkas (atau `null`), tidak
  pernah URL.
- Field yang `required` tidak bisa dikosongkan lewat jalur ini (`400`): ganti berkasnya lewat update record.
- Setiap penghapusan dicatat di `_logs` sebagai `file.delete` dengan pelakunya.
