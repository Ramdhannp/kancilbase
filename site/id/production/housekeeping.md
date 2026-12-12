# Pembersihan berkala (housekeeping)

Tabel sistem bertambah terus bila tidak dirawat. KancilBase membersihkannya sendiri lewat dua
pekerjaan latar belakang yang berjalan di `kancil serve` dan `kancil dev`:

1. **Housekeeping** (sesi, token, outbox realtime, `_logs`, dll.) berjalan tiap
   `KANCIL_HOUSEKEEPING_INTERVAL` (bawaan 10 menit; putaran pertama 15 detik setelah start). Aman
   dengan banyak instance: satu putaran hanya dikerjakan satu instance (kunci advisory Postgres),
   dan penghapusan dilakukan per batch 1.000 baris (maksimal 100 batch per langkah per putaran) supaya
   tabel besar tidak terkunci lama.
2. **Pembersih berkas** (tiap 5 menit) dan **penjadwal cron** (riwayat job).

## Apa yang dibersihkan dan berapa lama disimpan

| Data | Masa simpan | Cara mengubah |
| --- | --- | --- |
| Sesi login (`_sessions`) yang kedaluwarsa atau dicabut | 7 hari sesudahnya | tetap |
| Token verifikasi/reset (`_auth_tokens`) yang kedaluwarsa | 24 jam sesudahnya | tetap |
| State OAuth2 (`_oauth_states`) yang kedaluwarsa | langsung | tetap |
| Sesi dan token milik record yang sudah dihapus | langsung | tetap |
| Outbox realtime (`_realtime_outbox`) | **5 menit** (jendela replay `Last-Event-ID`) | `KANCIL_REALTIME_OUTBOX_TTL` |
| Koneksi realtime basi (`_realtime_connections`, instance mati) | saat heartbeat berhenti | tetap |
| Log (`_logs`) | **30 hari** | `PATCH /api/admin/settings/logs` `{ "retentionDays": n }` (1–3650; `0` = simpan selamanya) atau Settings → Logs |
| Riwayat cron (`_cron_runs`) | 7 hari (dibersihkan tiap jam); baris `running` yatim ditandai gagal setelah 5 menit | tetap |
| Berkas `pending` yang tidak pernah dipasang | **24 jam**, lalu ditandai untuk dihapus | `files.orphan_ttl_hours` (lihat di bawah) |
| Isi berkas `pending_delete` | dihapus pembersih tak lama setelah perubahan database di-COMMIT | — |
| Baris metadata berkas `deleted` | 168 jam (7 hari) | `files.purge_after_hours` (lihat di bawah) |

`files.orphan_ttl_hours` dan `files.purge_after_hours` adalah kunci di tabel `_settings`. Belum ada
endpoint atau halaman admin untuk mengubahnya; ubah lewat SQL (nilai berupa angka jam positif, sampai
87.600), mis.:

```sql
INSERT INTO _settings (key, value) VALUES ('files.orphan_ttl_hours', '48')
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now();
```

Nilai yang tidak valid diabaikan dan bawaan dipakai, supaya setelan salah tidak mematikan pembersihan.

### Yang tidak dibersihkan

Tabel berikut tidak punya retensi otomatis dan tumbuh selama dipakai. Pantau ukurannya dan
bersihkan dengan SQL bila perlu:

- `_otp_logs` dan `_payment_transactions` (log plugin OTP dan pembayaran; `_payment_transactions`
  juga catatan transaksi yang mungkin perlu kamu simpan untuk keperluan akuntansi).
- `_migrations` dan riwayat perubahan rule/skema (kecil, dan sebaiknya disimpan).
- Data aplikasimu sendiri.

## Memantau

Metrik `kancil_housekeeping_*` ([Observabilitas](/id/production/observability)) menunjukkan putaran
yang berjalan, baris yang dibersihkan per langkah (`sessions`, `auth_tokens`, `oauth_states`,
`orphan_sessions`, `orphan_tokens`, `realtime_outbox`, `cron_runs`, `logs`), dan waktu putaran
terakhir. Buat peringatan bila `kancil_housekeeping_last_run_timestamp_seconds` lebih tua dari
beberapa kali interval, atau `kancil_housekeeping_last_run_failed` bernilai 1. Hasil tiap putaran
yang bekerja juga tercatat di `_logs` sebagai `housekeeping.sweep`.

Memperpendek `KANCIL_HOUSEKEEPING_INTERVAL` membuat pembersihan lebih rapat tetapi tidak
memperpendek masa simpan di atas; jendela replay realtime yang sebenarnya = TTL outbox sampai TTL
ditambah interval.
