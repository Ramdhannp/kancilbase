# Referensi environment

Semua variabel lingkungan `KANCIL_*` yang dibaca KancilBase, ditambah `DATABASE_URL`. Halaman ini
**diperiksa otomatis di CI** terhadap kode (`go run ./scripts/envdocs`): variabel baru di kode yang
belum ditulis di sini membuat build situs gagal.

Urutan prioritas untuk pengaturan yang punya flag: **flag** → **variabel lingkungan** → berkas
`kancil.json` (hanya `env`, `migrationsDir`, `writeMigrationFiles`, `warnRuleDrift`) → bawaan.
Variabel bertanda 🔒 berisi rahasia: isi lewat mekanisme rahasia platformmu (Docker/Kubernetes
secret, secret manager), jangan di-commit, dan jangan diteruskan sebagai flag.

## Database

| Variabel | Bawaan | Keterangan |
| --- | --- | --- |
| `DATABASE_URL` 🔒 | — | Koneksi PostgreSQL 14+, mis. `postgres://user:pass@host:5432/db?sslmode=require`. Wajib untuk `serve`, `migrate`, dan `superuser`; opsional untuk `dev` (kosong = Postgres lokal otomatis). Sengaja **bukan flag** supaya password tidak masuk riwayat shell. |

## Inti server

| Variabel | Flag | Bawaan | Keterangan |
| --- | --- | --- | --- |
| `KANCIL_ENV` | `--env` | `dev` | `dev` atau `production` (`prod` diterima). Di `production` perubahan skema lewat admin UI/API dikunci, file migrasi tidak ditulis otomatis, dan peringatan keamanan startup aktif. **Image Docker tidak mengisinya**, jadi tanpa `-e KANCIL_ENV=production` server berjalan sebagai `dev`. |
| `KANCIL_HTTP` | `--http` | `:8090` | Alamat dengar HTTP. KancilBase tidak menangani TLS: pasang reverse proxy di depannya. |
| `KANCIL_PUBLIC_URL` | `--public-url` | kosong | URL publik server (yang dilihat klien), mis. `https://api.contoh.id`. Dipakai untuk redirect URI OAuth2, contoh API di admin UI, dan banner startup. Tidak pernah diambil dari header `Host` atau `X-Forwarded-Host`. |
| `KANCIL_CONFIG` | `--config` | `./kancil.json` | Path berkas konfigurasi. Kunci tak dikenal di dalamnya ditolak. |
| `KANCIL_MIGRATIONS_DIR` | `--migrations-dir` | `./migrations` | Folder file migrasi proyek. Image Docker: `/app/migrations`. |
| `KANCIL_WRITE_MIGRATIONS` | — | `true` | Tulis perubahan skema dari admin UI/API sebagai file migrasi. Hanya berlaku di `dev`; di `production` selalu mati. |
| `KANCIL_WARN_RULE_DRIFT` | — | `true` | Peringatkan saat startup bila rule di database berbeda dari yang dihasilkan file migrasi (mis. rule diubah langsung di production). |
| `KANCIL_HOOKS_DIR` | `--hooks-dir` | `./kb_hooks` | Folder [JS hooks](/id/guide/hooks); harus sudah ada saat start. Image Docker: `/app/kb_hooks`. |

## Jaringan dan proxy

| Variabel | Flag | Bawaan | Keterangan |
| --- | --- | --- | --- |
| `KANCIL_TRUSTED_PROXIES` | `--trusted-proxies` | kosong | Daftar CIDR proxy/load balancer tepercaya, dipisah koma. Hanya dari sana `X-Forwarded-For` dan `X-Forwarded-Proto` dipercaya. Lihat [Reverse proxy](/id/production/proxy). |
| `KANCIL_CORS_ORIGINS` | `--cors-origins` | kosong (tanpa CORS) | Origin yang boleh memanggil API dari peramban: daftar `skema://host[:port]` dipisah koma, atau `*`. `/api/admin/*` dan `/_/` tidak pernah ikut CORS. Lihat [CORS](/id/production/cors). |

