# Registri hook, endpoint, dan job plugin

Paket `internal/plugins` (`hooks.go`) adalah registri tempat plugin mendaftarkan hook record
`before*` dan `after*`. Hook plugin adalah kode Go di dalam binary; hook JS di `kb_hooks/` tidak
berubah. Keduanya memenuhi `records.HookRunner`, jadi layanan record tidak tahu bedanya.

## Mendaftar

```go
reg := plugins.NewRegistry()
err := reg.Register("midtrans",
    plugins.Hook{Event: "onRecordBeforeCreate", Collection: "orders", Run: func(ctx context.Context, ev *records.HookEvent) error {
        ev.Record["status"] = "pending"      // before*: boleh mengubah data
        return nil
    }},
    plugins.Hook{Event: "onRecordAfterUpdate", Collection: plugins.AllCollections, Order: 10, Run: notify},
)
reg.SetEnabled("midtrans", true)             // plugin baru NONAKTIF
```

- `Event` salah satu dari `plugins.Events` (enam event yang sama dengan hook JS).
- `Collection` nama collection atau `"*"` (semua). Wajib diisi.
- `Order`: lebih kecil lebih dulu; sama = urutan pendaftaran. Urutan nama plugin tidak berpengaruh.
- `Register` bersifat semua-atau-tidak: satu hook tidak valid (event tak dikenal, collection kosong,
  handler nil, nama plugin di luar `^[a-z][a-z0-9]*(-[a-z0-9]+)*$` / 40 karakter) membatalkan semuanya.
- `Unregister(name)` mencopot plugin dan semua hook-nya; mendaftar ulang membuatnya nonaktif lagi.

## Perilaku

| | `before*` | `after*` |
| --- | --- | --- |
| Kapan | Di dalam transaksi request, setelah pre-check rule | Setelah COMMIT, memakai pool |
| `ev.Record` | Boleh diubah (divalidasi ulang sebagai kode server tepercaya) | Salinan, perubahan diabaikan |
| Error | Menghentikan rantai dan membatalkan operasi (ROLLBACK) | Hanya dicatat; hook berikutnya tetap jalan |
| Panic | Ditangkap, jadi error 500 | Ditangkap, dicatat |

- Hanya plugin **aktif** yang berjalan. `SetEnabled` berlaku untuk eksekusi berikutnya.
- Return `*records.HookError` (boleh dibungkus `fmt.Errorf("%w")`) untuk menolak dengan status dan
  pesan sendiri (4xx, dengan `Data`); pesan itu sampai ke klien. Error lain dan panic menjadi 500
  dengan pesan generik `hook plugin <nama> gagal`; detailnya hanya di log server.
- Teks error yang masuk log (dan `HookError.Cause`) disamarkan lewat `hooks.RedactText`
  (Bearer, JWT, `password|secret|token|api_key = nilai`). Plugin tetap sebaiknya tidak menaruh
  kredensial di pesan error.
- Hook plugin berjalan **sebelum** hook JS (`plugins.Chain(registry, js)` di `serve`). Penolakan
  plugin menghentikan rantai, jadi hook JS tidak berjalan. Untuk `after*`, semua runner dijalankan.
- Registri aman dipakai bersamaan (RWMutex); `List()` mengembalikan ringkasan hook (plugin, event,
  collection, order, aktif) dalam urutan eksekusi untuk admin UI.

## Konteks sistem

Beberapa perubahan record dibuat server sendiri setelah membuktikan haknya di luar rule pengguna.
Saat ini satu-satunya: `POST /api/collections/{auth}/confirm-verification` mengubah `verified`
menjadi `true` lewat `records.Service.UpdateSystem`. Jalurnya sama dengan `PATCH` record, jadi
hook `onRecordBeforeUpdate`/`onRecordAfterUpdate` (plugin dan JS) berjalan, berkas disinkronkan, dan
event update masuk `_realtime_outbox` (snapshot tanpa field tersembunyi, seperti perubahan lain).

Bedanya untuk hook:

- `ev.System` bernilai `true` (di hook JS: `e.system`), dan `ev.Auth` kosong (`e.auth === null`).
  Jangan memakai `Auth` untuk memutuskan siapa pelakunya; periksa `System`.
