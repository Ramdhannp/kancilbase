# Plugin Xendit

Plugin resmi pembayaran lewat [Xendit Invoice](https://docs.xendit.co/). Kode di
`internal/plugins/xendit`; dimuat otomatis oleh `serve` (`builtinPlugins()`), **nonaktif** sampai
admin mengaktifkannya (`PATCH /api/admin/plugins/xendit {"enabled": true}`). Bagian yang sama
dengan plugin Midtrans ada di `internal/plugins/paykit` (validasi checkout, akses
`_payment_transactions`); lihat juga [plugin-midtrans.md](plugin-midtrans.md).

## Pengaturan

| Pengaturan | Wajib | Isi |
| --- | --- | --- |
| `secret_key` | ya | `xnd_development_…` atau `xnd_production_…` (izin tulis untuk invoice). **Rahasia.** Mode (uji/production) mengikuti kunci; tidak ada pengaturan `production`. |
| `callback_token` | ya | Token verifikasi callback dari Dashboard Xendit → Settings → Webhooks. 8–200 karakter, tanpa spasi. **Rahasia.** |
| `amount_source` | **ya** | `collection`: server membaca nominal dari record pesanan (aman, untuk production). `client`: nominal dari permintaan klien, **hanya diizinkan saat `KANCIL_ENV=dev`** (log peringatan tiap checkout). Kosong atau tidak valid: checkout ditolak **503** `payment_not_configured` dengan alasan yang jelas. |
| `order_collection` | bila `collection` | Collection pesanan. `order_id` di checkout adalah **id record** di collection ini. |
| `order_amount_field` | bila `collection` | Field `number` berisi nominal rupiah (bilangan bulat, > 0, di bawah batas penyedia). |
| `order_status_field` | tidak | Bila diisi, diperbarui setelah callback terverifikasi (lihat bawah). Pesanan yang sudah `paid` ditolak 409 `order_already_paid`. |

`secret_key` dan `callback_token` rahasia: hanya dibaca dari variabel lingkungan.

```bash
export KANCIL_PLUGIN_XENDIT_SECRET_KEY=xnd_development_xxxxxxxx
export KANCIL_PLUGIN_XENDIT_CALLBACK_TOKEN=token-dari-dashboard
```

Nilai yang tersimpan di `_plugins.config` oleh versi lama diabaikan dan dihapus saat server start
(dengan peringatan); `PATCH /api/admin/plugins/xendit/config` menolaknya dengan 400
`secret_must_be_env`. Bila salah satu
kosong atau salah format, kedua endpoint menjawab **503** `plugin_not_configured` tanpa menyebut
nilai apa pun.

Pengaturan non-rahasia (`amount_source`, `order_*`) diisi lewat `PATCH /api/admin/plugins/xendit/config`
atau variabel lingkungan (`KANCIL_PLUGIN_XENDIT_AMOUNT_SOURCE`, …); lihat [plugin-authoring.md](plugin-authoring.md).
Aplikasi yang memasang plugin dari kode sendiri bisa memakai `Options.Resolve` sebagai pengganti
`amount_source` (menerima nominal klien, atau 0 bila tidak dikirim).

## `POST /api/plugins/xendit/invoice` (harus login)

```json
{ "order_id": "5f0c…uuid-record-pesanan",
  "customer": { "name": "Budi", "email": "budi@contoh.id", "phone": "08123456789" } }
```

Dengan `amount_source=collection`, `order_id` adalah id record pesanan dan **nominal dibaca server**
dari `order_amount_field` record itu. Record dibaca **sebagai pemanggil** dengan rule `view`
collection pesanan: pesanan yang tidak boleh dilihat pemanggil (atau tidak ada) → **404**
`order_not_found`; sudah `paid` (bila `order_status_field` diisi) → 409 `order_already_paid`;
nominal record tidak valid → 422 `order_amount_invalid`. `amount` dari klien diabaikan. Dengan
`amount_source=client` (hanya `KANCIL_ENV=dev`) bodynya `{ "order_id": "INV-001", "amount": 150000, … }`:
`order_id` 1–100 karakter, `amount` bilangan bulat rupiah 1 … 1.000.000.000. `customer` opsional;
field lain ditolak (400). Balasan `201`:

```json
{ "id": "…uuid…", "order_id": "INV-001", "amount": 150000, "status": "pending",
  "invoice_id": "…id invoice Xendit…", "invoice_url": "https://checkout.xendit.co/web/…",
  "expiry_date": "2026-12-09T10:00:00.000Z" }
```

- Satu panggilan = satu baris `_payment_transactions` (`plugin=xendit`, `pending`, `method=invoice`)
  + satu invoice, dalam satu transaksi: bila Xendit gagal tidak ada baris yatim. **Id baris dikirim
  sebagai `external_id`** (pesanan yang sama boleh dicoba lagi); **id invoice Xendit disimpan di
  `provider_ref`**. Nomor pesanan masuk ke `description` ("Pesanan INV-001").
- Xendit menolak data (`API_VALIDATION_ERROR`, mis. nominal di bawah minimum) → **422**
  `provider_rejected` dengan pesan disamarkan (≤ 200 karakter). Secret key salah, 5xx, jaringan →
  **500** generik; detail hanya di log. Redirect tidak diikuti.

> **Nominal tidak lagi dipercaya dari klien**, seperti Midtrans: tanpa `amount_source` yang valid
> invoice menjawab 503 `payment_not_configured`, dan `client` ditolak di luar `KANCIL_ENV=dev`.

## `POST /api/plugins/xendit/callback` (publik)

Daftarkan `https://<domain>/api/plugins/xendit/callback` sebagai URL webhook **Invoice paid** dan
**Invoice expired** di Dashboard Xendit.

0. **Batas laju per IP** (alamat peer koneksi, bukan `X-Forwarded-For`): 300 callback per menit,
   dan 20 callback ditolak (token salah) per 5 menit; melewatinya → **429** `rate_limited` dengan
   header `Retry-After`. Per instance (memori); ubah lewat `xendit.Options.Limits`.
1. **Token**: header `X-Callback-Token` dibandingkan konstan-waktu dengan `callback_token`. Salah
   atau tidak ada → **401** `invalid_callback_token`; baris `pending` yang disebut `external_id`-nya
   ditandai `callback_check = invalid_signature` (baris `paid`, akhir, atau milik plugin lain tidak
   disentuh).
2. Body harus memuat `id` (id invoice) dan `external_id` (UUID transaksi); tidak ada/bukan UUID →
   400 / 404 `transaction_not_found`.
3. **Pencocokan**: `id` harus sama dengan `provider_ref` → bila tidak **409** `provider_ref_mismatch`.
   `amount` harus sama dengan tagihan (angka bulat; `150000.0` boleh, pecahan tidak) dan untuk
   status paid `paid_amount` (bila dikirim) juga → bila tidak **409** `amount_mismatch`.
4. Status Xendit → status transaksi (tidak peka huruf besar/kecil):

| Xendit | Hasil |
| --- | --- |
| `PAID`, `SETTLED` | `paid` |
| `PENDING` | `pending` |
| `EXPIRED` | `expired` |
| `FAILED` | `failed` |
| lain | diabaikan, balasan 200 |

   **Konfirmasi ulang ke Xendit**: Xendit tidak menandatangani body, jadi untuk status yang mengubah
   transaksi (`paid`, `failed`, `expired`) plugin memanggil `GET /v2/invoices/{id}` dengan secret
   key sebelum menandainya. `external_id` di Xendit harus sama dengan transaksi ini, `amount` sama
   dengan tagihan, dan status Xendit sama dengan yang dilaporkan callback; bila tidak → **409**
   `provider_mismatch` (juga bila Xendit menjawab 404 untuk invoice itu) dan status tidak berubah.
   Xendit tidak terjangkau atau menjawab 4xx/5xx lain → **503** `provider_unavailable` dengan
   `Retry-After`, supaya Xendit mengirim ulang. Konfirmasi dilewati untuk callback `pending`,
   duplikat/terlambat (tidak mengubah apa pun), dan callback palsu. Dilakukan di luar transaksi database.
5. **Transisi** dan idempotensi sama dengan Midtrans: `pending` → apa saja; `paid` hanya ke
   `refunded` (callback invoice tidak mengirim refund, jadi tidak terjadi lewat plugin ini);
   `failed`/`expired` akhir; callback ganda/terlambat/bersamaan tidak mengubah apa pun (baris
   dikunci `FOR UPDATE`).
6. Disimpan: `status`, `callback_check = verified`, `method` (`payment_method/payment_channel`,
   mis. `BANK_TRANSFER/BCA`; `invoice` bila tidak ada atau tidak masuk akal), `paid_at` (waktu
   server saat pertama `paid`), `message`.

7. **Status pesanan** (bila `order_status_field` diisi dan `amount_source=collection`): setelah transaksi
   berubah ke `paid`, `failed`, atau `expired`, field itu di record pesanan ditulis dengan nama status yang
   sama **lewat jalur update record** (hook berjalan dengan `e.system = true`, event realtime tertulis di
   outbox). Penulisan dalam transaksi callback: bila gagal, callback batal dan Xendit mengirim ulang.
   `pending`/duplikat tidak menulis; pesanan terhapus atau nilai yang ditolak validasi hanya dicatat di log.

Balasan sukses `200`: `{ "ok": true, "status": "paid" }`.

## Batas saat ini

- Hanya Invoice (bukan VA/e-wallet/QR langsung, bukan refund). Metode bayar dipilih pembeli di halaman invoice.
- Batas laju callback per instance (memori), bukan terpusat di database.
- Seperti Midtrans: hasil di `_payment_transactions` saja (bukan collection aplikasi; collection hanya
  mendapat status lewat `order_status_field`), tanpa endpoint baca dari sisi aplikasi (superuser bisa melihatnya di
  admin UI, Plugins → Log pembayaran); `invoice` memanggil Xendit selagi transaksi database terbuka.
