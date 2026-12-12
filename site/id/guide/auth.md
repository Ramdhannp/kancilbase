# Auth

Ada dua jenis akun yang terpisah:

- **Superuser** (`_superusers`): pengelola server. Mengakses `/api/admin/*` dan admin UI, dan
  melewati semua rule. Dibuat lewat halaman setup atau `kancil superuser create`.
- **Pengguna aplikasi**: record di collection bertipe `auth` (bawaan: `users`). Hak aksesnya
  ditentukan [rule](/id/guide/rules) lewat `@request.auth.*`.

Login memakai **access token** (JWT, berlaku 15 menit) dan **refresh token** (berlaku 7 hari,
berotasi). Kirim access token di header `Authorization: Bearer <token>`.

## Pendaftaran

Pendaftaran adalah `create` biasa di collection auth, jadi rule `create`-nya menentukan siapa
yang boleh mendaftar. Bawaannya terkunci; buka dengan `@public` untuk pendaftaran mandiri:

```bash
curl -s -X PATCH $B/api/admin/collections/users/rules -H "$H1" -H "$H2" -d '{"rules":{"create":"@public"}}'

curl -s -X POST $B/api/collections/users/records -H "$H2" -d '{
  "email": "ani@contoh.id", "password": "rahasia-panjang-1",
  "passwordConfirm": "rahasia-panjang-1", "name": "Ani"
}'
# {"created_at":"…","email":"ani@contoh.id","id":"4a8d147c-…","name":"Ani","updated_at":"…","verified":false}
```

Email unik tanpa membedakan huruf besar/kecil. Password minimal 10 karakter dan lolos kebijakan
yang sama dengan superuser (tidak memuat email, bukan password umum, bukan satu karakter
berulang). Respons tidak pernah memuat `password` atau `password_hash`. Bila email sudah
dikonfigurasi, email verifikasi dikirim otomatis (lihat di bawah).

## Login dengan password

```bash
curl -s -X POST $B/api/collections/users/auth-with-password -H "$H2" \
  -d '{"identity":"ani@contoh.id","password":"rahasia-panjang-1"}'
```

```json
{
  "token": "eyJhbGciOi…",
  "refreshToken": "rt_…",
  "collection": "users",
  "record": { "id": "4a8d147c-…", "email": "ani@contoh.id", "name": "Ani", "verified": false, "created_at": "…", "updated_at": "…" },
  "expiresAt": "2026-12-12T03:40:07Z",
  "refreshExpiresAt": "2026-12-19T03:25:07.530095Z"
}
```

- Endpoint yang sama dipakai superuser dengan collection `_superusers`.
- Email salah dan password salah dijawab sama (`400`, `"Email atau password salah."`), supaya
  keberadaan akun tidak bisa ditebak.
- Login gagal dibatasi **per instance**: 5 kali per menit untuk kombinasi IP + collection + email, dan
  20 kali per 5 menit per IP. Lewat batas, respons `429` dengan header `Retry-After`. Di belakang
  proxy, daftarkan `KANCIL_TRUSTED_PROXIES` supaya IP klien yang benar yang dihitung.

## Refresh token berotasi

```bash
curl -s -X POST $B/api/collections/users/auth-refresh -H "$H2" -d '{"refreshToken":"rt_…"}'
```

Respons berbentuk sama dengan login dan berisi refresh token **baru**; yang lama langsung tidak
berlaku. Masa sesi (`refreshExpiresAt`) tidak bergeser, jadi pengguna tetap harus login ulang
setelah 7 hari. Memakai ulang refresh token lama di luar jeda singkat (30 detik, untuk permintaan
serentak yang sah) dianggap pencurian: **seluruh sesinya dicabut**. Kegagalan dijawab `401` dengan
`data.reason`: `expired` (masa sesi habis) atau `revoked` (dicabut, dipakai ulang, atau tak dikenal).

