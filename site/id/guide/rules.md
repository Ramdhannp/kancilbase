# Access rules

Setiap collection punya lima rule, satu per operasi: `list`, `view`, `create`, `update`, `delete`.
Rule adalah ekspresi kecil yang menentukan **siapa boleh melakukan apa pada record yang mana**.
KancilBase tidak memakai RLS Postgres: rule dikompilasi menjadi potongan `WHERE` berparameter yang
digabung ke query CRUD, jadi aturan akses dan filter dihitung oleh database dalam satu query.

## Tiga keadaan rule

| Rule | Artinya |
| --- | --- |
| kosong (`null`) | Hanya superuser. Ini keadaan collection baru. |
| `@public` | Siapa pun, termasuk anonim. |
| ekspresi | Boleh bila ekspresi benar untuk pemanggil (dan untuk record yang bersangkutan). |

Superuser selalu lolos. Rule yang tidak valid (mis. merujuk field yang sudah dihapus) **selalu
menolak** dan dicatat di log server; ia tidak pernah membuka akses.

## Sintaks

```text
status = "published" || (owner = @request.auth.id && views >= 10)
```

| Elemen | Bentuk |
| --- | --- |
| Pembanding | `=`, `!=`, `>`, `>=`, `<`, `<=`, `~` (mengandung, tanpa membedakan huruf besar/kecil), `!~` |
| Pembanding "salah satu" | `?=`, `?!=`, `?>`, `?>=`, `?<`, `?<=`, `?~`, `?!~`: benar bila **ada elemen** yang cocok (untuk array/json) |
| Gabungan | `&&` (dan), `\|\|` (atau), kurung `( … )` |
| Nilai | string `'…'` atau `"…"` (escape `\'`, `\"`, `\\`), angka, `true`, `false`, `null` |
| Field | nama field; lewat relasi dengan titik: `owner.team = "a"` |
| `@public` | selalu benar |

Batas: 4096 karakter, kurung bersarang 32 tingkat, 64 kondisi. Minimal satu sisi pembanding harus
field atau variabel.

### Variabel

| Variabel | Isi |
| --- | --- |
| `@request.auth.id`, `@request.auth.<field>` | Record pengguna yang login (mis. `@request.auth.verified`). Untuk anonim, `@request.auth.id` bernilai `""`. |
| `@request.body.<field>` | Isi body request (untuk `create` dan `update`). |
| `@request.query.<nama>` | Parameter query request. |
| `@now`, `@todayStart`, `@todayEnd`, `@year`, `@month` | Waktu server (UTC). `@now`, `@todayStart`, `@todayEnd` menerima offset: `@now-7d`, `@now+2h` (satuan `s`, `m`, `h`, `d`, `w`, `y`). |

### Resep umum

```text
@request.auth.id != ""                                  # semua yang login
owner = @request.auth.id                                # pemilik record
status = "published" || owner = @request.auth.id        # publik membaca yang terbit, pemilik membaca semuanya
@request.auth.verified = true                           # hanya akun terverifikasi
@request.body.owner = @request.auth.id                  # create: hanya boleh atas nama sendiri
created_at > @now-7d                                    # hanya 7 hari terakhir
```

## Kapan rule dinilai

- **`list`** dan **`view`**: rule menjadi filter. Record yang tidak lolos tidak muncul di `list`
  (respons tetap `200`, daftarnya lebih pendek), dan `view` menjawab `404`.
- **`create`**: record baru di-`INSERT` dalam transaksi, lalu rule dinilai terhadap barisnya.
  Gagal berarti `ROLLBACK`: tidak ada yang tersimpan. `@request.body.*` berisi body asli.
- **`update`**: rule dinilai terhadap record **sebelum** diubah; `@request.body.*` berisi nilai
  baru, jadi rule bisa membatasi perubahan (mis. melarang mengganti `owner`).
- **`delete`**: dinilai terhadap record yang akan dihapus.