- Rule `update` pengguna tidak dinilai. Field sistem seperti `verified` boleh diisi.
- Token verifikasi dikonsumsi di transaksi yang sama, **sebelum** hook `before*`. Token yang tidak
  berlaku tidak pernah memicu hook. Hook `before*` yang menolak (4xx) membatalkan seluruh
  transaksi: `verified` tetap `false` dan tokennya belum terpakai.
- Perubahan lewat `PATCH` biasa selalu `System == false`.

## Rollback dan cek akses

Urutan satu request (sama dengan hook JS, PRD 5.2): pre-check login → transaksi dibuka →
`before*` → INSERT/UPDATE/DELETE dengan rule → COMMIT → `after*`.

- **Pre-check.** Rule yang mewajibkan login menolak anonim dengan 401 (403 untuk pre-check lain)
  sebelum body dibaca; hook tidak berjalan. Update/delete: baris dikunci hanya bila lolos rule, jadi
  `before*` tidak berjalan untuk pemanggil yang tidak berhak. Create: rule dinilai terhadap baris
  baru, jadi `before*` sempat berjalan lalu ROLLBACK.
- **Rule menilai data akhir**, termasuk perubahan hook. Hook yang mengganti `owner` ke orang lain
  membuat rule create gagal (403) dan semuanya dibatalkan.
- **Perubahan hook divalidasi ulang** sebagai kode server tepercaya: field tersembunyi boleh
  diisi, field tidak dikenal atau nilai tidak valid memberi 400 (`id`, `created_at`, `updated_at`
  diabaikan). Tulisan hook batal bersama operasinya.
- **Semua yang gagal setelah `before*` membatalkan tulisan `ev.DB`**: validasi ulang, rule, unik
  (mis. email kembar), foreign key (hapus record yang masih dirujuk, 409), panic, dan error
  hook berikutnya. `after*` tidak berjalan untuk operasi yang gagal.
- **`after*` tidak membatalkan apa pun.** Operasi sudah COMMIT; error atau panic hanya dicatat.
  Tulisan `after*` lewat `ev.DB` (pool) ter-commit per perintah, bukan satu transaksi.
- **Satu perintah SQL yang gagal di `before*` membuat seluruh transaksi abort** (perilaku
  PostgreSQL), tidak seperti `$app.db()` di JS yang memakai SAVEPOINT per perintah. Untuk mencoba
  sesuatu yang boleh gagal, bungkus dengan `plugins.Scope`:

```go
err := plugins.Scope(ctx, ev.DB, func(db records.DB) error {
    _, err := db.Exec(ctx, `INSERT INTO audit ...`)
    return err
})
// err != nil: hanya isi Scope yang dibatalkan; hook boleh lanjut.
```

  `Scope` memakai SAVEPOINT pada transaksi request (`before*`) dan membuka transaksi sendiri pada
  pool (`after*`). Panic di dalam `fn` dibatalkan lalu diteruskan.

## Batas waktu

Setiap handler berjalan dengan deadline context `Registry.Timeout` (default `plugins.DefaultTimeout`
= 5 detik, sama dengan hook JS; `0` = default, negatif = tanpa batas). Handler wajib meneruskan
`ctx` ke query dan panggilan HTTP supaya benar-benar berhenti. Handler yang mengabaikan `ctx` dan
selesai setelah batas waktu tetap dianggap gagal (before*: operasi dibatalkan). Penting karena
`after*` berjalan sinkron di dalam request: handler yang menggantung tanpa batas akan menahan respons
dan `before*` memegang transaksi serta kunci baris selama ia berjalan.

## Konteks yang diterima handler

- `ev.Auth`: record pengguna yang login (nil = anonim/superuser). `ev.Original`: baris sebelum
  operasi (update/delete). `ev.DB`: transaksi request pada `before*`, pool pada `after*`.
- `hooks.MetaFrom(ctx)`: `RequestID` dan `Actor` (`superuser`, `<collection>:<id>`, `anon`) untuk
  menandai catatan atau log dengan request yang memicu hook.

## Cakupan CRUD

Hook plugin dipanggil oleh `records.Service` pada jalur yang sama dengan hook JS:

