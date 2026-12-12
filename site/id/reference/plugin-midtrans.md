# Plugin Midtrans

Plugin resmi pembayaran lewat [Midtrans Snap](https://docs.midtrans.com/). Kode di
`internal/plugins/midtrans`; dimuat otomatis oleh `serve` (`builtinPlugins()`), **nonaktif** sampai
admin mengaktifkannya (`PATCH /api/admin/plugins/midtrans {"enabled": true}`).

## Pengaturan

| Pengaturan | Wajib | Isi |
| --- | --- | --- |
| `server_key` | ya | `SB-Mid-server-…` (sandbox) atau `Mid-server-…` (production). **Rahasia.** |
| `client_key` | tidak | `SB-Mid-client-…` / `Mid-client-…`; dikembalikan di respons checkout untuk Snap.js. |
| `production` | tidak | `true` = pakai `app.midtrans.com`; bawaan sandbox. Kunci sandbox dengan `production=true` (atau sebaliknya) dianggap belum dikonfigurasi. |
| `amount_source` | **ya** | `collection`: server membaca nominal dari record pesanan (aman, untuk production). `client`: nominal dari permintaan klien, **hanya diizinkan saat `KANCIL_ENV=dev`** (log peringatan tiap checkout). Kosong atau tidak valid: checkout ditolak **503** `payment_not_configured` dengan alasan yang jelas. |
| `order_collection` | bila `collection` | Collection pesanan. `order_id` di checkout adalah **id record** di collection ini. |
| `order_amount_field` | bila `collection` | Field `number` berisi nominal rupiah (bilangan bulat, > 0, di bawah batas penyedia). |
| `order_status_field` | tidak | Bila diisi, diperbarui setelah callback terverifikasi (lihat bawah). Pesanan yang sudah `paid` ditolak 409 `order_already_paid`. |

Nilai dibaca dari variabel lingkungan dulu, baru (hanya untuk pengaturan non-rahasia) dari `_plugins.config`:

```bash
export KANCIL_PLUGIN_MIDTRANS_SERVER_KEY=SB-Mid-server-xxxxxxxx
export KANCIL_PLUGIN_MIDTRANS_CLIENT_KEY=SB-Mid-client-xxxxxxxx
export KANCIL_PLUGIN_MIDTRANS_PRODUCTION=false
```

**`server_key` hanya dibaca dari variabel lingkungan.** Nilai yang tersimpan di `_plugins.config`
diabaikan (dan dihapus saat server start, dengan peringatan); `PATCH /api/admin/plugins/midtrans/config`
menolak kunci ini dengan 400 `secret_must_be_env`. `client_key` dan `production` boleh diubah lewat
endpoint itu (lihat [plugin-authoring.md](plugin-authoring.md)). Bila kunci kosong, salah format,
atau tidak cocok dengan mode, kedua endpoint menjawab **503** `plugin_not_configured` tanpa
menyebut nilai apa pun.

Pengaturan non-rahasia (`amount_source`, `order_*`) diisi lewat `PATCH /api/admin/plugins/midtrans/config`
atau variabel lingkungan (`KANCIL_PLUGIN_MIDTRANS_AMOUNT_SOURCE`, …); lihat [plugin-authoring.md](plugin-authoring.md).
Aplikasi yang memasang plugin dari kode sendiri bisa memakai `Options.Resolve` sebagai pengganti
`amount_source` (menerima nominal klien, atau 0 bila tidak dikirim).

## `POST /api/plugins/midtrans/checkout` (harus login)

```json
{ "order_id": "5f0c…uuid-record-pesanan",
  "customer": { "name": "Budi", "email": "budi@contoh.id", "phone": "08123456789" } }
```

Dengan `amount_source=collection`, `order_id` adalah id record pesanan dan **nominal dibaca server**
dari `order_amount_field` record itu. Record dibaca **sebagai pemanggil**, dengan rule `view`
collection pesanan: pesanan yang tidak boleh dilihat pemanggil (atau tidak ada) → **404**
`order_not_found`, sama seperti `GET` biasa. `amount` yang dikirim klien diabaikan sepenuhnya
(boleh dihilangkan). Nominal record bukan bilangan bulat > 0 → 422 `order_amount_invalid`. Dengan
`amount_source=client` (dev saja) bodynya `{ "order_id": "INV-001", "amount": 150000, … }`:
`order_id` 1–100 karakter, `amount` bilangan bulat rupiah 1 … 99.999.999.999. `customer` opsional;
field lain ditolak (400).

Balasan `201`:

```json
{ "id": "…uuid…", "order_id": "INV-001", "amount": 150000, "status": "pending",
  "token": "…snap token…", "redirect_url": "https://app.sandbox.midtrans.com/snap/v4/redirection/…",
  "client_key": "SB-Mid-client-…" }
```

- Satu panggilan = satu baris `_payment_transactions` (`plugin=midtrans`, `status=pending`,
  `method=snap`). **Id baris itu dikirim ke Midtrans sebagai `order_id`**, jadi pesanan yang sama
  boleh dicoba lagi (baris baru, id baru); nomor pesanan aplikasi dikirim sebagai `custom_field1`.
- Baris dibuat dan Midtrans dipanggil dalam satu transaksi: bila Midtrans gagal, tidak ada baris yatim.
  Midtrans menolak data (400/422, mis. email salah) → **422** `provider_rejected` dengan ≤ 5 pesan
  (disamarkan, ≤ 200 karakter). Server key salah, 5xx, atau jaringan → **500** generik; detail hanya di log.
- Redirect dari Midtrans tidak diikuti (header `Authorization` berisi server key).

> **Nominal tidak lagi dipercaya dari klien.** Tanpa `amount_source` yang valid checkout menjawab
> 503; `client` ditolak di luar `KANCIL_ENV=dev`. Rule `view` collection pesanan menentukan siapa
> yang boleh menagih pesanan itu, jadi buat rule seperti `owner = @request.auth.id`.

## `POST /api/plugins/midtrans/callback` (publik)

Daftarkan `https://<domain>/api/plugins/midtrans/callback` di Midtrans Dashboard → Settings →
Payment → Notification URL.

0. **Batas laju per IP** (alamat peer koneksi, bukan `X-Forwarded-For`): 300 callback per menit,
   dan 20 callback ditolak (tanda tangan salah) per 5 menit; melewatinya → **429** `rate_limited`
   dengan header `Retry-After`. Per instance (memori). Callback sah dari Midtrans berasal dari sedikit
   IP, jadi angkanya longgar; ubah lewat `midtrans.Options.Limits` bila perlu.
1. **Tanda tangan** `signature_key = SHA512(order_id + status_code + gross_amount + server_key)`
   dibandingkan konstan-waktu. Salah → **401** `invalid_signature`; baris yang masih `pending`
   ditandai `callback_check = invalid_signature`; baris `paid`/`refunded` tidak disentuh.
2. Order id bukan UUID atau tidak ada (untuk plugin ini) → 404 `transaction_not_found`.
3. **Nominal**: `gross_amount` harus sama dengan tagihan (pecahan selain nol ditolak) → bila tidak,
   **409** `amount_mismatch` dan status tidak berubah.
4. Status Midtrans → status transaksi:

| Midtrans | Hasil |
| --- | --- |
| `settlement` + `status_code 200` | `paid` |
| `capture` + `status_code 200` + `fraud_status accept` | `paid` |
| `capture` lain (challenge, tanpa fraud status) | tetap `pending` (pesan: ditahan untuk pemeriksaan fraud) |
| `pending` | `pending` |
| `deny`, `cancel`, `failure` | `failed` |
| `expire` | `expired` |
| `refund`, `partial_refund`, `chargeback`, `partial_chargeback` | `refunded` |
| status lain | diabaikan, balasan 200 (supaya Midtrans tidak mengulang) |

5. **Transisi**: `pending` boleh menjadi apa saja; `paid` hanya menjadi `refunded`; `failed`,
   `expired`, `refunded` adalah akhir. Notifikasi ganda atau terlambat tidak mengubah apa pun
   (200, `ignored: true` bila ditolak transisi). Baris dikunci `FOR UPDATE`, jadi notifikasi
   bersamaan berurutan.
6. Yang disimpan: `status`, `callback_check = verified`, `method` (= `payment_type`),
   `provider_ref` (= `transaction_id`, hanya diisi sekali), `paid_at` (waktu server saat pertama
   `paid`/`refunded`), `message`. Id penyedia yang sudah dipakai transaksi lain → **409**
   `provider_ref_conflict`.
7. **Status pesanan** (bila `order_status_field` diisi dan `amount_source=collection`): setelah baris
   transaksi berubah ke `paid`, `failed`, `expired`, atau `refunded`, field itu di record pesanan ditulis
   dengan nama status yang sama, **lewat jalur update record** (hook `onRecordBeforeUpdate`/`After…`
   berjalan dengan `e.system = true`, dan event realtime tertulis di outbox). Field harus bisa menerima
   nilai itu (mis. `select` dengan pilihan `unpaid, paid, failed, expired, refunded`). `pending` dan
   callback duplikat tidak menulis apa pun. Penulisan dilakukan dalam transaksi callback: bila gagal
   (galat database), callback batal dan Midtrans mengirim ulang. Pesanan yang sudah dihapus, atau
   field/nilai yang ditolak validasi, hanya dicatat di log supaya callback tidak gagal terus.

Balasan sukses `200`: `{ "ok": true, "status": "paid" }`.

Verifikasi Midtrans = tanda tangan SHA-512 dengan server key (rahasia, hanya dipegang server dan
Midtrans) ditambah pencocokan nominal; itu cukup untuk menolak notifikasi palsu, jadi plugin tidak
memanggil `GET /v2/{order_id}/status` lagi (berbeda dengan Xendit yang tokennya statis).

## Batas saat ini

- Hasil pembayaran ada di `_payment_transactions` (bukan collection, tidak lewat `/api/collections`);
  collection aplikasi hanya mendapat status lewat `order_status_field`. Superuser bisa melihatnya di admin UI (Plugins → Log pembayaran, `GET /api/admin/plugins/logs/payments`).
- Belum ada endpoint baca status/riwayat atau refund dari sisi aplikasi.
- Batas laju callback per instance (memori), bukan terpusat di database.
- `checkout` memanggil Midtrans selagi transaksi database terbuka (maks. batas waktu route, 5 detik).
