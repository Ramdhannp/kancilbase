# Quickstart

Dari nol sampai record pertama lewat API dalam beberapa menit. Semua perintah di halaman ini
dijalankan terhadap binary `kancil` hasil build dari kode terkini.

::: tip Binary dan image rilis
Setiap [GitHub Release](https://github.com/Ramdhannp/kancilbase/releases) memuat arsip
`kancil_<versi>_<os>_<arch>` (Linux, macOS, Windows) beserta `checksums.txt`, dan imagenya
`ghcr.io/ramdhannp/kancilbase:v0.5.0`. Anda bisa melewati langkah build di bawah: ekstrak arsipnya
lalu jalankan `./kancil dev` (Jalur B), atau pakai image (Jalur A).
:::

## Jalur A: Docker Compose

```bash
git clone https://github.com/Ramdhannp/kancilbase.git
cd kancilbase
docker compose up
```

Compose menyalakan PostgreSQL 16, menjalankan `kancil migrate up`, lalu menyajikan KancilBase di
<http://localhost:8090>. Rincian service dan pengaturan production ada di
[Docker dan deploy](/id/production/docker).

## Jalur B: `kancil dev`

Butuh Go 1.27+ dan Node.js 22+ untuk membangun dari sumber.

```bash
git clone https://github.com/Ramdhannp/kancilbase.git
cd kancilbase
(cd ui && npm ci && npm run build:embed)   # admin UI ikut tertanam di binary
go run ./cmd/kancil dev
```

Bila `DATABASE_URL` kosong, `kancil dev` mengunduh PostgreSQL 16 lokal satu kali ke
`~/.kancilbase/postgres/` (butuh internet pada pemakaian pertama), menyimpan data proyek di
`./kb_data`, menjalankan migrasi yang tertunda, dan mencetak alamat server:

```text
  Admin UI   http://localhost:8090/_/
  REST API   http://localhost:8090/api/
  Health     http://localhost:8090/api/health (siap: http://localhost:8090/api/health?ready=1)

  Belum ada superuser. Buka http://localhost:8090/_/ untuk membuatnya.
```

Tidak bisa memakai `kancil dev` (platform tidak didukung, tanpa internet, atau berjalan sebagai
root)? Isi `DATABASE_URL` ke Postgres 14+ milikmu sendiri atau pakai Jalur A.

Mode `dev` punya dua kebiasaan yang penting dipahami:

- Setiap perubahan skema (collection, field, rule) ditulis juga sebagai **file migrasi** di
  `./migrations`. File itu yang kamu commit dan jalankan di production
  (lihat [Collections](/id/guide/collections#dari-dev-ke-production)).
- File di `./kb_hooks` dimuat ulang otomatis saat berubah ([JS hooks](/id/guide/hooks)).

## 1. Buat superuser pertama

Pilih salah satu. Semuanya hanya bisa dipakai **sekali**: setelah ada superuser, endpoint setup
menjawab `403`.

**Lewat admin UI.** Buka `http://localhost:8090/_/` dan isi halaman setup. Bila server memakai
`KANCIL_SETUP_TOKEN`, halaman itu juga meminta token tersebut.

**Lewat terminal** (butuh `DATABASE_URL`, sedangkan `kancil dev` tidak mencetak alamat PostgreSQL
tertanamnya, jadi di Jalur B pakai admin UI atau API; password diminta interaktif atau dari stdin):

```bash
echo 'ganti-dengan-password-kuat' | kancil superuser create --email admin@contoh.id --password-stdin
# ✓ Superuser admin@contoh.id dibuat (id …). Halaman setup sekarang nonaktif.
```

**Lewat API.** Respons berisi token yang langsung bisa dipakai:

```bash
curl -s -X POST http://localhost:8090/api/admin/setup \
  -H 'Content-Type: application/json' \
  -d '{"email":"admin@contoh.id","password":"ganti-dengan-password-kuat"}'
```

Password minimal 10 karakter, tidak boleh memuat bagian email, tidak boleh termasuk daftar
password umum, dan bukan satu karakter yang diulang. Simpan `token` dari respons:

```bash
export TOKEN='eyJhbGciOi…'   # nilai "token" dari respons di atas
```

Access token berlaku 15 menit. Untuk sesi yang lebih lama, login ulang atau pakai refresh token
(lihat [Auth](/id/guide/auth)).

## 2. Buat collection dan field

Collection baru **selalu terkunci**: semua rule kosong, artinya hanya superuser yang boleh
membaca dan menulis. Ini sengaja; kamu membuka akses secara eksplisit lewat rule.

**Lewat admin UI.** Buka **Collections**, tekan **Collection baru**, ketik `posts`, lalu tekan
**Buat collection**. Di tab **Fields** tekan **Field baru**, ketik `title`, biarkan tipenya
`text`, centang **Wajib diisi**, lalu tekan **Tambah field**.

**Lewat API.**

```bash
B=http://localhost:8090
H1="Authorization: Bearer $TOKEN"; H2='Content-Type: application/json'

curl -s -X POST $B/api/admin/collections -H "$H1" -H "$H2" -d '{"name":"posts"}'
curl -s -X POST $B/api/admin/collections/posts/fields -H "$H1" -H "$H2" \
  -d '{"name":"title","type":"text","required":true}'
```

Dengan cara mana pun, `kancil dev` menulis perubahan itu sebagai **file migrasi** di `./migrations`
(tiga file untuk langkah di halaman ini, mis. `./migrations/1797057650_create_posts.sql`). Lewat API
setiap panggilan menjawab collection terbaru, `sql` yang dijalankan, dan path file migrasi yang
ditulis. Tambahkan `?dryRun=true` untuk melihat SQL tanpa mengubah apa pun.

## 3. Buka akses dengan rule

**Lewat admin UI.** Buka tab **Rules** pada `posts`. Di tampilan **Ringkas**, atur **Baca**
(`list` dan `view`) ke **Publik**, tekan **Simpan rule**, lalu konfirmasi dengan **Simpan** di
dialog.

**Lewat API.**

```bash
curl -s -X PATCH $B/api/admin/collections/posts/rules -H "$H1" -H "$H2" \
  -d '{"rules":{"list":"@public","view":"@public"}}'
```

Sekarang siapa pun boleh membaca `posts`, sedangkan menulis tetap khusus superuser.
Sintaks rule lengkap ada di [Access rules](/id/guide/rules).

## 4. Tulis dan baca record

**Lewat admin UI.** Buka tab **Records** pada `posts`, tekan **Record baru**, ketik
`Halo KancilBase` sebagai title, lalu tekan **Buat record**.

**Lewat API,** sebagai superuser, lalu sebagai pemanggil anonim:

```bash
# Superuser membuat record
curl -s -X POST $B/api/collections/posts/records -H "$H1" -H "$H2" -d '{"title":"Halo KancilBase"}'
# {"created_at":"…","id":"528086a8-…","title":"Halo KancilBase","updated_at":"…"}
```

Dengan cara mana pun, pemanggil anonim (tanpa token) sekarang bisa membaca daftar record, tetapi
tidak bisa menulis:

```bash
B=http://localhost:8090; H2='Content-Type: application/json'   # lewati bila masih terisi dari langkah 2

# Anonim membaca daftar
curl -s $B/api/collections/posts/records
# {"page":1,"perPage":30,"totalItems":1,"totalPages":1,"items":[{…,"title":"Halo KancilBase",…}]}

# Anonim mencoba menulis: ditolak rule
curl -s -X POST $B/api/collections/posts/records -H "$H2" -d '{"title":"x"}'
# 403 {"code":403,"message":"Rule menolak akses.","data":{}}
```

::: tip Halaman ini diuji
`scripts/quickstart-smoke.sh` menjalankan langkah 1 sampai 4 lewat admin UI di mesin bersih di CI
dan gagal bila total melewati lima menit (unduhan PostgreSQL pertama dicatat terpisah). Jaga
keduanya tetap sama saat halaman ini diubah.
:::

## 5. Langkah berikutnya

- Model data lengkap: [Collections dan field](/id/guide/collections)
- Siapa boleh apa: [Access rules](/id/guide/rules)
- Pendaftaran dan login pengguna aplikasimu: [Auth](/id/guide/auth)
- Dari aplikasi web: [JS SDK](/id/guide/sdk)
- Semua perintah `kancil`: [CLI reference](/id/guide/cli)
- Siap meluncur: [Docker dan deploy](/id/production/docker).
