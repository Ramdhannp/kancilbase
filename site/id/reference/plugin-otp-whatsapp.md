# Plugin OTP WhatsApp

Plugin resmi untuk mengirim kode OTP lewat WhatsApp dan memverifikasinya. Kode di
`internal/plugins/otpwhatsapp`; dimuat otomatis oleh `serve` (`builtinPlugins()`), **nonaktif**
sampai admin mengaktifkannya (`PATCH /api/admin/plugins/otp-whatsapp {"enabled": true}`). Log
permintaan ada di tabel `_otp_logs` (lihat [plugins-schema.md](plugins-schema.md)).

Plugin hanya **membuktikan nomor telepon**: hasil verifikasi dicatat di `_otp_logs` dan dikembalikan
ke pemanggil. Plugin tidak menerbitkan token login, tidak membuat user, dan tidak mengubah sesi.

## Pengaturan

| Pengaturan | Wajib | Isi |
| --- | --- | --- |
| `provider` | ya | `fonnte`, `wablas`, atau `twilio` (huruf besar/kecil tidak dibedakan). |
| `api_key` | ya | Kunci API provider, 8+ karakter tanpa spasi. Twilio: `AccountSID:AuthToken`. **Rahasia.** |
| `sender` | Twilio | Nomor pengirim WhatsApp Twilio, format `+14155238886`. |
| `provider_url` | tidak | Alamat dasar provider (Wablas: server milik Anda). Harus `https`, tanpa user/query. Bawaan Wablas `https://console.wablas.com`. |
| `otp_ttl_minutes` | tidak | Masa berlaku kode, 1–10 menit (bawaan 5). |
| `template` | tidak | Isi pesan; wajib memuat <code v-pre>{{code}}</code>, boleh <code v-pre>{{minutes}}</code>; maksimal 300 karakter, tanpa karakter kontrol selain baris baru. |

Dibaca dari variabel lingkungan dulu, baru (kecuali `api_key`) dari `_plugins.config`:

```bash
export KANCIL_PLUGIN_OTP_WHATSAPP_PROVIDER=fonnte
export KANCIL_PLUGIN_OTP_WHATSAPP_API_KEY=kunci-dari-dashboard-provider
```

**`api_key` hanya dibaca dari variabel lingkungan**: nilai di `_plugins.config` diabaikan dan dihapus
saat server start (dengan peringatan), dan `PATCH /api/admin/plugins/otp-whatsapp/config` menolaknya
dengan 400 `secret_must_be_env`. Pengaturan lain boleh diubah lewat endpoint itu. Bila salah satu
pengaturan kosong atau salah format, kedua endpoint menjawab **503** `plugin_not_configured` tanpa
menyebut nilai apa pun dan tanpa mencatat apa-apa.

## `POST /api/plugins/otp-whatsapp/send` (publik)

```json
{ "phone": "0812-3456-7890", "purpose": "login" }
```

`purpose`: `login`, `register`, atau `reset`. Nomor boleh `0812…`, `62812…`, `+62812…`, atau `0062812…` (awalan `00`)
(spasi, `-`, `.`, dan tanda kurung diabaikan); disimpan dan dikirim sebagai E.164 (9–15 digit).
Field lain ditolak (400).

Berhasil → **201**:

```json
{ "request_id": "…uuid…", "phone": "+62812****7890", "purpose": "login",
  "expires_at": "2026-12-08T10:05:00Z", "expires_in": 300 }
```

Kode **tidak** ada di respons. `request_id` dipakai pada `verify`.

| Status | `data.code` | Arti |
| --- | --- | --- |
| 400 | `invalid_request` | Body, nomor, atau `purpose` tidak valid. |
| 429 | `rate_limited` | Kena batas laju; `retry_after_seconds` berisi jeda (detik). |
| 502 | `send_failed` | Provider menolak atau tidak terjangkau. Baris log menjadi `send_failed`. |
| 503 | `plugin_not_configured` | Pengaturan belum lengkap. |

### Batas laju

Dihitung dengan jam database dan kunci advisory per nomor, jadi benar untuk beberapa instance dan
permintaan paralel:

- **Jeda** 30 detik antar permintaan untuk nomor yang sama.
- **Per nomor** 3 permintaan per 10 menit.
- **Global** 120 permintaan per menit untuk seluruh plugin (pagar terakhir terhadap biaya pesan).

`send_failed` ikut dihitung (provider tetap bisa menagih). Permintaan yang dibatasi dicatat sebagai
`rate_limited`, paling sering sekali semenit per nomor, dan tidak ikut dihitung.

