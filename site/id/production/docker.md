# Docker dan deploy

## Development: `docker compose up`

Dari folder repo ini:

```bash
docker compose up
```

Compose menjalankan tiga service:

| Service   | Isi |
| --------- | --- |
| `db`      | Postgres 16 (data di volume `pgdata`, bertahan antar-restart). |
| `migrate` | Sekali jalan: `kancil migrate up` untuk file di `./migrations` yang belum tercatat. File destruktif tidak dijalankan otomatis. |
| `kancil`  | Server di http://localhost:8090, baru menyala setelah `db` sehat dan `migrate` selesai. |

Mode bawaan `KANCIL_ENV=dev`: perubahan skema dari admin UI ditulis sebagai file ke `./migrations`
(di-commit ke repo) dan JS hooks di `./kb_hooks` dimuat ulang otomatis.

Perintah yang sering dipakai:

```bash
docker compose exec kancil kancil superuser create --email admin@contoh.id
```

```bash
docker compose run --rm migrate status
```

```bash
docker compose run --rm migrate up --yes
```

Variabel yang bisa diubah lewat file `.env` di sebelah `docker-compose.yml`:
`POSTGRES_PASSWORD` (bawaan `kancil-dev`), `KANCIL_ENV`, `KANCIL_PUBLIC_URL`, `KANCIL_UID` dan
`KANCIL_GID` (bawaan 1000, lihat di bawah).

Container berjalan sebagai uid 1000. Di Linux, folder `./migrations` dan `./kb_hooks` harus bisa
ditulis uid itu (biasanya sudah, karena milik user pertama di mesin).
Bila user Anda memakai uid lain, server mencatat `permission denied` saat menulis file migrasi;
jalankan sebagai uid Anda sendiri: `KANCIL_UID=$(id -u) KANCIL_GID=$(id -g) docker compose up`.

Service `kancil` juga punya healthcheck readiness (`/api/health?ready=1`): `docker compose ps`
menampilkan `healthy` dan `docker compose up --wait` selesai setelah itu.

## Production

Image dasar tidak membawa migrasi proyek. Buat image proyek yang menyalin folder `migrations/`
supaya ikut ter-deploy:

```dockerfile
FROM kancilbase
COPY --chown=kancil:kancil migrations/ /app/migrations/
COPY --chown=kancil:kancil kb_hooks/ /app/kb_hooks/
```

Jalankan dengan Postgres 14+ eksternal:

```bash
docker run -e DATABASE_URL=postgres://user:pass@host:5432/db -e KANCIL_ENV=production -p 8090:8090 proyek-saya
```

### Image rilis

Setiap rilis `v*` menerbitkan image multi-arsitektur (linux/amd64 dan linux/arm64) ke GitHub
Container Registry, bertag versi dan, untuk rilis stabil, `latest`:

```bash
docker pull ghcr.io/ramdhannp/kancilbase:v0.5.0
docker run --rm ghcr.io/ramdhannp/kancilbase:v0.5.0 version
```

Pakai sebagai `FROM` image proyek di atas (`FROM ghcr.io/ramdhannp/kancilbase:v0.5.0`).

### Fakta tentang image

- **Pengguna non-root** (`kancil`, uid 1000). Folder yang perlu ditulis proses ini:
  `KANCIL_STORAGE_DIR` bila memakai driver `local` (mount sebagai volume persisten yang bisa ditulis
  uid 1000) dan folder migrasi di mode dev.
- **Perintah bawaan** `kancil serve` (`ENTRYPOINT ["kancil"]`), jadi argumen `migrate up` atau
  `superuser create …` langsung diteruskan ke binary seperti contoh di atas.
- **Variabel bawaan**: `KANCIL_HTTP=:8090`, `KANCIL_MIGRATIONS_DIR=/app/migrations`,
  `KANCIL_HOOKS_DIR=/app/kb_hooks`. **`KANCIL_ENV` tidak diisi**, jadi tanpa `-e KANCIL_ENV=production`
  server berjalan sebagai `dev`.
- **Healthcheck** ke `/api/health` (liveness) tiap 10 detik. Untuk orkestrator pakai
  `/api/health?ready=1` sebagai readiness ([Observabilitas](/id/production/observability)).
- **Berhenti dengan rapi**: `SIGTERM`/`SIGINT` memberi koneksi yang berjalan sampai 10 detik untuk
  selesai. Atur `stop_grace_period` / `terminationGracePeriodSeconds` ≥ 15 detik.
- **Tanpa TLS**: pasang reverse proxy ([Reverse proxy](/id/production/proxy)).

### Contoh Compose untuk production