Rule dan [JS hooks](/id/guide/hooks) berbeda peran: rule menjawab "boleh atau tidak", hooks
mengubah atau memvalidasi data. Untuk `create`, hook `before` berjalan **sebelum** rule dinilai;
untuk `update` dan `delete`, hook `before` hanya berjalan bila baris sudah lolos rule.

## Status code

KancilBase membedakan "harus login", "tidak boleh", dan "tidak ada" tanpa membocorkan keberadaan
record yang tidak boleh dilihat:

| Situasi | Status |
| --- | --- |
| Belum login (atau token tidak valid/kedaluwarsa) padahal rule bergantung pada `@request.auth` | `401` |
| `list` | selalu `200` (record yang tidak lolos tersaring diam-diam) |
| `view`, `update`, `delete` pada record yang **tidak boleh dilihat** pemanggil (atau tidak ada) | `404` |
| `update`, `delete` pada record yang boleh dilihat, tetapi operasinya ditolak rule | `403` |
| `create` ditolak rule | `403` |
| `delete` record yang masih dirujuk relasi lain | `409` |

Badan error selalu `{"code": <status>, "message": "…", "data": {…}}`, contohnya
`{"code":403,"message":"Rule menolak akses.","data":{}}`. Respons `401` membawa header
`WWW-Authenticate: Bearer`, dan token kedaluwarsa dijawab `401` bahkan untuk rule `@public`.

Contoh nyata pada collection dengan rule `create = @request.auth.id != "" && @request.body.owner = @request.auth.id`:

```text
anonim                      → 401
login, owner = id sendiri   → 200 (record dibuat)
login, owner = id orang lain → 403 (tidak ada yang tersimpan)
```

## Mengatur dan menguji rule

```bash
# Simpan (hanya operasi yang dikirim yang berubah; null mengosongkan)
curl -s -X PATCH $B/api/admin/collections/posts/rules -H "$H1" -H "$H2" -d '{
  "rules": {
    "list":   "status = \"published\" || owner = @request.auth.id",
    "view":   "status = \"published\" || owner = @request.auth.id",
    "create": "@request.auth.id != \"\"",
    "update": "owner = @request.auth.id",
    "delete": "owner = @request.auth.id"
  },
  "reason": "buka akses baca publik"
}'
```

- Rule yang salah dijawab `400` dengan posisinya: `data["rules.view"] = {"message": "Field “titel” tidak ada di posts.", "pos": 0}`.
- `POST …/rules/validate` memeriksa rule tanpa menyimpan (selalu `200`, hasil per operasi). Ia hanya
  memeriksa sintaks dan field; peringatan "tidak pernah lolos" bisa muncul untuk rule yang bergantung
  pada `@request.body` karena body belum diketahui saat validasi. Pastikan perilaku sebenarnya dengan
  simulasi di bawah.
- `POST …/rules/simulate` menjawab status yang akan diterima pemanggil tertentu (anonim, pengguna,
  atau superuser) beserta langkah keputusannya, memakai data asli tanpa mengubah apa pun.
- Setiap perubahan rule tercatat (siapa, kapan, sebelum/sesudah, alasan) dan tertulis di file
  migrasi `…_rules.sql`; riwayatnya ada di `GET …/rules/history`. Rule boleh diubah walau skema
  production terkunci.

Admin UI menyediakan editor rule, **Access Tester** (simulasi di atas), dan API Explorer.

## Hal yang perlu diwaspadai

- **Field `hidden`** boleh dipakai di rule untuk REST, tetapi collection seperti itu tidak bisa
  disiarkan ke pengguna biasa lewat [realtime](/id/guide/realtime) (langganan ditolak `403`
  `realtime_hidden_rule`).
- **`?filter=` tidak melewati rule**: filter dari klien digabung dengan rule (`AND`), jadi pemanggil
  hanya bisa mempersempit hasil yang memang boleh ia lihat.
- **Jangan menggabung input pengguna ke string filter.** Dari SDK pakai `pb.filter()`
  ([JS SDK](/id/guide/sdk)); dari kode lain, escape tanda kutip dan `\`.
