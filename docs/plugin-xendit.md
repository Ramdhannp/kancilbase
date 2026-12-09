# Plugin Xendit

Plugin resmi pembayaran lewat [Xendit Invoice](https://docs.xendit.co/). Kode di
`internal/plugins/xendit`; dimuat otomatis oleh `serve` (`builtinPlugins()`), **nonaktif** sampai
admin mengaktifkannya (`PATCH /api/admin/plugins/xendit {"enabled": true}`). Bagian yang sama
dengan plugin Midtrans ada di `internal/plugins/paykit` (validasi checkout, akses
`_payment_transactions`); lihat juga `docs/plugin-midtrans.md`.

## Pengaturan

| Pengaturan | Wajib | Isi |
| --- | --- | --- |
| `secret_key` | ya | `xnd_development_…` atau `xnd_production_…` (izin tulis untuk invoice). **Rahasia.** Mode (uji/production) mengikuti kunci; tidak ada pengaturan `production`. |
| `callback_token` | ya | Token verifikasi callback dari Dashboard Xendit → Settings → Webhooks. 8–200 karakter, tanpa spasi. **Rahasia.** |

Keduanya rahasia: hanya dibaca dari variabel lingkungan.

```bash
export KANCIL_PLUGIN_XENDIT_SECRET_KEY=xnd_development_xxxxxxxx
export KANCIL_PLUGIN_XENDIT_CALLBACK_TOKEN=token-dari-dashboard
```

Nilai yang tersimpan di `_plugins.config` oleh versi lama diabaikan dan dihapus saat server start
(dengan peringatan); `PATCH /api/admin/plugins/xendit/config` menolaknya dengan 400
`secret_must_be_env`. Bila salah satu
kosong atau salah format, kedua endpoint menjawab **503** `plugin_not_configured` tanpa menyebut
nilai apa pun.

## `POST /api/plugins/xendit/invoice` (harus login)

```json
{ "order_id": "INV-001", "amount": 150000,
  "customer": { "name": "Budi", "email": "budi@contoh.id", "phone": "08123456789" } }
```

`order_id` 1–100 karakter, `amount` bilangan bulat rupiah 1 … 1.000.000.000, `customer` opsional;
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

> **Nominal dipercaya dari permintaan** seperti Midtrans: pasang `xendit.Options.Resolve` di
> `builtinPlugins()` bila endpoint dipanggil dari browser.

## `POST /api/plugins/xendit/callback` (publik)

Daftarkan `https://<domain>/api/plugins/xendit/callback` sebagai URL webhook **Invoice paid** dan
**Invoice expired** di Dashboard Xendit.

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

5. **Transisi** dan idempotensi sama dengan Midtrans: `pending` → apa saja; `paid` hanya ke
   `refunded` (callback invoice tidak mengirim refund, jadi tidak terjadi lewat plugin ini);
   `failed`/`expired` akhir; callback ganda/terlambat/bersamaan tidak mengubah apa pun (baris
   dikunci `FOR UPDATE`).
6. Disimpan: `status`, `callback_check = verified`, `method` (`payment_method/payment_channel`,
   mis. `BANK_TRANSFER/BCA`; `invoice` bila tidak ada atau tidak masuk akal), `paid_at` (waktu
   server saat pertama `paid`), `message`.

Balasan sukses `200`: `{ "ok": true, "status": "paid" }`.

## Batas saat ini

- Hanya Invoice (bukan VA/e-wallet/QR langsung, bukan refund). Metode bayar dipilih pembeli di halaman invoice.
- Callback hanya dilindungi token (Xendit tidak menandatangani body); tidak ada konfirmasi ulang
  ke API Xendit (`GET /v2/invoices/{id}`) dan tidak ada pembatasan laju.
- Seperti Midtrans: hasil di `_payment_transactions` saja (bukan collection aplikasi), tanpa endpoint
  baca atau tampilan admin; `invoice` memanggil Xendit selagi transaksi database terbuka.
