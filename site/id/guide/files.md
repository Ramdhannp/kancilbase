# Berkas dan storage

Berkas dipakai lewat field bertipe `file`. Alurnya dua langkah: **unggah** berkasnya (statusnya
`pending`), lalu **pasang id-nya** ke record (statusnya `attached`). Berkas yang tidak pernah
dipasang dibersihkan otomatis (`files.orphan_ttl_hours`, bawaan 24 jam).

```bash
# Field file pada collection posts (admin)
curl -s -X POST $B/api/admin/collections/posts/fields -H "$H1" -H "$H2" \
  -d '{"name":"cover","type":"file","mimeTypes":["image/*"],"maxSizeMB":1}'

# 1) Unggah (harus login; part multipart bernama "file")
curl -s -X POST "$B/api/files?collection=posts&field=cover" -H "Authorization: Bearer $USER_TOKEN" -F file=@foto.png
# {"id":"2f2c4ce9-…","name":"foto.png","mimeType":"image/png","size":70,"sha256":"…","status":"pending",
#  "collection":"posts","field":"cover","public":false,"createdAt":"…"}

# 2) Pasang id-nya ke record
curl -s -X POST $B/api/collections/posts/records -H "Authorization: Bearer $USER_TOKEN" -H "$H2" \
  -d '{"title":"Dengan cover","cover":"2f2c4ce9-…"}'
# {"cover":"2f2c4ce9-…","title":"Dengan cover", …}

# 3) URL bertanda tangan berumur pendek (5 menit)
curl -s $B/api/files/2f2c4ce9-…/url -H "Authorization: Bearer $USER_TOKEN"
# {"url":"http://…/api/files/2f2c4ce9-…?token=…","token":"…","expiresIn":300,"expiresAt":"…","public":false}
```

- Jenis berkas ditentukan dari **isi** (bukan nama atau header klien). Jenis yang tidak ada di
  `mimeTypes` dijawab `415` (`data.code = mime_not_allowed`, `data.detected`, `data.allowed`);
  melebihi batas ukuran `413`.
- Pengguna hanya boleh menyimpan 10 berkas `pending` sekaligus dan mengunggah 30 kali per menit
  per instance (`429`). Superuser dikecualikan dari kuota `pending`, tetapi tidak dari batas per menit.
- Tanpa token, berkas privat dijawab `401`; dengan token yang akses `view` record pemiliknya tidak
  lolos, `404`.
- Dari [JS SDK](/id/guide/sdk): `pb.files.upload()`, `pb.files.getUrl()`, `pb.files.delete()`.

## Driver penyimpanan

Driver dipilih untuk **unggahan baru** lewat admin UI (**Settings → Storage**) atau
`PATCH /api/admin/settings/storage`. Berkas lama tetap dilayani driver yang tercatat di barisnya,
jadi mengganti driver tidak memindahkan berkas yang sudah ada (alat migrasi antar-driver belum ada).

| Driver | Cocok untuk | Trade-off |
| --- | --- | --- |
| `local` (bawaan) | Satu server, pengembangan, VPS tunggal | Berkas ada di disk server (`--storage-dir` / `KANCIL_STORAGE_DIR`, bawaan `./kb_storage`). Tidak bisa dipakai bersama beberapa instance kecuali folder itu volume bersama. Backup database **tidak** mencakup berkas. |
| `s3` | Production, beberapa instance, berkas besar | Layanan S3 umum (AWS S3, Cloudflare R2, dsb. — yang kompatibel dengan API S3). Instance stateless; unduhan dialihkan (`302`) ke URL S3 berumur pendek. Butuh bucket dan kredensial; backup berkas di sisi penyedia. |
| `postgres` | Berkas kecil, satu sumber backup | Isi berkas disimpan di database: backup/restore sederhana, tetapi ukuran database, backup, dan waktu restore ikut membesar. Batas bawaan 5 MB per berkas (`postgresMaxSizeMB`, maksimum 100). |

Pengaturan S3 non-rahasia disimpan di database; **kredensial hanya dari environment**:
`KANCIL_S3_ACCESS_KEY` dan `KANCIL_S3_SECRET_KEY`.

```bash
curl -s -X PATCH $B/api/admin/settings/storage -H "$H1" -H "$H2" -d '{
  "driver": "s3",
  "s3": { "endpoint": "https://s3.ap-southeast-1.amazonaws.com", "region": "ap-southeast-1",
          "bucket": "app-berkas", "prefix": "prod/", "pathStyle": false }
}'
```

`endpoint` berupa URL tanpa path. Memilih `s3` menguji koneksi dan bucket lebih dulu dan menolak
bila kredensial atau bucket tidak bisa dipakai. Untuk penyedia yang memakai alamat path-style
(umum pada layanan S3-kompatibel yang dihosting sendiri), set `"pathStyle": true`. Batas ukuran
global ada di `maxSizeMB` (1–100); field yang batasnya lebih besar dipotong ke angka itu.

URL bertanda tangan memakai kunci HMAC: set `KANCIL_FILE_SECRET` agar sama di semua instance
(bila kosong, kuncinya diturunkan dari secret JWT bersama yang disimpan di database, jadi semua instance tetap memakai kunci yang sama).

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