## Pemeliharaan dan realtime

| Variabel | Flag | Bawaan | Keterangan |
| --- | --- | --- | --- |
| `KANCIL_HOUSEKEEPING_INTERVAL` | `--housekeeping-interval` | `10m` | Jarak putaran pembersihan sesi, token, outbox, dan tabel sistem lain (durasi Go: `90s`, `10m`). Lihat [Pembersihan berkala](/id/production/housekeeping). |
| `KANCIL_REALTIME_OUTBOX_TTL` | `--realtime-outbox-ttl` | `5m` | Umur event di outbox = jendela replay `Last-Event-ID`. |
| `KANCIL_REALTIME_MAX_TOPICS` | `--realtime-max-topics` | `25` | Topik per koneksi realtime (`0` = bawaan, negatif = tanpa batas). |
| `KANCIL_REALTIME_ANON_MAX` | `--realtime-anon-max` | `1000` | Koneksi realtime anonim per instance (`0` = bawaan, negatif = tanpa batas). |
| `KANCIL_REALTIME_ANON_PER_IP` | `--realtime-anon-per-ip` | `20` | Koneksi realtime anonim per alamat IP (`0` = bawaan, negatif = tanpa batas). |

## Berkas dan storage

| Variabel | Flag | Bawaan | Keterangan |
| --- | --- | --- | --- |
| `KANCIL_STORAGE_DIR` | `--storage-dir` | `./kb_storage` | Folder berkas untuk driver `local`. Wajib berupa volume persisten dan, untuk beberapa instance, bersama (atau pakai `s3`). |
| `KANCIL_FILE_SECRET` 🔒 | — | diturunkan dari secret JWT | Kunci HMAC URL berkas bertanda tangan, minimal 32 byte (mis. `openssl rand -hex 32`). Set sama di semua instance. |
| `KANCIL_S3_ACCESS_KEY` 🔒 | — | kosong | Access key driver `s3`. Endpoint, region, dan bucket diatur di database (Settings → Storage). |
| `KANCIL_S3_SECRET_KEY` 🔒 | — | kosong | Secret key driver `s3`. |

## Email

| Variabel | Bawaan | Keterangan |
| --- | --- | --- |
| `KANCIL_SMTP_USERNAME` 🔒 | kosong | Username SMTP. Server, port, mode TLS, pengirim, dan `app.url` diatur di database (Settings → Email). |
| `KANCIL_SMTP_PASSWORD` 🔒 | kosong | Password SMTP. |

## Token operasional

| Variabel | Bawaan | Keterangan |
| --- | --- | --- |
| `KANCIL_SETUP_TOKEN` 🔒 | kosong | Bila diisi (minimal 16 karakter, mis. `openssl rand -hex 24`), `POST /api/admin/setup` wajib membawanya di header `X-Kancil-Setup-Token` atau field `setupToken`. Berlaku sampai superuser pertama ada. Di production tanpa superuser **dan** tanpa token, startup mencetak peringatan. |
| `KANCIL_METRICS_TOKEN` 🔒 | kosong | Bila diisi (minimal 16 karakter), mengaktifkan `GET /api/metrics` dengan `Authorization: Bearer <token>`. Kosong = endpoint tidak ada (404). Lihat [Observabilitas](/id/production/observability). |

## Plugin

Pengaturan plugin dibaca dari `KANCIL_PLUGIN_<NAMA>_<KUNCI>` (huruf besar; `-` dan `.` menjadi `_`).
Yang bertanda 🔒 **hanya** boleh dari environment; sisanya juga bisa diatur lewat admin UI/API.
Rincian per plugin: [Midtrans](/id/reference/plugin-midtrans), [Xendit](/id/reference/plugin-xendit),
[OTP WhatsApp](/id/reference/plugin-otp-whatsapp).