| Jalur | Hook dipanggil |
| --- | --- |
| `POST/PATCH/DELETE /api/collections/<c>/records…` (user, anonim, superuser) | Ya, enam event |
| Registrasi lewat OAuth2 (membuat record auth) | Ya (`Create`) |
| Simulasi rule (`…/rules/simulate`) | **Tidak** (efek samping di luar database) |
| Data tidak valid (`400`) | **Tidak** (ditolak sebelum hook) |
| Rule update/delete menolak (atau rule `null`) | **Tidak** (baris dikunci hanya bila lolos rule) |
| Rule create menolak | `before*` **sempat berjalan** (rule dinilai terhadap baris baru di transaksi yang sama), lalu ROLLBACK; `after*` tidak jalan |
| Penghapusan berantai lewat foreign key (`ON DELETE CASCADE`) | **Tidak** (baris turunan tidak lewat `Service`) |
| Pembaruan internal akun: verifikasi email, reset/upgrade hash password, tandai OAuth terverifikasi | **Tidak** (SQL langsung; sama seperti hook JS) |
| SQL langsung (`$app.db()`, migrasi) | **Tidak** |

## Batas saat ini

- Registri hanya di memori; status aktif dari `_plugins` diterapkan oleh `Loader` (lihat "Memuat plugin"). Plugin bawaan: Midtrans, Xendit, OTP WhatsApp (semua nonaktif sampai diaktifkan); panduan menulis sendiri di [plugin-authoring.md](plugin-authoring.md).
- Daftar hook tampil di `GET /api/admin/plugins`.
- Bagian ini hanya hook record; endpoint dan job dibahas di bagian berikutnya, pengaturan lewat `plugins.Setting` (lihat [plugin-authoring.md](plugin-authoring.md)).
- Hook plugin tidak ikut tercatat di log eksekusi hook JS (`_logs`).

# Endpoint plugin

`Registry.RegisterRoutes(name, routes...)` mendaftarkan endpoint di
`/api/plugins/<nama-plugin>/<path>` (PRD 4.6, mis. `/api/plugins/midtrans/checkout`). Dilayani oleh
`api.Server.Plugins` (di `serve` registri yang sama dengan hook).

```go
reg.RegisterRoutes("midtrans",
    plugins.Route{Method: "POST", Path: "checkout", Auth: plugins.AuthUser, Run: checkout},
    plugins.Route{Method: "POST", Path: "callback", Auth: plugins.AuthPublic, Run: callback},
    plugins.Route{Method: "GET", Path: "orders/:id", Auth: plugins.AuthSuperuser, Run: order},
)

func callback(ctx context.Context, r *plugins.Request) (*plugins.Response, error) {
    // r.Body = byte asli (verifikasi tanda tangan terhadap ini, bukan hasil decode ulang)
    if !validSignature(r.Body, r.Header.Get("X-Signature")) {
        return nil, &plugins.Error{Status: 403, Message: "Tanda tangan tidak valid."}
    }
    return plugins.JSONResponse(200, map[string]any{"ok": true}), nil
}
```

## Pendaftaran

- `Method`: GET, POST, PUT, PATCH, DELETE (huruf besar). `Auth` **wajib** diisi eksplisit:
  `AuthPublic` (siapa saja, mis. callback penyedia pembayaran), `AuthUser` (harus login),
  `AuthSuperuser`. Tidak ada default supaya tidak ada endpoint terbuka tanpa disengaja.
- `Path` relatif, tanpa `/` di ujung, maks. 200 karakter; segmen literal `[A-Za-z0-9][A-Za-z0-9._~-]*`
  (tanpa `.`/`..`, spasi, `%`, `?`); parameter `:id` atau `{id}` (nama `[A-Za-z][A-Za-z0-9_]*`,
  unik di satu path).
- Semua-atau-tidak. Method + path yang sama (parameter dianggap setara: `o/:id` = `o/{nama}`) di
  plugin yang sama ditolak, juga antar pemanggilan. Plugin berbeda boleh memakai path yang sama.
- Plugin baru nonaktif. `Unregister` mencopot hook dan endpoint-nya. `Routes()` mengembalikan
  daftar untuk admin UI (plugin, method, path lengkap, auth, aktif).

## Pencocokan

- Segmen literal diutamakan daripada parameter (`orders/export` mengalahkan `orders/:id`);
  sama kuat = urutan pendaftaran. `HEAD` dilayani route GET.
- Parameter diambil dari path ter-escape, jadi `%2F` tetap berada di dalam satu parameter
  (`orders/A%2FB` → `id = "A/B"`).
