# Observabilitas: health, readiness, metrik

Tiga endpoint, semuanya tanpa dependensi luar (metrik ditulis manual di `internal/metrics`).

| Endpoint | Akses | Isi |
| --- | --- | --- |
| `GET /api/health` | publik | **Liveness**: hanya ping database. 200 `{"code":200,"message":"OK"}`, 503 bila database tak terjangkau. Dipakai `HEALTHCHECK` Docker. |
| `GET /api/health?ready=1` atau `GET /api/health/ready` | publik | **Readiness**: database, migrasi sistem, dan listener realtime. |
| `GET /api/metrics` | `Authorization: Bearer <token>`, opt-in | Metrik format teks Prometheus 0.0.4. |

## Readiness

Sama dengan liveness bila `ready` kosong atau `0`. Dengan `ready=1` (juga `true`) pemeriksaannya:

| Pemeriksaan | `ok` | `fail` / lainnya |
| --- | --- | --- |
| `database` | ping berhasil (batas 3 detik) | `fail` |
| `migrations` | semua migrasi sistem (`migrate.System()`) tercatat di `_migrations` | `fail` (ada yang belum diterapkan, atau tabel tak terbaca); `unknown` bila database mati |
| `realtime` | broker siap dan koneksi `LISTEN` tersambung | `starting` (belum LISTEN pertama), `fail` (LISTEN putus, sedang menyambung ulang), `disabled` (tidak ada broker; tidak membuat 503) |

Semua baik: 200 `{"code":200,"message":"OK","checks":{...}}`. Ada yang gagal: **503** dengan
`{"code":503,"message":"Belum siap melayani trafik.","data":{"checks":{...}}}`. Hanya nama pemeriksaan dan
statusnya yang dikirim, tanpa pesan galat atau detail koneksi, karena endpoint ini publik. Pakai readiness
untuk `readinessProbe`/load balancer dan liveness untuk `livenessProbe`: database yang sesaat lambat
sebaiknya melepas instance dari rotasi, bukan membuatnya di-restart.

## Metrik

Aktif **hanya bila `KANCIL_METRICS_TOKEN` diisi** (minimal 16 karakter, mis. `openssl rand -hex 24`; lebih
pendek ditolak saat start). Tanpa token endpoint tidak terdaftar sama sekali (404, sama dengan path
yang tidak ada) dan tidak ada middleware pencatat yang terpasang, jadi tidak ada biaya runtime.

```bash
export KANCIL_METRICS_TOKEN=$(openssl rand -hex 24)
curl -H "Authorization: Bearer $KANCIL_METRICS_TOKEN" http://localhost:8090/api/metrics
```

```yaml
# prometheus.yml
scrape_configs:
  - job_name: kancil
    metrics_path: /api/metrics
    authorization: { type: Bearer, credentials_file: /etc/prometheus/kancil.token }
    static_configs: [{ targets: ["kancil:8090"] }]
```

- Token dibandingkan konstan-waktu. Tanpa header, skema selain `Bearer`, atau token salah: **401** dengan
  `WWW-Authenticate: Bearer`. Sesi superuser **bukan** pengganti token ini.
- Tebakan salah dibatasi per IP: 10 per menit, lalu **429** `Retry-After` (juga untuk token yang benar sampai
  jendela lewat); scrape yang sah mereset hitungan. Token tidak pernah masuk log, respons, atau pesan galat;
  banner startup hanya menyebut variabelnya.
- Respons `text/plain; version=0.0.4; charset=utf-8`, `Cache-Control: no-store`.

### Daftar metrik

| Metrik | Tipe | Label | Isi |
| --- | --- | --- | --- |
| `kancil_http_requests_total` | counter | `method`, `route`, `status` | Request per metode, **pola route mux** (mis. `/api/collections/{collection}/records/{id}`), dan status. |
| `kancil_http_request_duration_seconds` | histogram | `method`, `route` | Durasi; bucket 5 ms … 10 s. Stream SSE tercatat saat koneksi putus. |
| `kancil_http_requests_in_flight` | gauge | | Request yang sedang berjalan. |
| `kancil_realtime_clients` | gauge | | Koneksi SSE aktif di instance ini. |
| `kancil_realtime_listener_up` | gauge | | 1 bila `LISTEN` tersambung. |
| `kancil_realtime_events_total`, `_delivered_total`, `_filtered_total` | counter | | Event diproses, dikirim ke klien, dan disaring. |
| `kancil_db_pool_connections` | gauge | `state` (`acquired`, `idle`, `constructing`) | Koneksi pool pgx. |
| `kancil_db_pool_max_connections` | gauge | | Batas pool. |
| `kancil_db_pool_acquire_total`, `_wait_total`, `_canceled_total`, `_seconds_total` | counter | | Pengambilan koneksi, yang harus menunggu (pool penuh), yang dibatalkan, dan total waktu tunggu. |
| `kancil_file_uploads_total` | counter | `result` (`ok`, `failed`) | Unggahan `/api/files/upload` yang sampai ke penyimpanan. |
| `kancil_file_upload_bytes_total` | counter | | Byte unggahan yang berhasil. |
| `kancil_build_info` | gauge | `version` | Selalu 1. |
| `kancil_process_start_time_seconds` | gauge | | Waktu proses mulai (unix). |
| `go_goroutines`, `go_memstats_bytes{kind}`, `go_gc_cycles_total` | gauge/counter | | Runtime Go. |
| `kancil_metrics_dropped_series_total` | counter | | Seri baru yang dibuang karena melewati batas 2000 seri per metrik. |

**Kardinalitas dijaga**: label `route` adalah pola mux yang cocok, bukan URL, jadi id dan query tidak
menjadi seri. Pola catch-all `/` (endpoint kustom JS dan path yang tidak dikenal) dan request tanpa
route digabung sebagai `route="other"`; metode di luar GET/POST/PUT/PATCH/DELETE/HEAD/OPTIONS
menjadi `OTHER`. Metrik bersifat per instance (memori); agregasikan di Prometheus.

### Belum ada

Metrik **panjang antrean log** dan **run housekeeping** yang disebut di issue P3-B10 tidak disertakan:
di basis kode ini belum ada antrean log asinkron maupun job housekeeping (keduanya milik P3-B9/#146
dan P3-B7/#144 yang belum masuk). Saat keduanya ada, daftarkan lewat `metrics.Registry`
(`Func`/`NewCounterVec`) di `appMetrics()` (`internal/api/metrics.go`).

## Dampak ukuran binary

Diukur dengan `scripts/build.sh` (linux/amd64, UI tertanam), commit sebelum vs sesudah perubahan ini:
27.062.456 → 27.140.280 byte, **+77.824 byte (+0,29%)**. Gerbang CI (`size-gate.sh`) memakai angka
runner dan tetap berlaku (batas 30 MB, kenaikan ≤ 10%).
