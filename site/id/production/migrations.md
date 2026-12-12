# Migrasi saat deploy

Prinsipnya: **skema production hanya berubah lewat file migrasi yang sudah ditinjau**. Kamu
mengubah skema di `dev`, KancilBase menulis file migrasi, kamu meng-commit dan me-review file itu
seperti kode, lalu `kancil migrate up` menjalankannya di production sebagai langkah deploy.

## Alurnya

1. **Di mesin dev** (`KANCIL_ENV=dev`): ubah collection, field, atau rule lewat admin UI atau API.
   File ditulis ke `./migrations` (mis. `1797057650_create_posts.sql`).
2. **Commit dan review.** Baca SQL-nya. Baris `-- destructive: true` menandai perubahan yang
   menghapus atau mengubah data (hapus kolom/tabel, ganti tipe).
3. **Build image atau artefak** yang membawa folder `migrations/` bersama kodemu
   ([Docker dan deploy](/id/production/docker)).
4. **Cadangkan database** bila ada file destruktif ([Backup dan restore](/id/production/backup)).
5. **Jalankan migrasi sebagai satu langkah tersendiri**, sebelum instance baru menerima trafik:

   ```bash
   kancil migrate status      # apa yang tertunda?
   kancil migrate up          # jalankan
   ```

6. **Naikkan instance baru** (rolling deploy) dan cek `GET /api/health?ready=1`.

`kancil serve` **tidak** menjalankan migrasi proyek. Bila ada file yang tertunda, ia hanya
mencatat peringatan saat start:

```text
level=WARN msg="1 file migrasi belum dijalankan. Jalankan `kancil migrate up` …" files=[1797099999_drop_views.sql]
```

(Peringatan itu menyarankan `kancil migrate up`, dan `kancil migrate status` untuk melihat file yang tertunda; `GET /api/admin/migrations/preview` menampilkan SQL yang akan dijalankan.)
Migrasi **sistem** (tabel `_*` milik KancilBase) berjalan otomatis saat `serve` start, dan
pemeriksaan readiness hanya memeriksa migrasi sistem, jadi migrasi proyek yang tertunda tidak
membuat `?ready=1` gagal.

## Menjalankannya di platformmu

**Docker Compose** (sudah ada di `docker-compose.yml` repo): service `migrate` berjalan sekali
sebelum `kancil` dimulai.

```bash
docker compose run --rm migrate up
```

**`docker run`** dengan image proyekmu:

```bash
docker run --rm -e DATABASE_URL="$DATABASE_URL" proyek-saya migrate up
```

**Kubernetes**: jalankan sebagai `Job` (atau Helm pre-upgrade hook) yang selesai sebelum
`Deployment` baru dirilis, dengan image dan `DATABASE_URL` yang sama:

```yaml
containers:
  - name: migrate
    image: registry.contoh.id/proyek-saya:v1.4.0
    args: ["migrate", "up"]
    envFrom: [{ secretRef: { name: kancil-env } }]
```

`migrate up` memakai advisory lock Postgres, jadi menjalankannya dari beberapa tempat sekaligus
aman: satu proses bekerja, yang lain menunggu lalu tidak punya pekerjaan. Setiap file dicatat sekali
di `_migrations` beserta checksum; file yang isinya berubah setelah dijalankan ditandai berubah di
`migrate status`.

## Migrasi destruktif

`migrate up` **berhenti** bila ada file destruktif yang belum dikonfirmasi, dan tidak menjalankan
apa pun:

```text
Tidak ada migrasi yang dijalankan. File berikut butuh konfirmasi:
  - 1797099999_drop_views.sql (destruktif)
kancil migrate: ulangi dengan --confirm <file> atau --yes; bila metadata berbeda, periksa lalu pakai --force
```

Konfirmasi file tertentu dengan `--confirm 1797099999_drop_views.sql`, atau semuanya dengan
`--yes` (untuk CI yang sudah kamu percaya). Sebelum itu:

- **Cadangkan dulu.** Mengembalikan data yang terhapus hanya mungkin dari backup.
- **Pisahkan perubahan dalam dua rilis** (expand/contract) bila instance lama masih berjalan
  selama rolling deploy: rilis pertama menambah kolom baru dan membuat kode membaca keduanya;
  rilis berikutnya, setelah semua instance baru, baru menghapus kolom lama. Selama rolling deploy
  instance lama dan baru berbagi satu database, jadi skema harus cocok untuk keduanya.
- Perubahan destruktif lewat admin UI/API di `dev` juga meminta konfirmasi tertulis
  (nama collection) sebelum file dibuat.

## Mundur

```bash
kancil migrate down          # rencana: SQL dan dampaknya (dry-run)
kancil migrate down --yes    # jalankan, satu migrasi terakhir
```

`down` menjalankan bagian `-- kancil:down` file itu dan membalik metadata dalam satu transaksi.
File buatan KancilBase mendapat bagian `down` otomatis bila DDL-nya bisa dibalik (tabel, kolom,
atau index baru); file lain butuh `down` tulisan tangan. **Data yang sudah terhapus tidak kembali**:
`down` untuk `DROP COLUMN` hanya menambah kolomnya lagi, kosong. Untuk pemulihan data, restore backup.

## Rule yang diubah langsung di production

Rule boleh diubah di production lewat admin UI/API walau skema terkunci, dan perubahannya tercatat
di audit (`GET …/rules/history`). Perubahan itu **tidak** otomatis ada di file migrasi, sehingga
`kancil serve` memperingatkan saat start:

```text
level=WARN msg="rule di database berbeda dari file migrasi; buat snapshot agar tercatat" collection=posts op=list …
```

Ambil perubahan itu ke repositori dengan snapshot, di mesin yang terhubung ke database tersebut:

```bash
kancil migrate snapshot --dry-run   # lihat file yang akan ditulis
kancil migrate snapshot             # tulis, lalu commit
```

Selama selisih belum di-snapshot, `migrate up` berikutnya yang metadata "sebelum"-nya berbeda dari
database berhenti (gunakan `--force` hanya setelah memeriksanya). Peringatan startup bisa dimatikan
dengan `KANCIL_WARN_RULE_DRIFT=false`, tetapi sebaiknya jangan.

## Membuka kunci skema production

Di `production`, `POST /api/admin/collections` dan sejenisnya dijawab `403` `schema_locked`.
Untuk keadaan darurat, superuser dapat membukanya sementara, dengan pengakuan eksplisit atas
peringatannya:

```bash
curl -s -X PATCH $B/api/admin/settings/schema -H "$H1" -H "$H2" \
  -d '{"allowSchemaChangesInProduction": true, "confirm": true, "reason": "perbaikan insiden #123"}'
```

Perubahan langsung mengubah tabel production tanpa file migrasi yang ditinjau, skema bisa berbeda
antar instance dan dari repositori, dan penghapusan field/collection menghapus data permanen. Kunci
kembali dengan `"allowSchemaChangesInProduction": false` dan jalankan `kancil migrate snapshot`
sesudahnya. Perubahan izin ini tercatat di `_logs` (`schema.lock.change`).
