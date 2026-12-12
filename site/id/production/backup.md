# Backup dan restore

Hampir semua state KancilBase ada di PostgreSQL, jadi backup yang baik berarti backup Postgres
yang rutin **dan sudah pernah dicoba di-restore**. Yang perlu dicakup:

| Yang dicadangkan | Isinya | Cara |
| --- | --- | --- |
| **Database PostgreSQL** | data collection, `_collections` (skema dan rule), akun dan sesi, setelan (`_settings`), log, riwayat migrasi, dan, bila drivernya `postgres`, **isi berkas** (`_file_chunks`) | `pg_dump`, atau backup/PITR layanan Postgres terkelola |
| **Folder berkas** `KANCIL_STORAGE_DIR` | isi berkas bila drivernya `local` | salin/snapshot volume, **bersamaan** dengan dump database |
| **Bucket S3** | isi berkas bila drivernya `s3` | versioning/replication di sisi penyedia |
| **Repositori proyek** | `migrations/`, `kb_hooks/`, `kancil.json`, kode | git |
| **Rahasia** | `DATABASE_URL`, `KANCIL_FILE_SECRET`, token, kredensial S3/SMTP, kunci plugin | secret manager; jangan taruh di backup database |

Dua hal yang perlu diketahui tentang isi database:

- **Rahasia penandatangan JWT dan client secret OAuth2 ada di database** (`_settings`). Backup
  database berarti ikut menyimpan rahasia itu; perlakukan berkas dump sebagai data sensitif
  (terenkripsi, akses terbatas). Sebaliknya, restore database mengembalikan secret JWT yang sama,
  sehingga token yang masih berlaku tetap sah.
- Kredensial SMTP, kredensial S3, dan kunci plugin **tidak** ada di database; simpan di tempat lain.

## Backup dengan `pg_dump`

Format custom (`-Fc`) terkompresi dan memungkinkan restore selektif:

```bash
pg_dump -Fc "$DATABASE_URL" -f kancil-$(date +%F).dump
```

Dengan Docker Compose bawaan repositori:

```bash
docker compose exec db pg_dump -U kancil -Fc kancil > kancil-$(date +%F).dump
```

Atur jadwal harian (cron/CronJob), simpan di lokasi terpisah dari server database, dan tentukan
masa simpan. Untuk RPO yang lebih kecil dari sehari, pakai arsip WAL / point-in-time recovery
(otomatis di sebagian besar layanan Postgres terkelola).

## Restore

```bash
createdb -h HOST -U USER kancil_baru
pg_restore --no-owner -d "postgres://USER@HOST/kancil_baru" kancil-2026-12-12.dump

DATABASE_URL=postgres://USER@HOST/kancil_baru KANCIL_ENV=production kancil serve
```

Diuji untuk panduan ini pada database dengan collection, pengguna, dan record: setelah
`pg_restore` ke database baru, `kancil serve` langsung hidup dengan `GET /api/health?ready=1` →
`200` (database, migrasi, dan realtime `ok`), token superuser yang diterbitkan **sebelum** backup masih
diterima, pengguna bisa login, dan record muncul. Migrasi sistem yang lebih baru dari dump
dijalankan otomatis saat start; jalankan `kancil migrate up` untuk migrasi proyek yang baru.

### Yang berubah setelah restore

- **Sesi dan refresh token** kembali ke keadaan saat backup. Pengguna yang login atau me-refresh
  token sesudahnya mungkin ditolak (`401`); mereka cukup login ulang. Refresh token yang sudah
  dirotasi lalu dipakai lagi bisa mencabut sesinya.
- **Realtime**: id outbox dipulihkan dari backup, jadi klien yang menyambung ulang dengan
  `Last-Event-ID` lebih besar dari yang pernah diberikan menerima event `reset` dan memuat ulang
  data (perilaku yang benar).
- **Plugin pembayaran/OTP**: status transaksi di `_payment_transactions` bisa tertinggal dari
  penyedia. Cocokkan dengan dashboard penyedia untuk transaksi di sekitar waktu backup.
- **Berkas**: baris database yang menunjuk berkas yang tidak ada di storage tidak bisa dilayani;
  objek di storage yang tidak lagi dirujuk database dibiarkan. Karena itu backup database dan
  berkas (folder `local` atau bucket S3) harus diambil pada waktu yang berdekatan.

## Dampak driver berkas Postgres

Driver `postgres` menyimpan isi berkas di tabel `_file_chunks`, jadi:

- **Ukuran dump dan waktu restore membesar** seiring ukuran semua berkas; berkas 5 MB × 10.000 =
  ±50 GB di database dan di setiap dump.
- Backup dan restore berkas **tercakup otomatis dan konsisten** dengan baris database (satu dump,
  satu titik waktu). Ini keuntungan terbesarnya untuk instalasi kecil.
- Memotong dump dengan `--exclude-table-data=_file_chunks` mempercepat backup, tetapi semua berkas
  di driver ini hilang saat restore: jangan lakukan kecuali kamu punya salinan lain.
- Untuk berkas besar atau banyak, pindah ke driver `s3` (atau `local` dengan snapshot volume);
  berkas yang sudah ada **tidak** dipindahkan otomatis ketika driver diganti.

Bandingkan dengan driver lain di [Berkas dan storage](/id/guide/files#driver-penyimpanan).

## Latihan restore

Backup yang belum pernah di-restore belum bisa dipercaya. Jadwalkan latihan berkala: restore dump
terbaru ke database sementara, jalankan `kancil serve` dengan `DATABASE_URL` itu di port lain, cek
`/api/health?ready=1`, login, dan baca beberapa record dan berkas.

## Sebelum migrasi destruktif

Selalu ambil dump segar sebelum menjalankan `kancil migrate up --confirm …` atau `--yes` untuk file
destruktif ([Migrasi saat deploy](/id/production/migrations)): `kancil migrate down` tidak
mengembalikan data yang sudah terhapus.
