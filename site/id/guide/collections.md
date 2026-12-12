# Collections dan field

Collection adalah tabel PostgreSQL biasa yang dikelola KancilBase: kamu mendefinisikannya lewat
admin UI atau API admin, KancilBase menjalankan DDL-nya, mencatat metadata di `_collections`, dan
menulis **file migrasi** supaya perubahan bisa ditinjau dan dijalankan di environment lain.

Contoh di halaman ini memakai `$B` (alamat server) dan header admin:

```bash
B=http://localhost:8090
H1="Authorization: Bearer $TOKEN"; H2='Content-Type: application/json'
```

## Tipe collection

| Tipe | Isi |
| --- | --- |
| `base` | Tabel data biasa. Field bawaan: `id`, `created_at`, `updated_at`. |
| `auth` | Collection akun pengguna aplikasimu. Tambahan: `email`, `password_hash` (hidden), `verified`, `name`. Lihat [Auth](/id/guide/auth). |

Collection `users` (tipe `auth`) sudah ada sejak instalasi pertama. Nama collection memakai huruf
kecil, angka, dan `_`, diawali huruf, maksimal 63 karakter. Awalan `_` dipakai collection sistem
(`_logs`, `_files`, `_superusers`, …) dan tidak bisa dipakai atau diakses lewat API record.

```bash
curl -s -X POST $B/api/admin/collections -H "$H1" -H "$H2" -d '{"name":"posts"}'
curl -s -X POST $B/api/admin/collections -H "$H1" -H "$H2" -d '{"name":"members","type":"auth"}'
```

Collection baru **terkunci**: semua [rule](/id/guide/rules) kosong, hanya superuser yang bisa
mengaksesnya. Mengirim `rules` saat membuat collection ditolak; atur rule sesudahnya.

## Tipe field

| Tipe | Kolom PostgreSQL | Catatan |
| --- | --- | --- |
| `text` | `text` | |
| `number` | `double precision` | |
| `bool` | `boolean NOT NULL DEFAULT false` | Selalu punya nilai, jadi `required` tidak berlaku. |
| `date` | `timestamptz` | Dikirim dan dibaca sebagai string RFC 3339. |
| `json` | `jsonb` | Mendukung `=`, `!=`, `~`, `!~` dan varian `?` di filter. |
| `relation` | `uuid REFERENCES <tujuan>(id)` | Wajib `relationTo`. Lihat [Relasi](#relasi). |
| `select` | `text` | Wajib `options` (daftar pilihan, tanpa duplikat). |
| `file` | `text` (id berkas) | Opsi `maxSizeMB`, `mimeTypes`, `public`, `maxFiles`. Lihat [Berkas](/id/guide/files). |

Opsi umum: `required`, dan `hidden` (field tidak pernah dikirim ke klien, tidak muncul di realtime,
dan tidak bisa dipakai untuk `sort`). Nama field memakai aturan yang sama dengan nama collection.
`id`, `created_at`, `updated_at`, `collection_id`, dan `expand` dicadangkan sistem.

```bash
curl -s -X POST $B/api/admin/collections/posts/fields -H "$H1" -H "$H2" \
  -d '{"name":"title","type":"text","required":true}'
curl -s -X POST $B/api/admin/collections/posts/fields -H "$H1" -H "$H2" \
  -d '{"name":"status","type":"select","options":["draft","published"]}'
curl -s -X POST $B/api/admin/collections/posts/fields -H "$H1" -H "$H2" \
  -d '{"name":"owner","type":"relation","relationTo":"users"}'
```

Mengubah field memakai `PATCH /api/admin/collections/{id}/fields/{field}` dengan **definisi
lengkap** setelah diubah (termasuk nama baru bila di-rename), dan menghapus memakai
`DELETE …/fields/{field}`. Tipe hanya bisa diubah ke tipe yang aman dikonversi:

| Dari | Boleh menjadi |
| --- | --- |
| `text` | `number`, `bool`, `date`, `json`, `select` |
| `number` | `text`, `json` |
| `bool` | `text`, `number` |
| `date`, `select`, `json` | `text` |
| `relation`, `file` | tidak bisa diubah |

Nilai yang gagal dikonversi dilaporkan lebih dulu (jumlah baris dan contoh), sebelum DDL berjalan.

## Relasi

Field `relation` adalah foreign key sungguhan. Menghapus record yang masih dirujuk record lain
dijawab `409`. Di record, nilainya adalah id record tujuan; sertakan data lengkapnya dengan
`expand`:

```bash
curl -s "$B/api/collections/posts/records?expand=owner" -H "Authorization: Bearer $USER_TOKEN"
```

- `expand=owner.team,comments` memuat rantai relasi (maksimal 6 tingkat dan 20 path per request).
- Relasi balik ditulis `<collection>_via_<field>`, mis. `comments_via_post`.
- Record tujuan hanya disematkan bila pemanggil **boleh melihatnya** menurut rule `view` collection
  tujuan; selain itu `expand` kosong, tanpa error.

## Perubahan aman: dry-run dan konfirmasi

Semua endpoint skema menerima `?dryRun=true`: respons memuat `sql` yang *akan* dijalankan, tanpa
mengubah apa pun.

```bash
curl -s -X DELETE "$B/api/admin/collections/posts/fields/title?dryRun=true" -H "$H1"
# {"sql":["ALTER TABLE \"posts\" DROP COLUMN \"title\""],"dryRun":true,
#  "warnings":["Nilai field ini di 1 record hilang dan tidak bisa dipulihkan."],
#  "destructive":true,"confirmWord":"posts", …}
```

Perubahan yang menghapus data (hapus field atau collection, dsb.) ditolak dengan `409`
`confirmation_required` sampai kamu mengulangnya dengan `?confirm=<kata konfirmasi>` (atau header
`X-Kancil-Confirm`); kata konfirmasinya nama collection.

## File migrasi

Dalam mode `dev`, setiap perubahan skema ditulis sebagai file di `./migrations`:

```text
migrations/
  1797057650_create_posts.sql
  1797057651_posts_fields.sql
  1797057652_posts_rules.sql
```

Setiap file berisi DDL, bagian `-- kancil:down` untuk membalikkannya bila bisa, dan metadata
`_collections` sebelum/sesudah. Commit folder ini ke repositori. Perintahnya:

```bash
kancil migrate status          # daftar file: sudah dijalankan, tertunda, atau isinya berubah
kancil migrate up              # jalankan yang tertunda (butuh DATABASE_URL)
kancil migrate down --yes      # mundur satu migrasi (tanpa --yes hanya dry-run)
kancil migrate snapshot        # tulis selisih database vs file migrasi sebagai file baru
```

`migrate up` memakai advisory lock dan checksum; file yang isinya berubah setelah dijalankan
ditandai berubah di `migrate status`. File destruktif butuh `--yes` atau `--confirm <nama-file>`.

## Dari dev ke production

1. Ubah skema di environment `dev` (admin UI atau API). File migrasi ikut tertulis.
2. Commit folder `migrations/` bersama kodemu.
3. Saat deploy, jalankan `kancil migrate up` **sebelum** server baru melayani trafik.

Di `KANCIL_ENV=production`, perubahan collection dan field dari admin UI/API **ditolak** (`403`
`schema_locked`) secara bawaan, supaya skema production hanya berubah lewat migrasi yang ditinjau. Rule tetap bisa
diubah (tercatat di audit). Membuka kunci skema production harus diakui secara eksplisit dan
sebaiknya diikuti `kancil migrate snapshot`; lihat [Docker dan deploy](/id/production/docker)
untuk alur deploy.
