# Plugin

Plugin adalah kode Go yang **dikompilasi ke dalam binary** KancilBase dan menambahkan hook record,
endpoint (`/api/plugins/<nama>/…`), dan job terjadwal. Berbeda dengan [JS hooks](/id/guide/hooks),
plugin tidak dimuat dari folder saat runtime: pemasangannya terjadi saat build, sedangkan
**mengaktifkan** dan mengatur plugin dilakukan saat runtime.

KancilBase membawa tiga plugin resmi. Semuanya **nonaktif** sampai kamu mengaktifkannya:

| Plugin | Untuk | Halaman |
| --- | --- | --- |
| `midtrans` | Pembayaran lewat Midtrans Snap | [Plugin Midtrans](/id/reference/plugin-midtrans) |
| `xendit` | Pembayaran lewat Xendit Invoice | [Plugin Xendit](/id/reference/plugin-xendit) |
| `otp-whatsapp` | Kirim dan verifikasi OTP lewat WhatsApp (Fonnte, Wablas, Twilio) | [Plugin OTP WhatsApp](/id/reference/plugin-otp-whatsapp) |

## Mengaktifkan dan mengatur

Lewat admin UI (**Plugins**) atau API admin:

```bash
curl -s $B/api/admin/plugins -H "$H1"                                   # daftar, status, skema pengaturan
curl -s -X PATCH $B/api/admin/plugins/midtrans -H "$H1" -H "$H2" -d '{"enabled": true}'
curl -s -X PATCH $B/api/admin/plugins/midtrans/config -H "$H1" -H "$H2" \
  -d '{"config": {"amount_source": "collection", "order_collection": "orders", "order_amount_field": "total"}}'
```

Endpoint plugin yang nonaktif menjawab `404`. Plugin yang aktif tetapi belum lengkap
pengaturannya menjawab `503` `plugin_not_configured`, tanpa menyebut nilai apa pun:

```text
POST /api/plugins/midtrans/checkout → 503 {"code":503,"message":"Plugin Midtrans belum dikonfigurasi.","data":{"code":"plugin_not_configured"}}
```

### Rahasia hanya dari environment

Pengaturan dibaca dari environment lebih dulu, dengan pola `KANCIL_PLUGIN_<NAMA>_<KUNCI>`:

```bash
export KANCIL_PLUGIN_MIDTRANS_SERVER_KEY=SB-Mid-server-xxxxxxxx
export KANCIL_PLUGIN_XENDIT_SECRET_KEY=xnd_development_xxxxxxxx
export KANCIL_PLUGIN_XENDIT_CALLBACK_TOKEN=token-dari-dashboard
export KANCIL_PLUGIN_OTP_WHATSAPP_API_KEY=kunci-dari-dashboard-provider
```

Pengaturan yang bertanda **rahasia** (kunci API, token callback) **tidak pernah** disimpan di
database dan ditolak oleh `PATCH …/config` (`400` `secret_must_be_env`); hanya pengaturan
non-rahasia (mode, collection pesanan, template, dsb.) yang boleh diatur lewat admin UI atau API.
Ini berbeda dengan client secret OAuth2, yang memang disimpan di database
(lihat [Auth](/id/guide/auth#catatan-keamanan)).

## Pembayaran (Midtrans dan Xendit)

Alur untuk kedua plugin sama:

1. Buat collection pesanan (mis. `orders`) dengan field `number` berisi nominal rupiah.
2. Atur `amount_source = collection`, `order_collection`, dan `order_amount_field`. Dengan
   `collection`, **server membaca nominal dari record pesanan**, bukan dari klien. Mode `client`
   (nominal dari permintaan) hanya diizinkan saat `KANCIL_ENV=dev`.
3. Klien yang sudah login memanggil `POST /api/plugins/midtrans/checkout` (atau
   `POST /api/plugins/xendit/invoice`) dengan `{ "order_id": "<id record pesanan>" }`. Pesanan dibaca
   **sebagai pemanggil** dengan rule `view` collection pesanan.
4. Balasan `201` berisi tautan pembayaran (`redirect_url` / `invoice_url`). Arahkan pengguna ke sana.
5. Daftarkan callback di dashboard penyedia: `https://<domain>/api/plugins/midtrans/callback` atau
   `…/xendit/callback`. Callback diverifikasi (signature Midtrans, callback token Xendit) sebelum
   status transaksi dan, bila `order_status_field` diisi, status pesanan diperbarui.

Setiap transaksi tercatat di `_payment_transactions`, terlihat di admin UI **Plugins → Log
pembayaran**. Kode galat, batas nominal, dan batas yang belum didukung ada di halaman masing-masing
plugin.

## OTP WhatsApp

`POST /api/plugins/otp-whatsapp/send` mengirim kode ke nomor telepon, dan
`POST /api/plugins/otp-whatsapp/verify` memverifikasinya. Plugin ini hanya **membuktikan kepemilikan
nomor**: ia tidak membuat akun atau token login. Gabungkan dengan [JS hooks](/id/guide/hooks) atau
kode aplikasimu bila ingin menjadikannya login. Rincian provider, batas laju, dan kode galat ada
di [Plugin OTP WhatsApp](/id/reference/plugin-otp-whatsapp).

## Menulis plugin sendiri

Plugin Go bisa mendaftarkan hook record, endpoint, job, dan skema pengaturan. Panduannya ada di
[Menulis plugin Go](/id/reference/plugin-authoring) (dengan contoh `slugartikel`) dan
[Hook plugin](/id/reference/plugin-hooks). Karena plugin dikompilasi ke binary, memakainya berarti
membangun binary sendiri dari kode sumber.