Contoh ini memakai Postgres terkelola (`DATABASE_URL` dari `.env` yang tidak di-commit), image proyek,
satu langkah migrasi sebelum server, dan volume untuk berkas bila memakai driver `local`. Bentuk ini
belum dijalankan otomatis di CI proyek ini (yang diuji otomatis adalah `docker-compose.yml` dev dan
`deploy/multi/`), jadi sesuaikan dan uji di lingkunganmu.

```yaml
services:
  migrate:
    image: proyek-saya:${TAG}
    command: ["migrate", "up"]
    env_file: .env            # DATABASE_URL, KANCIL_ENV=production, …
  kancil:
    image: proyek-saya:${TAG}
    env_file: .env
    ports: ["127.0.0.1:8090:8090"]   # hanya proxy di host yang menjangkaunya
    volumes:
      - kb_storage:/app/kb_storage   # hanya untuk driver `local` (bawaan KANCIL_STORAGE_DIR=./kb_storage di /app)
    depends_on:
      migrate: { condition: service_completed_successfully }
    restart: unless-stopped
    stop_grace_period: 20s
volumes:
  kb_storage:
```

Volume baru biasanya dimiliki root, sedangkan proses berjalan sebagai uid 1000: pastikan volume itu
bisa ditulis uid 1000 (mis. `chown 1000:1000` pada isi volume, atau pakai bind mount ke folder milik
uid 1000) sebelum mengunggah berkas.

Isi `.env` (tidak di-commit; lihat [Referensi environment](/id/production/env) untuk semuanya):

```bash
DATABASE_URL=postgres://kancil:…@db.internal:5432/kancil?sslmode=require
KANCIL_ENV=production
KANCIL_PUBLIC_URL=https://api.contoh.id
KANCIL_TRUSTED_PROXIES=172.16.0.0/12
KANCIL_SETUP_TOKEN=…
KANCIL_FILE_SECRET=…
```

### Storage berkas S3

Untuk beberapa instance atau berkas besar, pakai driver `s3` dengan layanan S3 umum (AWS S3,
Cloudflare R2, dll.). Kredensial hanya dari environment, sisanya diatur di admin UI (Settings →
Storage) atau API ([Berkas dan storage](/id/guide/files#driver-penyimpanan)):

```bash
KANCIL_S3_ACCESS_KEY=…
KANCIL_S3_SECRET_KEY=…
```

### Mengamankan setup superuser pertama

Selama belum ada superuser, siapa pun yang membuka admin UI lebih dulu bisa membuatnya. Di production
pilih salah satu sebelum instance bisa dijangkau dari jaringan:

```bash
docker run --rm -e DATABASE_URL=... proyek-saya superuser create --email admin@contoh.id
```

atau setel `KANCIL_SETUP_TOKEN` (minimal 16 karakter acak, mis. `openssl rand -hex 24`). Dengan token,
`POST /api/admin/setup` wajib membawanya di header `X-Kancil-Setup-Token` (atau field `setupToken`)
dan halaman setup memintanya; token yang salah dibatasi laju per IP. Token tidak berlaku lagi setelah
superuser pertama ada. Tanpa keduanya, startup di `KANCIL_ENV=production` mencetak peringatan tegas.
`kancil superuser create` tidak butuh token.

Kebijakan password sama untuk pengguna dan superuser: minimal 10 karakter, tidak sama dengan atau
mengandung email (atau bagian depannya), dan tidak ada di daftar password umum yang ditanam di binary.
Superuser mengganti password atau email sendiri lewat `PATCH /api/admin/me` (butuh
`currentPassword`; ganti password mencabut sesi lain).

Saat deploy, jalankan migrasi sekali sebelum instance baru menerima trafik (advisory lock
mencegah bentrok bila beberapa instance menjalankannya bersamaan):

```bash
docker run --rm -e DATABASE_URL=postgres://user:pass@host:5432/db proyek-saya migrate up
```

Alur lengkap, termasuk migrasi destruktif dan rollback: [Migrasi saat deploy](/id/production/migrations).
Checklist sebelum go-live: [Checklist keamanan](/id/production/security).

## Membangun image dasar

```bash
docker build -t kancilbase --build-arg VERSION=v0.1.0 .
```

Tiga tahap: build admin UI (Node 22), binary Go statis (`CGO_ENABLED=0`), lalu runtime Alpine
dengan sertifikat CA dan healthcheck ke `/api/health` (liveness). Untuk orkestrator, `GET /api/health?ready=1`
adalah readiness (database, migrasi, realtime) dan `GET /api/metrics` adalah metrik Prometheus yang aktif
hanya bila `KANCIL_METRICS_TOKEN` diisi; lihat [Observabilitas](/id/production/observability).
`--build-arg MINIMAL=1` membangun tanpa esbuild (file `.ts` di `kb_hooks/` ditolak; lebih kecil).