- **Plugin tidak ada, nonaktif, atau path tidak cocok → 404 yang sama persis**, supaya orang luar
  tidak bisa mengetahui plugin apa yang terpasang. Path cocok tapi method salah → 405 JSON dengan
  header `Allow` (hanya untuk plugin aktif).
- `/api/plugins`, `/api/plugins/`, dan `/api/plugins/<nama>` tanpa path → 404 JSON.

## Akses dan request

- Sesi dibaca sekali: token tidak sah/kedaluwarsa selalu 401, juga di endpoint publik. `AuthUser`:
  anonim 401. `AuthSuperuser`: anonim 401, pengguna biasa 403. Logika sama dengan route JS
  (`requireRouteAuth`).
- `Request`: `Method`, `Path` (relatif, ter-decode), `Params`, `Query`, `Header`, `Body` (mentah,
  maks. 1 MiB, lebih → 413 sebelum handler), `Auth`, `Superuser`, `DB` (pool aplikasi),
  `RemoteIP` (alamat peer koneksi, kunci pembatas laju), `Env` (`dev` atau `production`), dan `Records`
  (`plugins.RecordAccess`: `View` membaca record sebagai pemanggil dengan rule view-nya, `SetFields`
  mengubah record lewat jalur update sistem sehingga hook dan realtime berjalan). `plugins.Error` punya
  `RetryAfter` untuk header `Retry-After` pada 429/503.
  `hooks.MetaFrom(ctx)` memberi id request dan pelaku.

## Respons dan error

- `JSONResponse(status, v)`, `TextResponse(status, s)`, atau `&Response{Raw: …}` (default
  `application/octet-stream`). Status 0 = 200, atau 204 bila tanpa isi (`nil` juga 204).
- Respons JSON disaring dari kolom internal (`password_hash`, `*_token_hash`, `code_verifier`),
  sama dengan route JS. Header `Content-Length`, `Transfer-Encoding`, `Connection`, `Upgrade`
  dari plugin diabaikan.
- `*plugins.Error{Status 4xx, Message, Data}` (boleh dibungkus) sampai ke klien (data disaring).
  Error lain, status 5xx, panic, dan melewati batas waktu (`Registry.Timeout`, default 5 detik;
  handler wajib menghormati `ctx`) menjadi 500 generik `Terjadi kesalahan di plugin <nama>.`;
  detailnya hanya di log, tersamarkan lewat `hooks.RedactText`.

## Namespace dicadangkan

`/api/plugins` ditambahkan ke `hooks.ReservedPrefixes`: `routerAdd` JS di bawah prefix itu diabaikan
dan muncul sebagai konflik `reserved_route` di admin UI (prefix lain seperti `/api/plugins-lain`
tetap bebas).

## Batas saat ini

- Registri hanya di memori; status aktif dari `_plugins` diterapkan oleh `Loader`. Plugin pembayaran
  dan OTP bawaan mendaftar endpoint (lihat [Midtrans](plugin-midtrans.md), [Xendit](plugin-xendit.md), [OTP WhatsApp](plugin-otp-whatsapp.md)).
- Daftar endpoint tampil di `GET /api/admin/plugins`; belum ada log per request ke `_logs`.
- Belum ada pembatasan laju; handler publik (mis. OTP) wajib membatasi sendiri.

# Job terjadwal plugin

`Registry.RegisterJobs(name, jobs...)` mendaftarkan job cron milik plugin, dan `plugins.Scheduler`
menjalankannya setiap menit.

```go
reg.RegisterJobs("midtrans",
    plugins.Job{Name: "cek-pembayaran", Schedule: "*/5 * * * *", Run: func(ctx context.Context, j *plugins.JobContext) error {
        j.Log("memeriksa pembayaran tertunda")
        _, err := j.DB.Exec(ctx, `UPDATE _payment_transactions SET status = 'expired' WHERE status = 'pending' AND created_at < now() - interval '1 day'`)
        return err
    }},
)
// serve: go (&plugins.Scheduler{Registry: reg, Pool: pool, Logger: log}).Run(ctx)
```

## Pendaftaran

- `Name`: huruf kecil, angka, tanda hubung (`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`, maks. 60), unik per plugin.
  Nama di riwayat dan admin UI: **`plugin:<plugin>/<job>`** (`plugins.JobName`).