Menyimpan refresh token di klien punya trade-off keamanan; lihat [Catatan keamanan](#catatan-keamanan).
Bila memakai [JS SDK](/id/guide/sdk), refresh dilakukan otomatis.

## Logout dan sesi

```bash
# Keluar dari perangkat ini (token boleh sudah kedaluwarsa); 204 bila berhasil
curl -s -X POST $B/api/collections/users/auth-logout -H "Authorization: Bearer $USER_TOKEN"
# Keluar dari semua perangkat
curl -s -X POST $B/api/collections/users/auth-logout -H "$H2" -d '{"refreshToken":"rt_…","all":true}'

GET    /api/collections/users/sessions        # sesi aktif milik sendiri (penanda "current")
DELETE /api/collections/users/sessions/{id}   # keluarkan satu perangkat
DELETE /api/collections/users/sessions        # keluarkan semua perangkat lain
```

Mengganti password mencabut semua sesi lain akun itu, kecuali sesi yang dipakai untuk menggantinya.
Superuser bisa melihat dan mencabut sesi siapa pun lewat admin UI (`/api/admin/sessions`).

## Mengganti password atau email

Pengguna yang sudah login mengganti `password` atau `email` miliknya lewat update record biasa
(`PATCH /api/collections/users/records/{id}`, diizinkan rule `update` collection). Supaya access token
yang dicuri tidak bisa menjadi pengambilalihan akun permanen, perubahan ini juga butuh **password
saat ini** di field `oldPassword`:

```bash
curl -s -X PATCH $B/api/collections/users/records/$USER_ID -H "$H2" -H "Authorization: Bearer $USER_TOKEN" \
  -d '{"oldPassword":"a-long-secret-1","password":"a-new-long-secret-2","passwordConfirm":"a-new-long-secret-2"}'
# oldPassword tidak ada atau salah → 400 {"data":{"oldPassword":{"message":"…"}}}
# terlalu banyak percobaan salah   → 429 dengan Retry-After
```

- `oldPassword` wajib bila body mengubah `password`, atau mengganti `email` ke alamat yang berbeda
  (alamat yang sama, atau hanya beda huruf besar-kecil, tidak membutuhkannya). Field lain tidak
  pernah membutuhkannya.
- `oldPassword` yang salah dihitung di pembatas laju yang sama dengan login (5 kegagalan per 60 detik
  per akun, 20 per 5 menit per IP); setelah itu jawabannya `429` walau passwordnya benar.
- Pemeriksaan memakai password **akun target**, setelah rule `update` mengizinkan request. Pemanggil
  yang bukan pemilik tetapi lolos rule `update` kustom juga butuh password akun target, jadi praktis
  hanya pemilik (atau superuser) yang bisa. Untuk "admin mereset password orang lain" pakai sesi
  superuser, atau [reset password lewat email](#verifikasi-email-dan-reset-password).
- Superuser (API admin atau token superuser) tidak butuh `oldPassword`; akun superuser sendiri memakai
  `PATCH /api/admin/me` dengan `currentPassword`.
- `oldPassword` tidak pernah disimpan, dikembalikan, atau dicatat di log, dan tidak terlihat oleh rule
  (`@request.body.*`) maupun JS hook. Perubahan oleh kode server di hook berjalan dengan hak penuh dan
  tidak terkena aturan ini. Reset password lewat token email juga tidak membutuhkannya.
- Ini **perubahan yang tidak kompatibel** bagi klien yang mengganti password atau email tanpa
  `oldPassword`. Dengan [JS SDK](/id/guide/sdk#mengganti-password-atau-email) kirim `oldPassword` ke
  `update()`.

## Verifikasi email dan reset password

Butuh SMTP. Pengaturan non-rahasia (server, port, mode TLS, pengirim, `app.url`) disimpan di
database lewat admin UI **Settings → Email** atau `PATCH /api/admin/settings/email`; username dan
password SMTP **hanya dari environment**: `KANCIL_SMTP_USERNAME` dan `KANCIL_SMTP_PASSWORD`.

```bash
curl -s -X PATCH $B/api/admin/settings/email -H "$H1" -H "$H2" -d '{
  "appUrl": "https://app.contoh.id", "host": "smtp.contoh.id", "port": 587,
  "tls": "starttls", "from": "no-reply@contoh.id", "fromName": "Contoh"
}'
```

`tls` berisi `starttls` (port 587, bawaan), `tls` (TLS sejak awal, port 465), atau `none` (hanya
untuk dev, mis. Mailpit). Admin UI menyediakan tombol **kirim email tes**. Selama `host`, `from`,
dan `appUrl` belum lengkap, permintaan email dijawab `503` dengan `data.code = smtp_not_configured`
dan daftar `missing`.

| Langkah | Endpoint |
| --- | --- |
| Kirim ulang verifikasi | `POST /api/collections/{c}/request-verification` `{ "email" }` → `204` |
| Konfirmasi verifikasi | `POST /api/collections/{c}/confirm-verification` `{ "token" }` → `{ "email" }` |
| Minta reset password | `POST /api/collections/{c}/request-password-reset` `{ "email" }` → `204` (juga untuk `_superusers`) |
| Konfirmasi reset | `POST /api/collections/{c}/confirm-password-reset` `{ "token", "password", "passwordConfirm" }` → `{ "email" }` |

- Permintaan selalu dijawab `204` untuk alamat yang valid, ada atau tidaknya akunnya, dan dibatasi
  per alamat dan per IP (`429`).
- Token verifikasi berlaku 24 jam, token reset 1 jam, sekali pakai.
- Tautan di email dibangun dari `appUrl` (bukan dari header `Host`), dan menunjuk ke halaman akun
  publik di admin UI: `<appUrl>/_/#/auth/verify?token=…&collection=…` dan `…/auth/reset?…`.
  Aplikasimu yang punya halaman sendiri bisa memanggil endpoint konfirmasi di atas langsung.
- Template email (subjek dan isi) bisa diubah; variabel yang tersedia: <code v-pre>{{.Email}}</code>, <code v-pre>{{.Link}}</code>,
  <code v-pre>{{.ExpiresIn}}</code>.
- `verified` bisa dipakai di rule, mis. `@request.auth.verified = true`.

## OAuth2 (Google dan GitHub)

1. Di consent screen provider, daftarkan redirect URL persis seperti yang ditampilkan admin UI
   (**Settings → OAuth2**) atau `GET /api/admin/settings/oauth2` pada `redirectUrl`:
   `<URL publik>/api/oauth2-redirect`. Atur `KANCIL_PUBLIC_URL` agar alamat itu benar.
2. Simpan client ID dan secret, lalu aktifkan:

   ```bash
   curl -s -X PATCH $B/api/admin/settings/oauth2 -H "$H1" -H "$H2" \
     -d '{"google":{"enabled":true,"clientId":"…apps.googleusercontent.com","clientSecret":"…"}}'
   ```

3. Cek metode yang tersedia: `GET /api/collections/users/auth-methods` →
   `{ "password": true, "oauth2": [{ "name": "google", "label": "Google", "configured": true }, …], "emailEnabled": …, "signupOpen": … }`.

Alurnya: peramban membuka `GET /api/collections/users/auth-with-oauth2/google?redirect=/halaman-saya`
(redirect harus **path di server KancilBase**; URL penuh ditolak). KancilBase mengalihkan ke
provider (dengan PKCE), provider kembali ke `/api/oauth2-redirect`, lalu peramban diarahkan ke
`redirect` dengan `?oauth_code=…` (berlaku 60 detik) atau `?error=<kode>`. Tukar kodenya:

```bash
curl -s -X POST $B/api/collections/users/auth-with-oauth2-code -H "$H2" -d '{"code":"…"}'
# respons sama dengan auth-with-password
```

Kode galat: `access_denied`, `state_mismatch`, `not_configured`, `not_linked`, `email_unverified`,
`signup_closed`, `provider_error`.

Aturan akun: email di provider **harus terverifikasi**. Bila akun dengan email itu sudah ada, ia
dipakai (akun yang belum terverifikasi diambil alih dengan aman: password lamanya diganti acak dan
sesi lamanya dicabut). Bila belum ada, akun baru dibuat **hanya jika rule `create` collection
mengizinkan pendaftaran anonim**; selain itu `signup_closed`. Superuser lewat OAuth2 hanya bila
akunnya sudah ada.

## Catatan keamanan

- **Refresh token di klien.** Admin UI menyimpan refresh token superuser di `localStorage`, dan
  `LocalStorageAuthStore` di SDK menyimpan refresh token pengguna di `localStorage`. Itu trade-off:
  skrip yang berhasil disuntikkan (XSS) di origin yang sama bisa membacanya. Mitigasi: Content
  Security Policy yang ketat, jangan menyisipkan HTML/skrip pihak ketiga yang tidak tepercaya,
  dan hindari `LocalStorageAuthStore` bila tidak perlu (penyimpanan memori default SDK hilang saat
  tab ditutup). Pengguna bisa mencabut sesi lewat endpoint sesi di atas. Access token yang dicuri
  saja tidak cukup untuk mengganti password atau email, karena itu butuh password saat ini
  ([Mengganti password atau email](#mengganti-password-atau-email)).
- **Token di query realtime.** `EventSource` tidak bisa mengirim header, jadi peramban mengirim
  access token lewat `?token=` di `/api/realtime`. Log request KancilBase hanya mencatat **path**,
  tanpa query, tetapi log proxy atau load balancer di depannya bisa mencatat URL lengkap. Atur
  proxy agar tidak mencatat query untuk path itu. Access token berumur 15 menit, dan stream ditutup
  tepat saat token habis. Lihat [Realtime](/id/guide/realtime).
- **Secret OAuth2 ada di database.** Client secret disimpan di tabel pengaturan lewat
  `PATCH settings/oauth2` (tanpa enkripsi di database; tidak pernah dikembalikan ke klien). Secret
  plugin dan kredensial SMTP, sebaliknya, hanya dibaca dari environment. Lindungi akses ke database
  dan cadangannya, dan putar (rotate) secret provider bila bocor.