| Variabel | Keterangan |
| --- | --- |
| `KANCIL_PLUGIN_MIDTRANS_SERVER_KEY` 🔒 | Server key Midtrans (wajib) |
| `KANCIL_PLUGIN_MIDTRANS_CLIENT_KEY` | Client key Midtrans untuk Snap.js |
| `KANCIL_PLUGIN_MIDTRANS_PRODUCTION` | `true` = `app.midtrans.com`, bawaan sandbox |
| `KANCIL_PLUGIN_MIDTRANS_AMOUNT_SOURCE` | `collection` (aman) atau `client` (hanya `dev`) |
| `KANCIL_PLUGIN_MIDTRANS_ORDER_COLLECTION` | Collection pesanan |
| `KANCIL_PLUGIN_MIDTRANS_ORDER_AMOUNT_FIELD` | Field nominal di collection pesanan |
| `KANCIL_PLUGIN_MIDTRANS_ORDER_STATUS_FIELD` | Field status pesanan yang diperbarui setelah callback |
| `KANCIL_PLUGIN_XENDIT_SECRET_KEY` 🔒 | Secret API key Xendit (wajib) |
| `KANCIL_PLUGIN_XENDIT_CALLBACK_TOKEN` 🔒 | Token verifikasi callback (wajib) |
| `KANCIL_PLUGIN_XENDIT_AMOUNT_SOURCE` | `collection` atau `client` (hanya `dev`) |
| `KANCIL_PLUGIN_XENDIT_ORDER_COLLECTION` | Collection pesanan |
| `KANCIL_PLUGIN_XENDIT_ORDER_AMOUNT_FIELD` | Field nominal |
| `KANCIL_PLUGIN_XENDIT_ORDER_STATUS_FIELD` | Field status pesanan |
| `KANCIL_PLUGIN_OTP_WHATSAPP_PROVIDER` | `fonnte`, `wablas`, atau `twilio` |
| `KANCIL_PLUGIN_OTP_WHATSAPP_API_KEY` 🔒 | Kunci API provider (Twilio: `AccountSID:AuthToken`) |
| `KANCIL_PLUGIN_OTP_WHATSAPP_SENDER` | Nomor pengirim (Twilio) |
| `KANCIL_PLUGIN_OTP_WHATSAPP_PROVIDER_URL` | Alamat dasar provider (Wablas) |
| `KANCIL_PLUGIN_OTP_WHATSAPP_OTP_TTL_MINUTES` | Masa berlaku kode, 1–10 menit |
| `KANCIL_PLUGIN_OTP_WHATSAPP_TEMPLATE` | Isi pesan, wajib memuat <code v-pre>{{code}}</code> |

Plugin yang kamu tulis sendiri memakai pola yang sama untuk setiap pengaturannya
([Menulis plugin Go](/id/reference/plugin-authoring)).

## Pengembangan dan CI

| Variabel | Keterangan |
| --- | --- |
| `KANCIL_TEST_DATABASE_URL` | URL server PostgreSQL untuk tes Go, mis. `postgres://postgres@localhost:5432/postgres`. Tiap tes membuat database sementara `kancil_test_…` lalu menghapusnya, jadi butuh hak `CREATEDB`. Tanpa variabel ini tes database di-skip. Jangan arahkan ke server production. |

## Contoh minimal production

```bash
DATABASE_URL='postgres://kancil:…@db.internal:5432/kancil?sslmode=require' \
KANCIL_ENV=production \
KANCIL_PUBLIC_URL=https://api.contoh.id \
KANCIL_TRUSTED_PROXIES=10.0.0.0/8 \
KANCIL_SETUP_TOKEN="$(openssl rand -hex 24)" \
KANCIL_FILE_SECRET="$(openssl rand -hex 32)" \
KANCIL_METRICS_TOKEN="$(openssl rand -hex 24)" \
kancil serve
```
