# JS hooks

JS hooks adalah file JavaScript atau TypeScript di folder `kb_hooks/` yang menambahkan logika
server tanpa mengompilasi ulang KancilBase. Ada tiga hal yang bisa didaftarkan:

| Fungsi | Untuk |
| --- | --- |
| `onRecordBeforeCreate/Update/Delete`, `onRecordAfterCreate/Update/Delete` | Menjalankan kode di sekitar operasi record |
| `routerAdd(method, path, handler, ...middleware)` | Endpoint HTTP kustom |
| `cronAdd(name, schedule, handler)` | Job terjadwal |

Folder dibaca dari `--hooks-dir` / `KANCIL_HOOKS_DIR` (bawaan `./kb_hooks`) dan **harus sudah ada**
saat server start; bila tidak, hooks tidak aktif. Semua file `.js` dan `.ts` di dalamnya
(rekursif, urut path) dimuat. TypeScript ditranspilasi oleh esbuild yang tertanam di binary
(build minimal tanpa esbuild hanya menerima `.js`). File yang gagal dimuat tidak menghentikan file
lain; kesalahannya (beserta nomor baris) muncul di admin UI **Hooks**.

Di mode `dev`, perubahan file dimuat ulang otomatis. Di `production`, muat ulang dengan me-restart
server atau `POST /api/admin/hooks/reload` (superuser).