Kode baru untuk nomor dan `purpose` yang sama membuat kode lama berstatus `expired`
("Digantikan kode baru"); `purpose` lain tidak terpengaruh.

## `POST /api/plugins/otp-whatsapp/verify` (publik)

```json
{ "request_id": "…uuid…", "phone": "0812-3456-7890", "code": "123456" }
```

Berhasil → **200** `{ "verified": true, "request_id": "…", "phone": "+62812****7890", "purpose": "login" }`
dan baris menjadi `verified`. Kode hanya berlaku sekali.

| Status | `data.code` | Arti |
| --- | --- | --- |
| 400 | `invalid_request` | `request_id` bukan UUID, nomor tidak valid, atau kode bukan 6 digit. |
| 400 | `invalid_code` | Kode salah (`attempts_left` = sisa percobaan), **atau** id tidak dikenal / nomor tidak cocok / kode sudah selesai. |
| 400 | `code_expired` | Lewat masa berlaku; baris menjadi `expired`. |
| 429 | `too_many_attempts` | Kode salah ke-5; baris menjadi `failed` dan kode tidak bisa dipakai lagi. |

Id tidak dikenal, nomor tidak cocok, dan kode yang sudah selesai dijawab **sama** (`invalid_code`
tanpa `attempts_left`) dan **tidak** menyentuh penghitung percobaan: orang yang hanya tahu
`request_id` tidak bisa menghabiskan percobaan pemilik kode atau menebak apakah id ada. Baris
dikunci (`FOR UPDATE`), jadi tebakan paralel tidak bisa melewati batas 5 percobaan.

## Cara kerja kode

Tabel `_otp_logs` tidak punya kolom untuk kode, jadi kode **tidak disimpan**. Kode 6 digit
diturunkan dengan `HMAC-SHA256(kunci, id ‖ hash nomor ‖ purpose)` dan dihitung ulang saat verifikasi.
Kunci diambil dari `Options.Key`, atau diturunkan dari secret JWT server (`_settings`) dengan label
`kancilbase/otp-whatsapp/v1`; semua instance dengan database yang sama memakai kunci yang sama.
Akibatnya:

- Mengganti secret server membatalkan semua kode yang sedang berlaku (aman; pengguna meminta ulang).
- Kebocoran isi `_otp_logs` tidak membuka kode apa pun; tanpa kunci server, `phone_hash` pun tidak
  bisa dibalik dengan menebak nomor.
- Peluang menebak benar dalam 5 percobaan = 5 / 1.000.000 per kode.

## Provider

| Provider | Endpoint | Autentikasi |
| --- | --- | --- |
| `fonnte` | `POST https://api.fonnte.com/send` (form `target`, `message`) | Header `Authorization: <api_key>`; sukses = `{"status":true}`. |
| `wablas` | `POST {provider_url}/api/send-message` (JSON `phone`, `message`) | Header `Authorization: <api_key>`; sukses = `{"status":true}`. |
| `twilio` | `POST https://api.twilio.com/2010-04-01/Accounts/{SID}/Messages.json` (`To`, `From` = `whatsapp:+…`, `Body`) | Basic `SID:Token`; sukses = 201 dengan `sid`. |

Semua adapter: batas waktu 10 detik, **redirect tidak diikuti** (kunci API ada di header), dan galat
dari provider diganti pesan generik (tanpa kunci, nomor, isi pesan, atau alamat) sebelum masuk log
atau respons. Provider lain dapat didaftarkan lewat `Options.Providers` (antarmuka `Provider`).

## Batas saat ini

- Adapter Fonnte, Wablas, dan Twilio **hanya diuji terhadap server tiruan** dari dokumentasi publik
  mereka; belum pernah dipanggil ke API sungguhan. Coba dulu dengan nomor sendiri.
- Endpoint publik bisa disalahgunakan untuk menghabiskan kuota pesan; batas laju per nomor dan
  global hanya membatasi, bukan mencegah. Tambahkan pembatasan per IP/CAPTCHA di depan bila perlu.
- Tidak ada token atau sesi yang diterbitkan, dan tidak ada endpoint baca log dari sisi aplikasi (superuser
  bisa melihat `_otp_logs` di admin UI, Plugins → Log OTP, `GET /api/admin/plugins/logs/otp`).
- Pesan dikirim selagi transaksi database terbuka (maksimal 10 detik per permintaan; kunci per nomor).
- Hanya satu `template` untuk semua `purpose`, dan hanya bahasa yang Anda tulis sendiri.
