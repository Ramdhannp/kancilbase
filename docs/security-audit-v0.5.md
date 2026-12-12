# Audit keamanan pra-rilis v0.5.0

Issue [#192](https://github.com/Ramdhannp/kancilbase/issues/192) (P3-G3). Audit ini membaca kode `develop`
(`3600f8a`) endpoint demi endpoint terhadap **OWASP API Security Top 10 (2023)**, menjalankan alat otomatis,
dan memperbaiki temuan kecil di PR yang sama dengan tesnya. Temuan besar menjadi issue berlabel `security`.

Dokumen ini tidak memuat rahasia. Tidak ada berkas `.env*` yang dibaca.

## Ringkasan

| ID | Tingkat | Temuan | Status |
| --- | --- | --- | --- |
| F-01 | **Tinggi** | Toolchain Go 1.25 tidak punya patch untuk 17 celah pustaka standar yang terjangkau kode kita | **Diperbaiki di PR terpisah** [#268](https://github.com/Ramdhannp/kancilbase/pull/268) (naik ke Go 1.27, [#265](https://github.com/Ramdhannp/kancilbase/issues/265)); terbuka sampai PR itu di-merge, harus tertutup sebelum tag `v0.5.0` |
| F-02 | Sedang | Mengganti email akun auth tidak menurunkan `verified` | Diperbaiki di PR ini (+ tes) |
| F-03 | Rendah | Admin UI bisa dibingkai situs lain (clickjacking) | Diperbaiki di PR ini (+ tes) |
| F-04 | Rendah | Pengguna biasa mengganti password/email tanpa password lama | Diperbaiki di PR ini (+ tes), [#266](https://github.com/Ramdhannp/kancilbase/issues/266); perubahan tidak kompatibel (BREAKING) |
| F-05 | Rendah | Batas laju per instance; pendaftaran publik dan hashing tanpa batas laju bawaan | Diterima, didokumentasikan |
| F-06 | Rendah | URL keluar yang diatur superuser (`provider_url` OTP, `authUrl`/`tokenUrl` OAuth2) tidak menolak alamat internal | Diterima (hanya superuser), didokumentasikan |
| F-07 | Info | Trade-off desain yang sudah dicatat jujur di `site/production/security.md` | Diterima, dirujuk di bawah |
| F-08 | Info | `npm audit` di `site/`: 3 temuan di rantai VitePress/Vite/esbuild (hanya dev server) | Diterima |

**Kriteria terima #192** (tidak ada temuan kritis/tinggi terbuka saat rilis): terpenuhi begitu #268 (F-01) di-merge.
Tidak ada temuan kritis. F-01 dilaporkan ke koordinator saat ditemukan; keputusannya: naik ke Go 1.27 (Go 1.26
berhenti didukung sekitar Februari 2027, dua bulan setelah v0.5.0).

## Hasil alat

| Alat | Hasil |
| --- | --- |
| `govulncheck ./...` (v1.10.0, Go 1.25.14) | 17 celah stdlib terjangkau, semuanya hanya diperbaiki di Go ≥ 1.26.9 (**F-01**; bersih dengan Go 1.27.5 di #268); 10 di paket yang diimpor dan 23 di modul yang dibutuhkan tetapi tidak terpanggil oleh kode kita |
| `npm audit` di `ui` | 0 temuan |
| `npm audit` di `sdk/js` | 0 temuan |
| `npm audit` di `examples/notes` | 0 temuan |
| `npm audit` di `site` | 3 temuan (1 tinggi, 2 sedang), semuanya transitif lewat `vitepress` ke `vite`/`esbuild`, tanpa perbaikan dari hulu (**F-08**) |
| Fuzz `FuzzParse` (parser rule/filter) | 10 menit, 22,5 juta eksekusi, 579 entri korpus, tanpa panic atau kegagalan |
| Fuzz `FuzzCompileClientFilter` (baru: parser + compiler + evaluator, filter dari klien) | 10 menit, 19,0 juta eksekusi, 792 entri korpus, tanpa pelanggaran invarian atau panic |
| `golangci-lint run ./...` v2.5.0, `go vet`, `gofmt` | bersih |

Dengan Go 1.27.5 (PR #268) hasilnya: `govulncheck ./...` **No vulnerabilities found** (0 terjangkau).

**Mengapa govulncheck di CI hijau padahal pemindaian lokal merah:** `govulncheck@v1.10.0` mensyaratkan Go
≥ 1.26, jadi di CI dengan Go 1.25.14 perintah `go run` beralih diam-diam ke go1.26.12
(`requires go >= 1.26.0; switching to go1.26.12`) dan memindai pustaka standar 1.26.12 yang sudah ditambal,
bukan toolchain proyek. Job itu hijau palsu selama proyek memakai Go 1.25. #268 mematok toolchain step tersebut ke
direktif `toolchain` di `go.mod` dan mencetak `go version`; bila govulncheck suatu saat butuh Go yang lebih
baru, `go run` gagal keras (diuji) alih-alih beralih diam-diam.

Fuzz baru `internal/filter/fuzz_security_test.go` menjaga tiga invarian untuk filter dari klien
(`AllowHidden=false`): SQL tidak pernah memuat kolom hidden, tidak memuat `;`, `--`, `/*`, `*/`, dan parser,
compiler, serta evaluator memori tidak pernah panic.

## Inventaris endpoint

Kolom risiko memakai kode OWASP API 2023: API1 otorisasi objek, API2 autentikasi, API3 properti objek
(eksposur data dan mass assignment), API4 konsumsi sumber daya, API5 otorisasi fungsi, API6 alur bisnis
sensitif, API7 SSRF, API8 salah konfigurasi, API9 inventaris, API10 konsumsi API pihak ketiga.

### Rute publik dan akun

| Endpoint | Autentikasi | Risiko yang ditinjau | Kontrol yang ada | Status |
| --- | --- | --- | --- | --- |
| `GET /api/health`, `GET /api/health/ready` | tanpa | API8 | Hanya status; kegagalan tanpa detail internal | OK |
| `GET /api/metrics` | `Bearer KANCIL_METRICS_TOKEN` | API2, API8 | Aktif hanya bila token diisi, perbandingan constant-time, batas laju per IP untuk token salah | OK |
| `GET /api/admin/setup`, `POST /api/admin/setup` | tanpa, hanya selama belum ada superuser | API2, API6 | `pg_advisory_xact_lock` + cek superuser dalam satu transaksi (tidak bisa balapan), `KANCIL_SETUP_TOKEN` constant-time dengan batas laju, password dicek kebijakan | OK |
| `POST /api/collections/{c}/auth-with-password` | tanpa | API2, API4 | Batas gagal per IP+collection+email (5/60 dtk) dan per IP (20/5 mnt), `VerifyDummy` agar akun tidak ada tak bisa dibedakan, pesan galat seragam, panjang password dibatasi | OK; lihat F-05 |
| `POST …/auth-refresh`, `auth-logout` | refresh token | API2 | Refresh token berotasi dan disimpan sebagai hash, sesi bisa dicabut | OK; F-07 |
| `POST …/request-verification`, `request-password-reset`, `confirm-*` | tanpa | API2, API4, API6 | Respons seragam 204 (tidak membocorkan akun), batas laju per email dan per IP, token sekali pakai berumur pendek, tautan email dari `app.url` (bukan header Host) | OK |
| `POST …/inspect-token` | tanpa | API3 | Hanya menjawab status token yang dikirim pemanggil; token acak berentropi tinggi, disimpan sebagai hash | OK |
| `GET/DELETE …/sessions`, `DELETE …/sessions/{id}` | access token | API1 | Hanya sesi milik pemanggil | OK |
| `GET …/auth-with-oauth2/{provider}`, `POST …/auth-with-oauth2-code`, `GET /api/oauth2-redirect` | tanpa | API2, API8 | `state` sekali pakai (dihapus saat dikonsumsi) + PKCE, kode tukar sekali pakai (`used_at`), `safeRedirect` hanya path relatif (dicek `//`, `\`, CR/LF; sisanya ditolak `url.Parse`) | OK |
| `GET /_/…` (admin UI) | tanpa (berkas statis) | API8 | Hanya `GET/HEAD`; kini `X-Frame-Options: DENY` dan `frame-ancestors 'none'` | Diperbaiki (F-03) |

### Data (REST, berkas, realtime)

| Endpoint | Autentikasi | Risiko yang ditinjau | Kontrol yang ada | Status |
| --- | --- | --- | --- | --- |
| `GET/POST …/records`, `GET/PATCH/DELETE …/records/{id}` | token opsional; rule per operasi | API1, API3, API4 | Rule dikompilasi menjadi SQL berparameter dan dievaluasi di baris yang sama (BOLA tertutup oleh rule, collection baru terkunci), `perPage` ≤ 500, panjang filter dibatasi, body ≤ 1 MB, `/records` collection `_*` dianggap tidak ada | OK |
| Mass assignment (create/update) | idem | API3 | `id`/`created_at`/`updated_at`/`password_hash` tidak bisa ditulis, `verified` hanya superuser, field `hidden` hanya superuser/hook (bagi lainnya dianggap tidak ada), field tak dikenal ditolak | OK |
| Eksposur data (list/view/expand/fields/filter/sort) | idem | API3 | Field `hidden` tidak bisa dibaca, difilter, atau diurutkan; `expand` dan filter lintas relasi hanya melihat record yang boleh dilihat pemanggil (`TraversalCond`); diuji di `hidden_fields_test.go` dan fuzz baru | OK |
| Ganti email record auth | pemilik, rule update | API6 | `verified` kini turun bila email berubah | Diperbaiki (F-02) |
| Ganti password record auth | pemilik, rule update | API2 | Kebijakan password, sesi lain dicabut, `oldPassword` wajib (dibatasi laju seperti login) | Diperbaiki (F-04) |
| `POST /api/files` | token (pengunggah) | API4, API8 | Batas laju 30/menit per pengguna, batas ukuran dan MIME per field, kuota, stream (tidak dimuat penuh) | OK; bergantung pada F-01 (multipart) |
| `GET /api/files/{id}`, `GET …/url` | token, token bertanda tangan, atau publik | API1, API3 | Berkas terpasang mengikuti rule `view` record pemiliknya; berkas pending hanya pengunggah; field hidden tidak disajikan; id tak dikenal dan tak berhak sama-sama 404; token HMAC berumur pendek; CSP `sandbox` | OK |
| `DELETE /api/files/{id}` | token | API1 | Hanya superuser atau pengunggah berkas (`files_delete_test.go`) | OK |
| `GET /api/realtime` | token (header atau `?token=`), anonim sesuai rule | API1, API3, API4 | Rule `view` dievaluasi per event (evaluator memori diuji diferensial terhadap SQL), field hidden tidak pernah keluar, batas koneksi dan topik, stream ditutup saat token kedaluwarsa | OK; F-07 untuk `?token=` |

### Admin (`/api/admin/*`)

| Kelompok | Endpoint | Autentikasi | Risiko | Status |
| --- | --- | --- | --- | --- |
| Collection dan field | `/collections`, `/collections/{id}`, `/fields`, `/api-preview`, `/rules/*`, `/registry` | superuser | API5 | OK |
| Migrasi dan skema | `/migrations`, `/migrations/{preview,run,lock,snapshot,export,rule-drift,startup-report}`, `/settings/schema(/export)` | superuser | API5, API6 | OK (konfirmasi destruktif, kunci skema di production) |
| Pengaturan | `/settings/{oauth2,storage,email,logs}`, `/settings/email/test` | superuser | API5, API7 | OK; rahasia tidak pernah dikembalikan; lihat F-06 |
| Akun admin | `/me`, `/superusers`, `/sessions` | superuser | API2, API5 | OK (`currentPassword` wajib, penjaga superuser terakhir) |
| Observabilitas | `/logs`, `/overview`, `/files`, `/hooks`, `/hooks/logs`, `/hooks/cron/*`, `/hooks/reload` | superuser | API5 | OK |
| Plugin | `/plugins`, `/plugins/{name}`, `/plugins/{name}/config`, `/plugins/logs/{payments,otp}` | superuser | API5, API3 | OK (konfigurasi menolak kunci rahasia, rahasia hanya dari env) |

Semua baris di atas didaftarkan lewat satu `admin` mux yang dibungkus `adminGuard`. Tes baru
`TestEveryAdminRouteRequiresSuperuser` mengambil daftar route langsung dari `internal/api/server.go` dan
memastikan tiap route menjawab **401 untuk anonim dan 403 untuk pengguna biasa**, jadi route admin baru
yang lupa dijaga langsung ketahuan. Satu-satunya route `/api/admin/` di luar penjaga adalah setup superuser
pertama (lihat tabel publik).

### Plugin dan hook

| Endpoint | Autentikasi | Risiko | Kontrol yang ada | Status |
| --- | --- | --- | --- | --- |
| `POST /api/plugins/midtrans/checkout`, `…/xendit/invoice` | pengguna login | API1, API6 | Nominal dibaca server dari record pesanan (`amount_source=collection`), ditolak 503 tanpa konfigurasi, `view` rule pesanan menentukan siapa boleh menagih | OK |
| `POST /api/plugins/midtrans/callback`, `…/xendit/callback` | publik (penyedia) | API2, API4, API10 | Tanda tangan SHA-512 / `callback token` constant-time, batas laju per IP, Xendit memverifikasi ulang status ke penyedia | OK |
| `POST /api/plugins/otp-whatsapp/send`, `…/verify` | publik | API4, API6 | Jeda antar permintaan, batas per nomor, batas global per menit (melindungi biaya), percobaan verifikasi dibatasi, perbandingan constant-time, nomor di log dimasker | OK |
| `/api/plugins/*` tak dikenal | | API9 | Plugin tak terpasang, nonaktif, atau path salah menjawab 404 yang sama | OK |
| `routerAdd` (hook JS) | per route: `public`, `user`, atau `superuser` | API5, API7 | Auth dipaksa di router sebelum handler; token tidak sah selalu 401; prefix bawaan dicadangkan; hook **tidak punya klien HTTP** (`$http` tidak ada), jadi tidak ada jalur SSRF dari hook | OK |
| Hook record dan `cronAdd` | server | API8 | Berjalan dengan hak penuh database (`$app.db()`); diperlakukan seperti kode server (checklist produksi) | Diterima (F-07) |

## Temuan

### F-01 (Tinggi): toolchain Go 1.25 tidak ditambal
17 celah stdlib terjangkau, semuanya diperbaiki hanya di Go ≥ 1.26.9 (database vuln: rentang `introduced: 0`,
`fixed: 1.26.x` / `1.27.x`, tidak ada entri 1.25). Jenisnya DoS: HTTP/1 server crash (GO-2026-6859, `MaxBytesReader`
dipakai di semua handler JSON), alokasi berlebih di parsing multipart (GO-2026-7037/7039/6608, lewat `POST
/api/files`), header Range tanpa batas di `webui` (GO-2026-6609), serta beberapa DoS HTTP/2 lewat klien S3
dan OAuth. `golang.org/x/net` ≥ v0.64.0 saja tidak cukup karena menaikkan direktif `go` ke 1.26.0.
**Perbaikan:** naik ke Go 1.27 (`go.mod`, `Dockerfile`, `GO_VERSION` di workflow, `x/net` dan modul terkait,
golangci-lint v2.16.0) dan memperbaiki step govulncheck CI; ini lebih dari perbaikan kecil sehingga dikerjakan
di [#268](https://github.com/Ramdhannp/kancilbase/pull/268) (issue [#265](https://github.com/Ramdhannp/kancilbase/issues/265)),
bukan di PR ini.
**Mitigasi sementara:** `client_max_body_size` dan batas laju di reverse proxy (checklist produksi sudah
menyebutnya), dan jangan menayangkan HTTP/2 langsung dari proses KancilBase.

### F-02 (Sedang): ganti email tidak menurunkan `verified`
Pengguna terverifikasi bisa memakai `PATCH …/records/{id}` untuk mengganti email ke alamat yang tidak ia miliki
dan tetap `verified = true`. Rule seperti `@request.auth.verified = true` (yang disarankan checklist untuk aksi
sensitif) lalu bisa dilewati, misalnya dengan mengklaim email perusahaan. **Perbaikan:**
`resetVerifiedOnEmailChange` di `internal/records/service.go` menurunkan `verified` dalam transaksi yang sama
bila email berubah (beda huruf besar-kecil saja tidak dihitung), kecuali perubahan sistem (konfirmasi verifikasi)
atau superuser yang mengisi `verified` secara eksplisit. Tes: `TestEmailChangeResetsVerified`.

### F-03 (Rendah): admin UI bisa dibingkai
Tanpa `X-Frame-Options`/`frame-ancestors`, situs lain bisa membingkai `/_/` dan memancing klik superuser.
**Perbaikan:** `internal/webui/webui.go` kini mengirim `X-Frame-Options: DENY` dan
`Content-Security-Policy: frame-ancestors 'none'` pada semua respons UI (juga 404/405/503). CSP penuh tetap
tugas proxy (bergantung pada bundel). Tes: `TestHandlerForbidsFraming`.

### F-04 (Rendah): ganti password/email tanpa password lama — diperbaiki
Berbeda dengan `PATCH /api/admin/me` (wajib `currentPassword`), pengguna biasa dulu tidak perlu password lama.
Access token yang dicuri (15 menit) bisa dijadikan pengambilalihan akun. Perubahan ini memecah kompatibilitas
API; maintainer memutuskan memperbaikinya sebelum v0.5.0
([#266](https://github.com/Ramdhannp/kancilbase/issues/266)).

Perbaikan: pada `PATCH /api/collections/{auth}/records/{id}`, pemanggil non-superuser yang mengubah `password`
atau mengganti `email` ke alamat lain (beda huruf besar-kecil saja tidak dihitung, selaras F-02) wajib mengirim
`oldPassword` yang cocok dengan password **akun target**. Pemeriksaan berjalan di transaksi update, sesudah
baris dikunci dengan rule update, jadi pemanggil yang ditolak rule tidak bisa memakainya sebagai oracle password.
Tanpa/salah → `400` galat per field `oldPassword`; percobaan salah memakai pembatas laju login (per akun dan per
IP, kunci terpisah) dan setelah batas → `429`. Superuser tidak butuh. Pemanggil non-pemilik yang lolos rule kustom
tetap butuh password akun target, jadi praktis hanya pemilik atau superuser. `oldPassword` dicabut dari body
sebelum rule, hook, dan validasi, sehingga tidak disimpan, tidak dikembalikan, dan tidak terlihat hook. Sesi lain
tetap dicabut saat password berubah. Tes: `internal/api/old_password_test.go` dan tes integrasi SDK.

### F-05 (Rendah): batas laju
Pembatas login, unggah, metrik, dan realtime anonim ada di memori tiap instance (N instance = batas N kali).
Pendaftaran publik (`create` di collection auth dengan rule `@public`) tidak punya batas laju bawaan, dan
hashing Argon2 pada login gagal bisa dipakai menghabiskan CPU dari banyak IP. Diterima untuk v0.5.0 karena
sudah ada di checklist ("Extra rate limits on the load balancer"); bila perlu, batas laju bersama di database
adalah pekerjaan lanjutan.

### F-06 (Rendah): URL keluar yang diatur superuser
`provider_url` plugin OTP (hanya `https`, tanpa `userinfo`/query; `http` hanya di dev) dan `authUrl`/`tokenUrl`
OAuth2 tidak menolak alamat loopback atau jaringan internal. Hanya superuser yang bisa mengubahnya, dan klien
OTP tidak mengikuti redirect (kunci API tidak bisa dialihkan). Diterima: superuser sudah punya hak penuh,
termasuk `$app.db()` lewat hook. Operator yang menjalankan KancilBase di jaringan dengan layanan metadata
sebaiknya membatasi egress di level jaringan.

### F-07 (Info): trade-off yang sudah tercatat
Sudah ditulis jujur di [`site/production/security.md`](../site/production/security.md#trade-offs-you-should-know-about)
dan dikonfirmasi oleh audit ini, tanpa perubahan kode:

- Refresh token di `localStorage` (admin UI dan `LocalStorageAuthStore` SDK): terjangkau XSS selama 7 hari atau
  sampai dicabut. Mitigasi: CSP di proxy, `MemoryAuthStore`, pencabutan sesi.
- Access token di query `/api/realtime` (`EventSource` tidak bisa mengirim header): log request KancilBase
  hanya mencatat path, tetapi proxy/CDN bisa mencatat URL penuh; token hidup 15 menit.
- Client secret OAuth2 dan secret JWT disimpan di database tanpa enkripsi (tidak pernah dikembalikan API);
  siapa pun yang membaca database atau backup bisa memalsukan token. Rahasia plugin dan SMTP hanya dari env.
- Batas laju per instance (F-05), tanpa TLS dan header keamanan lengkap di server (proxy), biaya performa outbox
  realtime, hook JS berjalan dengan hak penuh database.

### F-08 (Info): `npm audit` di `site/`
`vitepress` ≤ 1.6.4 menarik `vite` ≤ 6.4.3 dan `esbuild` ≤ 0.24.2 dengan advisori yang hanya berlaku untuk dev
server (`npm run dev`) dan sebagian khusus Windows. Tidak ada versi perbaikan dari hulu pada saat audit. Situs
tidak di-hosting (hanya dibangun menjadi berkas statis di CI dan dibaca sebagai Markdown), jadi tidak ada
permukaan serangan di produksi. Jalankan `npm run dev` hanya pada jaringan tepercaya sampai VitePress menaikkan
Vite.

## Cara mengulang audit

```bash
go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...
for d in ui sdk/js site examples/notes; do (cd $d && npm audit); done
go test ./internal/filter -run XXX -fuzz '^FuzzParse$' -fuzztime 10m
go test ./internal/filter -run XXX -fuzz '^FuzzCompileClientFilter$' -fuzztime 10m
KANCIL_TEST_DATABASE_URL=… go test ./internal/api -run 'TestEveryAdminRouteRequiresSuperuser|TestEmailChangeResetsVerified'
```