- `Schedule`: cron 5 kolom (menit jam tanggal bulan hari-minggu, **UTC**) atau makro `@hourly`,
  `@daily`, … Sintaks sama dengan `cronAdd` JS (`hooks.ParseCron`). Jadwal yang tidak bisa dibaca
  menolak pendaftaran (kode Go yang salah ketahuan saat start, tidak diam-diam tidak jalan).
- Semua-atau-tidak, termasuk duplikat antar pemanggilan. Plugin baru nonaktif; `Unregister`
  mencopot hook, endpoint, dan job. `Jobs()` mengembalikan daftar untuk admin UI.
- Job JS yang namanya diawali `plugin:` dicadangkan: diabaikan dan tampil sebagai konflik
  `reserved_cron`, supaya tidak bisa bentrok dengan riwayat atau kunci job plugin.

## Eksekusi

Memakai mesin yang sama dengan job JS (`hooks.Scheduler.RunExternal`), jadi perilakunya sama:

- Hanya plugin **aktif** yang dijadwalkan; nonaktif tidak meninggalkan jejak di riwayat.
- **Aman di banyak instance**: satu jadwal (job + menit) diklaim lewat baris `_cron_runs`; instance
  lain mendapat `claimed` dan tidak menjalankannya.
- **Tidak tumpang tindih**: kunci advisory per job; jadwal berikutnya saat job masih berjalan dicatat
  `skipped`, juga untuk "Jalankan sekarang".
- Handler berjalan di **satu transaksi** (`JobContext.DB`): COMMIT bila sukses, ROLLBACK bila error
  atau panic. Panggilan ke layanan luar sebaiknya idempotent karena transaksi bisa dibatalkan.
- Batas waktu `Scheduler.Timeout` (default 60 detik) sebagai deadline context; handler yang mengabaikan
  ctx dan selesai terlambat tetap dianggap gagal (ROLLBACK). Job yang durasinya mendekati jarak antar
  jadwal mendapat peringatan di riwayat.
- Error dan keluaran (`JobContext.Log`) disamarkan lewat `hooks.RedactText` sebelum masuk riwayat/log.
- Riwayat `_cron_runs` dibersihkan tiap jam (default 7 hari), sama dengan job JS; tampil di daftar
  hooks admin (`cronRuns`) dengan nama lengkapnya.
- `Scheduler.RunNow(ctx, plugin, job)` untuk "Jalankan sekarang": `ErrJobNotFound`, `ErrPluginDisabled`
  (plugin nonaktif tidak bisa dijalankan manual), hasil dicatat sebagai `manual`.
- `Scheduler` selalu dijalankan oleh `serve` (tidak bergantung pada folder `kb_hooks`).

## Anti-dobel: tiga lapis

Job tidak boleh berjalan dobel, baik antar instance, antar jadwal, maupun setelah crash:

1. **Klaim per jadwal.** Satu jadwal (nama job + menit) diklaim dengan `INSERT … ON CONFLICT DO NOTHING`
   di `_cron_runs (job, scheduled_at)`. Banyak instance yang berdetak pada menit yang sama: satu
   menjalankan, sisanya mendapat `claimed`. Restart pada menit yang sama tidak mengulang jadwal yang
   sudah diklaim. Job yang gagal tidak dicoba ulang otomatis pada menit itu (jadwal berikutnya jalan
   normal).
2. **Kunci advisory per job** (kelas `0x6b63`, `hashtext(nama job)`) yang dipegang transaksi job:
   job yang lambat tidak tumpang tindih dengan jadwal berikutnya (`skipped`), juga untuk
   "Jalankan sekarang". Kunci lepas otomatis bersama transaksi, jadi proses yang mati tidak
   meninggalkan kunci.
3. **Pembersihan baris yatim.** Proses yang mati di tengah job meninggalkan baris `running` di
   riwayat. Tiap 5 menit (`hooks.ReapEvery`) penjadwal menandai `error` baris `running` yang lebih
   tua dari `StaleAfter` (default 5 menit) **dan** tidak lagi dipegang siapa pun (kuncinya bisa
   diambil). Job yang masih berjalan memegang kunci sehingga tidak disentuh. Berlaku untuk job JS
   dan plugin. Baris yatim tidak pernah menghalangi jadwal berikutnya; ini hanya merapikan riwayat.

