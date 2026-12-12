# Checklist keamanan production

Centang semuanya sebelum instance bisa dijangkau dari internet. Bagian
[Trade-off yang perlu kamu ketahui](#trade-off-yang-perlu-kamu-ketahui) di bawah menjelaskan
batasan desain yang tidak bisa dihilangkan oleh konfigurasi.

## Sebelum go-live

**Jaringan dan TLS**

- [ ] **TLS berakhir di reverse proxy.** KancilBase hanya berbicara HTTP; pasang proxy dengan
  sertifikat valid, arahkan HTTP ke HTTPS, dan aktifkan HSTS di proxy.
- [ ] **Header keamanan tambahan dipasang di proxy.** KancilBase mengirim `X-Content-Type-Options:
  nosniff` dan `Referrer-Policy: no-referrer` pada respons API, serta CSP `sandbox` untuk berkas.
  Admin UI juga mengirim `X-Frame-Options: DENY` dan `frame-ancestors 'none'`. HSTS dan CSP penuh untuk
  admin UI tidak dikirim server; tambahkan di proxy dan uji admin UI-mu.
- [ ] **`KANCIL_TRUSTED_PROXIES`** berisi hanya CIDR proxy/load balancer yang benar-benar ada di jalur,
  dan proxy **menimpa** `X-Forwarded-For` ([Reverse proxy](/id/production/proxy)). Tanpa ini semua
  klien tampak satu alamat dan semua pembatas laju salah.
- [ ] **`KANCIL_PUBLIC_URL`** diisi dengan URL publik berskema `https`.
- [ ] **Batasi akses ke `/_/` dan `/api/admin/*`** di proxy (VPN, allowlist IP, atau SSO proxy) bila
  admin tidak perlu dijangkau dari internet. Keduanya tidak pernah ikut CORS, tetapi tetap bisa
  dibuka langsung dari peramban mana pun.
- [ ] **`/api/metrics` tidak diekspos ke publik** dan, bila dipakai, `KANCIL_METRICS_TOKEN` acak
  (`openssl rand -hex 24`). Batasi juga di proxy.
- [ ] **CORS** hanya untuk origin yang benar-benar dipakai (`KANCIL_CORS_ORIGINS=https://app.contoh.id`).
  Hindari `*` untuk aplikasi dengan login ([CORS](/id/production/cors)).
- [ ] Batas ukuran body proxy (`client_max_body_size`) ≥ batas field berkas terbesar.

**Rahasia dan akun**

- [ ] **`KANCIL_ENV=production`** diisi. Image Docker tidak mengisinya, dan default-nya `dev`.
- [ ] **Superuser pertama dilindungi**: buat lewat `kancil superuser create`, atau set
  `KANCIL_SETUP_TOKEN` (≥ 16 karakter acak) sebelum instance bisa dijangkau. Tanpa keduanya, siapa
  pun yang membuka admin UI lebih dulu menjadi superuser.
- [ ] **Semua rahasia dari environment atau secret manager**, tidak di image, repositori, atau file
  compose yang di-commit: `DATABASE_URL`, `KANCIL_FILE_SECRET`, `KANCIL_S3_*`, `KANCIL_SMTP_*`,
  `KANCIL_METRICS_TOKEN`, kunci plugin. Jangan lewat flag baris perintah (terlihat di daftar proses).
- [ ] **`KANCIL_FILE_SECRET`** (≥ 32 byte) sama di semua instance.
- [ ] **Password superuser kuat** dan unik; akun superuser dibuat per orang, bukan dibagi.
- [ ] **Putar (rotate) secret** yang bocor: token setup/metrics, kunci S3/SMTP, kunci plugin, dan
  client secret OAuth2 di dashboard penyedia lalu perbarui di KancilBase.

**Database**

- [ ] **PostgreSQL tidak terbuka ke internet**; hanya KancilBase (dan operator) yang bisa menjangkaunya.
- [ ] **Koneksi ke database terenkripsi** bila melewati jaringan yang tidak tepercaya
  (`sslmode=require` atau `verify-full` di `DATABASE_URL`).
- [ ] **Database dan role khusus untuk KancilBase.** Role butuh hak DDL (migrasi sistem berjalan saat
  start dan `migrate up` mengubah skema); jangan pakai superuser Postgres.
- [ ] **Backup rutin dan sudah dilatih restore-nya** ([Backup dan restore](/id/production/backup)).
  Backup memuat secret JWT dan client secret OAuth2: enkripsi dan batasi aksesnya.

**Aplikasi**

- [ ] **Setiap collection punya rule yang disengaja.** Collection baru terkunci; buka seperlunya,
  uji dengan **Access Tester**, dan hindari `@public` untuk `create`/`update`/`delete`
  ([Access rules](/id/guide/rules)).
- [ ] **Pendaftaran terbuka hanya bila memang diinginkan** (rule `create` collection auth), dan
  pertimbangkan mewajibkan `@request.auth.verified = true` untuk aksi sensitif.
- [ ] **Field berkas**: `mimeTypes` dan `maxSizeMB` ketat; `public` hanya untuk berkas yang memang publik.
- [ ] **Skema production terkunci** (bawaan). Ubah skema lewat migrasi yang ditinjau
  ([Migrasi saat deploy](/id/production/migrations)).
- [ ] **Plugin pembayaran** memakai `amount_source=collection` dan rule `view` pesanan yang membatasi
  siapa boleh menagih; callback penyedia sudah didaftarkan dengan URL `https`.
- [ ] **JS hooks ditinjau seperti kode server**: hook berjalan dengan hak penuh ke database
  (`$app.db()`), dan endpoint kustom publik harus memvalidasi inputnya sendiri.
- [ ] **Log proxy tidak mencatat query string** untuk `/api/realtime` (lihat di bawah).
- [ ] **Pembatas laju tambahan** di load balancer bila memakai beberapa instance
  ([Beberapa instance](/id/production/multi-instance)).
- [ ] **Pantau** `/api/health?ready=1` dan metrik ([Observabilitas](/id/production/observability)).
- [ ] **Ikuti pembaruan keamanan.** Laporkan kerentanan secara privat lewat GitHub Security Advisories
  ([SECURITY.md](https://github.com/Ramdhannp/kancilbase/blob/develop/SECURITY.md)).

## Trade-off yang perlu kamu ketahui

Beberapa batasan adalah keputusan desain yang diketahui, bukan kekeliruan konfigurasi.
Tinjauan lengkap pra-rilis ada di [`docs/security-audit-v0.5.md`](https://github.com/Ramdhannp/kancilbase/blob/develop/docs/security-audit-v0.5.md).

- **Refresh token disimpan di `localStorage`.** Admin UI menyimpan refresh token superuser di
  `localStorage`, dan `LocalStorageAuthStore` di JS SDK melakukan hal yang sama untuk pengguna aplikasi.
  Skrip yang berhasil disuntikkan ke origin yang sama (XSS) bisa membacanya dan memakainya sampai
  sesi berakhir (7 hari) atau dicabut. Mitigasi: Content Security Policy yang ketat di proxy, tanpa
  skrip pihak ketiga yang tidak tepercaya, `MemoryAuthStore` bawaan SDK bila persistensi tidak
  dibutuhkan, dan cabut sesi lewat endpoint sesi. Access token yang dicuri saja tidak bisa menjadi
  pengambilalihan akun permanen: mengganti `password` atau `email` pengguna butuh password saat ini
  (`oldPassword`, dengan batas laju login), dan ganti password mencabut sesi lain
  ([panduan Auth](/id/guide/auth#mengganti-password-atau-email)).
- **Token admin di query string `/api/realtime`.** `EventSource` tidak bisa mengirim header, jadi
  peramban mengirim access token lewat `?token=`. Log request KancilBase hanya mencatat **path**
  (tanpa query), tetapi **log proxy, load balancer, atau CDN di depannya mungkin mencatat URL penuh**.
  Matikan pencatatan query string untuk `/api/realtime` di sana. Access token berumur 15 menit dan
  stream ditutup saat token habis, jadi token yang bocor di log cepat basi.
- **Client secret OAuth2 disimpan di database.** Disimpan lewat `PATCH /api/admin/settings/oauth2`,
  tidak dienkripsi di database (enkripsi rahasia di database di luar lingkup plan 3), dan tidak
  pernah dikembalikan lewat API. Sebaliknya, secret plugin dan kredensial SMTP **hanya** dari
  environment. Secret penandatangan JWT juga ada di database. Akibatnya, siapa pun yang bisa
  membaca database (atau backup-nya) bisa memalsukan token: lindungi keduanya sebagai rahasia.
- **Pembatas laju per instance.** Pembatas login, unggah, dan realtime anonim ada di memori tiap
  instance; dengan N instance, batas efektif bisa N kali lebih besar. Pasang pembatas di load balancer
  untuk batas yang ketat.
- **Biaya performa realtime.** Outbox membuat tiap tulis menulis satu baris tambahan; pada uji beban
  sintetis ini menurunkan throughput tulis ±22,5%. Penjelasan dan angkanya:
  [Realtime](/id/guide/realtime#biaya-performa) dan
  [`bench/RESULTS.md`](https://github.com/Ramdhannp/kancilbase/blob/develop/bench/RESULTS.md#analisis-overhead-outbox-247)
  (issue #247).
- **Tidak ada TLS dan header keamanan penuh di server.** Lihat daftar di atas.
- **Status pra-rilis.** Sampai `v0.5.0` terbit, jangan menjalankan beban kerja production yang kritis.
