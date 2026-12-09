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
| `maxFiles` | 1 | Jumlah berkas maksimum (1–99). Lebih dari 1 = field berkas banyak. Lihat di bawah. |

Opsi diubah lewat `PATCH /api/admin/collections/{id}/fields/{field}` (kirim definisi field utuh) atau
file migrasi; `public` ikut tertulis di metadata migrasi. Mengubah `public` memperbarui bendera berkas yang
sudah ada di transaksi yang sama, dua arah (berkas `pending` dan `attached`). `public` hanya berlaku untuk
field `file` dan dibuang untuk tipe lain.

## Field berkas banyak (`maxFiles > 1`)

Field dengan `maxFiles > 1` **tidak punya kolom** di tabel record. Daftar berkasnya disimpan berurutan di
`_record_files` (`position` 0, 1, 2, …); `maxFiles = 1` (bawaan) tetap menyimpan id berkas di kolom record.
`maxFiles` dinormalkan: `1` tidak tertulis di metadata, dan tipe selain `file` membuangnya.

- **Tulis**: `POST`/`PATCH` record menerima **array id berkas** hasil unggahan, mis. `{"fotos": ["<id1>", "<id2>"]}`.
  Urutan array = urutan tersimpan. `PATCH` yang tidak menyebut field itu tidak mengubah daftarnya; `[]` atau `null`
  mengosongkannya. Setiap pemasangan diperiksa di transaksi yang sama dengan record (seperti field tunggal):
  pengunggah (superuser dikecualikan dan tercatat), collection/field tujuan, status `pending`, belum kedaluwarsa.
  Berkas yang hilang dari daftar menjadi `pending_delete`; yang tetap ada tidak disentuh.
- **Baca**: respons memuat array id berkas berurutan (selalu array, `[]` bila kosong). `?fields=` bekerja seperti
  field lain. Snapshot event realtime hanya membawa array id itu.
- **Batas**: lebih dari `maxFiles` berkas, id ganda, id yang bukan UUID, atau bentuk selain array → `400` dengan
  pesan per field. Field `required` menolak daftar kosong.
- **Hapus record**: semua berkasnya ditandai `pending_delete` di transaksi yang sama.
- **`DELETE /api/files/{id}`** melepas satu berkas dari daftar (berkas lain tetap, urutannya dijaga). Daftar sisa
  dihitung di dalam transaksi update setelah barisnya dikunci, jadi dua penghapusan serentak tidak saling menimpa.
- **Filter dan sort**: field berkas banyak bukan kolom, sehingga tidak bisa dipakai di `filter`, rule, atau
  `sort` (`400` dengan pesan jelas).
- **Mengubah `maxFiles`**: antar nilai di atas 1 hanya mengubah metadata (boleh walau ada data; menurunkan batas tidak
  memangkas daftar yang sudah ada, batas baru berlaku pada penulisan berikutnya). Perpindahan 1 ↔ lebih dari 1
  **ditolak (`400`, field `maxFiles`) bila sudah ada record yang berisi berkas di field itu**: lokasi nilainya
  berbeda dan konversi data di luar lingkup, jadi kosongkan field atau buat field baru. Tanpa data, perpindahan hanya
  membuang atau menambah kolom kosong, dan tertulis sebagai DDL di file migrasi.
- Mengganti nama atau menghapus field memindahkan/melepas daftarnya di `_record_files` di transaksi yang sama.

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
- Untuk berkas `attached`, penghapusan adalah **update record** yang mengosongkan field itu (pada field berkas
  banyak: mengeluarkan berkas itu dari daftar): berkas dilepas dari record dan ditandai `pending_delete` dalam satu transaksi, hook `update` berjalan, dan event realtime
  `update` dikirim untuk record pemilik. Snapshot realtime hanya membawa id berkas (atau `null`), tidak
  pernah URL.
- Field yang `required` tidak bisa dikosongkan lewat jalur ini (`400`; pada field berkas banyak: berkas terakhir
  tidak bisa dilepas): ganti berkasnya lewat update record.
- Setiap penghapusan dicatat di `_logs` sebagai `file.delete` dengan pelakunya.