### Untuk kode plugin

- **`JobContext.Key()`**: kunci idempotensi satu eksekusi (`plugin:<plugin>/<job>@<menit UTC>`).
  Sama untuk semua instance dan percobaan ulang pada jadwal yang sama; unik tiap "Jalankan
  sekarang". Pakai sebagai `Idempotency-Key` ke layanan luar: transaksi job bisa di-ROLLBACK
  (error, timeout) sementara panggilan luar sudah terjadi.
- **`plugins.TryLock(ctx, db, nama)` / `plugins.Lock(ctx, db, nama)`**: kunci advisory bernama lintas
  instance (kelas `0x6b70`, terpisah dari kunci cron) untuk mencegah pekerjaan yang sama diproses
  dobel dari jalur berbeda, mis. job rekonsiliasi dan callback pembayaran untuk pesanan yang sama:

  ```go
  ok, err := plugins.TryLock(ctx, j.DB, "midtrans:order:"+orderID)
  if err != nil || !ok {
      return err // sedang diproses jalur lain; lewati
  }
  ```

  Kunci dipegang sampai transaksi selesai (tidak ada `Unlock`), jadi hanya sah pada `ev.DB`
  (`before*`), `JobContext.DB`, atau di dalam `plugins.Scope`. Pada pool (`after*`) mengembalikan
  `ErrLockNeedsTransaction`, karena kunci langsung lepas di akhir perintah. Pakai `TryLock` pada hook
  `before*` (menunggu menahan transaksi request); `Lock` menunggu sampai kunci lepas atau `ctx`
  habis. Awali nama kunci dengan nama plugin.
- Efek di luar database tidak ikut ROLLBACK dan klaim jadwal tidak melindungi dari job yang
  di-ROLLBACK lalu dijalankan lagi secara manual: buat efek luar idempotent.

## API admin: daftar dan toggle

Khusus superuser (di bawah `/api/admin/`; tanpa sesi 401, pengguna biasa 401/403).

`GET /api/admin/plugins` → `{ "items": [...] }` terurut nama. Satu item menggabungkan baris
`_plugins` dengan kode yang terdaftar di binary ini:

| Field | Isi |
| --- | --- |
| `name`, `version`, `installedAt`, `updatedAt` | Dari `_plugins` (`version` kosong dan waktu `null` bila belum ada barisnya). |
| `title`, `description`, `author`, `official` | Dari `Registry.Describe(name, plugins.Meta{…})`; `title` jatuh ke `name` bila belum dideskripsikan. |
| `installed` / `loaded` | Ada baris di `_plugins` / kodenya terdaftar di binary ini. |
| `enabled` / `active` | Status tersimpan di database / status di instance ini. Berbeda sesaat bila instance lain yang mengubahnya. |
| `config` | `{ "nama_pengaturan": true\|false }` = terisi atau belum. **Nilainya tidak pernah dikirim.** Teks kosong/spasi dan `null` = belum terisi; `false` dan `0` = terisi. |
| `settings` | Skema pengaturan plugin dan statusnya (`key`, `label`, `type`, `required`, `secret`, `envName`, `setInEnv`, `setInDb`, `value` hanya untuk non-rahasia di database); array kosong bila plugin tak punya skema. Rahasia tidak pernah dikirim, dari env maupun database. |
| `routes`, `hooks`, `jobs` | Kontribusi plugin (method/path/auth, event/collection/order, nama/jadwal), termasuk milik plugin nonaktif; selalu array. |

`PATCH /api/admin/plugins/{name}` dengan `{ "enabled": true | false }` (hanya field itu; yang lain 400).
Respons = item di atas + `changed` (status tersimpan berubah) + `impact` (`routes`, `hooks`, `jobs`
yang mulai atau berhenti berlaku di instance ini; 0 bila tak ada perubahan).

`PATCH /api/admin/plugins/{name}/config` mengubah pengaturan non-rahasia; rahasia hanya dari env
(400 `secret_must_be_env`). Rinciannya di [plugin-authoring.md](plugin-authoring.md) ("Skema pengaturan").

