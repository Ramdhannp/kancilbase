# KancilBase dengan Docker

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
`POSTGRES_PASSWORD` (bawaan `kancil-dev`), `KANCIL_ENV`, `KANCIL_PUBLIC_URL`.

Container berjalan sebagai uid 1000. Di Linux, folder `./migrations` dan `./kb_hooks` harus bisa
ditulis uid itu (biasanya sudah, karena milik user pertama di mesin).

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

## Membangun image dasar

```bash
docker build -t kancilbase --build-arg VERSION=v0.1.0 .
```

Tiga tahap: build admin UI (Node 22), binary Go statis (`CGO_ENABLED=0`), lalu runtime Alpine
dengan sertifikat CA dan healthcheck ke `/api/health` (liveness). Untuk orkestrator, `GET /api/health?ready=1`
adalah readiness (database, migrasi, realtime) dan `GET /api/metrics` adalah metrik Prometheus yang aktif
hanya bila `KANCIL_METRICS_TOKEN` diisi; lihat [observability.md](https://github.com/Ramdhannp/kancilbase/blob/develop/docs/observability.md).