::: warning Ini bukan Node.js
Hooks berjalan di interpreter JavaScript tertanam ([goja](https://github.com/dop251/goja)), bukan
Node. Tidak ada `require`/`import` modul, `fetch`, atau akses berkas. Yang tersedia hanyalah fungsi
global di bawah. Setiap eksekusi dibatasi **5 detik** (hook dan endpoint) atau **60 detik** (cron);
lewat dari itu dibatalkan.
:::

## Hook record

```js
// kb_hooks/posts.js
onRecordBeforeCreate("posts", (e) => {
  const title = String(e.record.get("title") || "").trim();
  if (title.toLowerCase().includes("spam")) {
    throw new BadRequestError("Judul ditolak.", { title: { message: "Kata terlarang." } });
  }
  e.record.set("title", title);
  if (!e.record.get("status")) e.record.set("status", "draft");
  e.next();                     // WAJIB di hook before: tanpa ini operasi dibatalkan
});

onRecordAfterCreate("posts", (e) => {
  $app.logger().info("post baru", e.record.get("title"));
});
```

Argumen koleksi: `onRecordBeforeCreate("posts", fn)`, beberapa koleksi
`onRecordBeforeCreate(fn, "posts", "comments")`, atau tanpa nama (`onRecordBeforeCreate(fn)`) untuk
semua collection.

Objek `e`:

| Anggota | Isi |
| --- | --- |
| `e.record` | `get(nama)`, `set(nama, nilai)`, `has(nama)`, `toJSON()`, `id`. Pada `before` create/update: data yang akan disimpan (boleh diubah). Pada `before` delete dan semua `after`: record lengkap. |
| `e.original` | Baris sebelum operasi (update/delete), atau `null` |
| `e.auth` | Record pengguna yang login (objek seperti `e.record`), atau `null` (anonim/superuser) |
| `e.system` | `true` bila perubahan dibuat server sendiri (mis. konfirmasi verifikasi email); jangan mengandalkan `e.auth` pada kasus ini |
| `e.collection` | `{ name, type }` |
| `e.action` | `"create"`, `"update"`, atau `"delete"` |
| `e.next()` | Melanjutkan ke hook berikutnya dan, di ujung rantai, ke operasi sebenarnya (hanya hook `before`) |

### Before vs after

| | `before*` | `after*` |
| --- | --- | --- |
| Kapan | Di dalam transaksi operasi | Setelah `COMMIT` |
| Mengubah data | Ya: ubah `e.record`, hasilnya yang disimpan (divalidasi ulang sebagai kode server tepercaya) | Tidak berpengaruh pada respons |
| Gagal / `throw` | Operasi dibatalkan (`ROLLBACK`), klien menerima error | Hanya dicatat di log; respons tetap sukses |
| `e.next()` | Wajib dipanggil, jika tidak operasi dibatalkan (500) | Tidak dipakai |
| `$app.db()` | Memakai transaksi yang sama (ikut `ROLLBACK`) | Memakai pool (sudah di luar transaksi) |
| Cocok untuk | Validasi, nilai bawaan, normalisasi, menolak operasi | Notifikasi, sinkronisasi ke sistem lain, audit |

Urutan untuk satu request `create`: validasi bentuk data → hook `before` → `INSERT` → **rule
`create`** dinilai terhadap baris baru → `COMMIT` → hook `after`. Untuk `update` dan `delete`:
rule dinilai dulu; hook `before` hanya berjalan bila baris lolos rule.

Error dengan status HTTP: `throw new BadRequestError(pesan, data)` (400), `UnauthorizedError` (401),
`ForbiddenError` (403), `NotFoundError` (404), atau `ApiError(status, pesan, data)`. `data` dikirim
ke klien (mis. `{ title: { message: "…" } }` memunculkan error di field itu). Exception lain
menjadi `500` generik; detailnya hanya di log server.

### Hook vs rule

| | Rule | Hook |
| --- | --- | --- |
| Menjawab | "Boleh atau tidak?" | "Apa yang terjadi di sekitar operasi ini?" |
| Bentuk | Ekspresi deklaratif, dikompilasi ke SQL | Kode JavaScript |
| Efek ke query | Memfilter `list`/`view`, tanpa kode | Tidak memfilter |
| Biaya | Dihitung database dalam query yang sama | Satu VM per eksekusi |
| Pakai untuk | Hak akses (`owner = @request.auth.id`) | Validasi kompleks, nilai turunan, efek samping |

Sebisa mungkin **pakai rule untuk akses** dan hook untuk logika data. Hook `before` bisa menolak
operasi, tetapi jangan menjadikannya satu-satunya penjaga akses.

## `$app.db()`

```js
const rows = $app.db().query("SELECT count(*)::int AS n FROM posts WHERE owner = $1", e.auth.id);
const changed = $app.db().exec("UPDATE counters SET n = n + 1 WHERE name = $1", "posts");
```

`query` mengembalikan array baris (objek), `exec` jumlah baris yang berubah. Selalu pakai
placeholder `$1`, `$2`, …, jangan menggabung string. Tiap perintah berjalan dalam `SAVEPOINT`:
error SQL yang kamu tangkap dengan `try/catch` hanya membatalkan perintah itu; yang tidak
ditangkap membatalkan seluruh operasi. `$app.db()` hanya bisa dipanggil **di dalam handler**,
bukan saat file dimuat.

Menghapus atau mengubah record lewat SQL langsung **tidak** melewati jalur record: tidak ada rule,
hook, atau event realtime. Pakai untuk tabel milikmu sendiri.

## Endpoint kustom

```js
routerAdd("GET", "/hello/:name", (e) => {
  return { halo: e.pathParam("name"), oleh: e.auth ? e.auth.get("email") : null };
}, $apis.requireAuth());
```

```bash
curl -s localhost:8090/hello/budi                                  # 401 {"code":401,"message":"Endpoint ini butuh login.","data":{}}
curl -s localhost:8090/hello/budi -H "Authorization: Bearer $USER_TOKEN"
# {"halo":"budi","oleh":"ani@contoh.id"}
```

- Method: `GET`, `POST`, `PUT`, `PATCH`, `DELETE`. Parameter path ditulis `:id` atau `{id}`.
- Middleware: `$apis.requireAuth()` (harus login) atau `$apis.requireSuperuser()`. Tanpa middleware
  endpoint terbuka untuk anonim.
- Prefix yang **dicadangkan** dan tidak bisa ditimpa: `/api/collections`, `/api/admin`,
  `/api/realtime`, `/api/files`, `/api/health`, `/api/metrics`, `/api/plugins`, `/_/`. Dua file yang
  mendaftarkan method + path yang sama: yang dimuat lebih dulu menang, sisanya dilaporkan sebagai
  konflik di admin UI.
- `e` berisi `request.method/path/query/header(nama)/body()/text()`, `params`, `pathParam(nama)`,
  `auth`, `isSuperuser`, serta pengirim respons `e.json(status, data)`, `e.string(status, teks)`,
  `e.noContent([status])`, `e.setHeader(nama, nilai)`. Mengembalikan nilai dari handler sama dengan
  `e.json(200, nilai)`; tanpa nilai, `204`. `e.request.body()` memberi `400` bila body bukan JSON.
- Handler berjalan dalam **satu transaksi**: `COMMIT` bila sukses, `ROLLBACK` bila melempar error.

## Job terjadwal

```js
cronAdd("hitung-post", "* * * * *", (e) => {
  const rows = $app.db().query("SELECT count(*)::int AS n FROM posts");
  console.log("jumlah post:", rows[0].n, "pada", e.scheduledAt);
});
```

Jadwal berformat cron 5 kolom (menit jam tanggal bulan hari-minggu) dalam **UTC**: `*`, angka,
daftar (`1,15`), rentang (`8-17`), langkah (`*/15`), dan makro `@hourly`, `@daily`, `@weekly`,
`@monthly`, `@yearly`. `e` berisi `name` dan `scheduledAt` (ISO, UTC). Handler berjalan dalam
transaksi (maksimal 60 detik), jadi `$app.db()` di-`COMMIT` bila sukses dan di-`ROLLBACK` bila
gagal. Di beberapa instance, satu jadwal dieksekusi **sekali** (diklaim di tabel `_cron_runs`), dan
job yang lambat tidak tumpang tindih. Riwayat eksekusi ada di admin UI **Hooks**, tempat kamu juga
bisa menjalankan job sekarang. Nama job berawalan `plugin:` dicadangkan untuk plugin.

## Log dan debugging

`console.log/info/warn/error/debug` dan `$app.logger().info(…)` menulis ke log server (dengan nama
file hook) dan ke log eksekusi per hook: waktu, durasi, status (`ok`, `error`, `timeout`), pesan,
stack, dan apakah transaksinya di-rollback. Lihat di admin UI **Hooks** atau
`GET /api/admin/hooks/logs`.
