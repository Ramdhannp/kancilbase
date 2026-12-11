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

Nilai dibaca dari variabel lingkungan dulu, baru (hanya untuk pengaturan non-rahasia) dari `_plugins.config`:

```bash
export KANCIL_PLUGIN_MIDTRANS_SERVER_KEY=SB-Mid-server-xxxxxxxx
export KANCIL_PLUGIN_MIDTRANS_CLIENT_KEY=SB-Mid-client-xxxxxxxx
export KANCIL_PLUGIN_MIDTRANS_PRODUCTION=false
```

**`server_key` hanya dibaca dari variabel lingkungan.** Nilai yang tersimpan di `_plugins.config`
diabaikan (dan dihapus saat server start, dengan peringatan); `PATCH /api/admin/plugins/midtrans/config`
menolak kunci ini dengan 400 `secret_must_be_env`. `client_key` dan `production` boleh diubah lewat
endpoint itu (lihat `docs/plugin-authoring.md`). Bila kunci kosong, salah format,
atau tidak cocok dengan mode, kedua endpoint menjawab **503** `plugin_not_configured` tanpa
menyebut nilai apa pun.

## `POST /api/plugins/midtrans/checkout` (harus login)

```json
{ "order_id": "INV-001", "amount": 150000,
  "customer": { "name": "Budi", "email": "budi@contoh.id", "phone": "08123456789" } }
```

`order_id` 1–100 karakter (nomor pesanan di aplikasi), `amount` bilangan bulat rupiah 1 …
99.999.999.999, `customer` opsional. Field lain ditolak (400).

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

> **Nominal dipercaya dari permintaan.** Pengguna login mana pun bisa memanggil checkout dengan
> `amount` sembarang. Aplikasi yang memanggil endpoint ini dari browser harus memasang
> `midtrans.Options.Resolve` (di `builtinPlugins()`) yang membaca harga dari data pesanan, atau
> hanya memakai checkout dari kode server sendiri. Nominal yang dikembalikan `Resolve` menggantikan
> `amount` permintaan, baik di tabel maupun di Midtrans.

## `POST /api/plugins/midtrans/callback` (publik)

Daftarkan `https://<domain>/api/plugins/midtrans/callback` di Midtrans Dashboard → Settings →
Payment → Notification URL.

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

Balasan sukses `200`: `{ "ok": true, "status": "paid" }`.

Notifikasi bukan "sumber kebenaran" tunggal: untuk pembayaran bernilai besar, cek juga status ke
Midtrans (`GET /v2/{order_id}/status`) sebelum memenuhi pesanan. Pengecekan itu belum otomatis.

## Batas saat ini

- Tidak ada record otomatis di collection aplikasi (mis. hook `orders`); hasil pembayaran ada di
  `_payment_transactions` (bukan collection, tidak lewat `/api/collections`). Tampilan admin menyusul.
- Belum ada endpoint baca status/riwayat, refund dari sisi aplikasi, atau pengecekan status aktif ke Midtrans.
- Tanpa pembatasan laju; callback publik hanya dilindungi tanda tangan.
- `checkout` memanggil Midtrans selagi transaksi database terbuka (maks. batas waktu route, 5 detik).