- Tidak ada baris di `_plugins` → 404 `plugin_not_found` (kode terdaftar belum berarti terpasang).
- Mengaktifkan plugin yang kodenya tidak ada di binary → 409 `plugin_not_loaded`. Menonaktifkannya boleh.
- Baris `_plugins` dikunci (`FOR UPDATE`) sejak dibaca sampai COMMIT dan registri di memori diubah
  selagi kunci dipegang, jadi permintaan bersamaan berurutan di keduanya. Bila COMMIT gagal registri dikembalikan.
- Mengulang permintaan yang sama tidak mengubah `updated_at`, tetapi menyamakan registri instance
  ini bila tertinggal dari database.
- Perubahan hanya berlaku di instance yang menerimanya; instance lain memakai status database
  setelah `Loader` memeriksa database (≤ 15 detik; lihat bagian memuat plugin).

## Memuat plugin dan menyelaraskan dengan `_plugins`

Plugin adalah kode Go yang dikompilasi ke binary (bukan berkas yang dimuat saat berjalan). Satu plugin
mengimplementasikan `plugins.Plugin`:

```go
type Plugin interface {
    Manifest() plugins.Manifest        // Name, Version (semver), Meta{Title, Description, Author, Official}
    Register(r *plugins.Registry) error // Register / RegisterRoutes / RegisterJobs
}
```

Plugin bawaan didaftarkan di `builtinPlugins()` (`internal/cli/plugins.go`) dan dimuat saat `serve`
dimulai lewat `Registry.Load`:

- Manifest diperiksa (nama = format `_plugins.name`, versi semver, judul wajib), lalu `Register` dipanggil.
  **Semua-atau-tidak**: bila ada yang gagal, termasuk panic di `Register`, tidak ada hook, endpoint,
  atau job yang tersisa. Nama yang sudah dimuat ditolak tanpa menyentuh plugin yang ada (nama dipesan
  secara atomik, jadi `Load` bersamaan untuk nama yang sama hanya satu yang berhasil).
- Plugin yang gagal dimuat dicatat di log dan dilewati; plugin lain tetap jalan dan server tetap start.

`plugins.Loader` menyelaraskan registri di memori dengan tabel `_plugins`:

| Keadaan | Perlakuan |
| --- | --- |
| Plugin dimuat, belum ada baris | Baris dibuat **nonaktif** (`INSERT … ON CONFLICT DO NOTHING`, aman bila beberapa instance start bersamaan). |
| Baris ada | Status aktif dari database diterapkan ke registri instance ini. `config` tidak disentuh. |
| Versi kode lebih baru dari versi tercatat | Versi dinaikkan (`updated_at` ikut). Versi kode yang lebih lama (instance lama saat rolling deploy) **tidak** menurunkannya. Perbandingan: inti `major.minor.patch` sebagai angka, rilis lebih baru dari prerelease, build `+…` diabaikan. |
| Baris tanpa kode di binary ini | Dibiarkan apa adanya dan dicatat sebagai peringatan; di admin tampil `loaded:false` dan bisa dinonaktifkan. |
| Plugin didaftarkan langsung lewat `Register*` tanpa `Load` | Tidak dikelola Loader (tanpa versi): tidak dipasang di `_plugins`. |

- Satu putaran `Sync` = satu transaksi dengan baris dikunci (`FOR UPDATE`), jadi tidak bisa menimpa
  `PATCH /api/admin/plugins/{name}` yang sedang berjalan; registri baru diubah setelah COMMIT.
- Saat start, `serve` menjalankan `Sync` sekali (batas 10 detik) sebelum melayani request, lalu
  `Loader.Run` memeriksa database tiap 15 detik supaya perubahan dari instance lain berlaku di sini
  (pengaktifan/penonaktifan lewat instance mana pun mencapai semua instance dalam ≤ 15 detik).
- Bila database tidak terjangkau saat start, server tetap jalan dan plugin tetap **nonaktif** (default
  aman) sampai putaran berikutnya berhasil. Gagal di tengah jalan tidak mengubah status di memori.

## Batas saat ini

- Plugin bawaan: Midtrans, Xendit, dan OTP WhatsApp (`builtinPlugins()`). Belum ada endpoint admin untuk
  "Jalankan sekarang" job plugin (endpoint `POST /api/admin/hooks/cron/{name}/run` hanya untuk job JS).
- Jadwal selalu UTC dan resolusi satu menit; job yang terlewat saat semua instance mati tidak dikejar.
