# kancilbase

SDK JavaScript/TypeScript untuk [KancilBase](https://github.com/Ramdhannp/kancilbase) (Go + PostgreSQL BaaS). Berjalan di peramban dan Node 18+, tanpa dependensi runtime.

> Status: pra-rilis (`0.5.0-alpha.0`). Auth, records, realtime, berkas, dan error baku sudah ada, diuji terhadap server `kancil` sungguhan (Plan 3 Fase E).

```ts
import { KancilBase, LocalStorageAuthStore } from "kancilbase";

// Peramban: sesi bertahan di localStorage. Node: biarkan bawaan (memori).
const pb = new KancilBase("https://api.contoh.id", { authStore: new LocalStorageAuthStore() });

await pb.collection("users").authWithPassword("ani@contoh.id", "rahasia-panjang");
pb.authStore.get()?.record; // akun yang login
pb.authStore.onChange((session) => console.log(session ? "masuk" : "keluar"));

await pb.collection("users").logout();
```

## Auth

| Method (`pb.collection(nama)`) | Endpoint |
|---|---|
| `authWithPassword(email, password)` | `POST …/auth-with-password` |
| `authRefresh()` | `POST …/auth-refresh` (token berotasi) |
| `logout({ all? })` | `POST …/auth-logout` |
| `listAuthMethods()` | `GET …/auth-methods` |
| `oauth2Url(provider)`, `authWithOAuth2(provider)`, `authWithOAuth2Popup(provider)`, `completeOAuth2()`, `authWithOAuth2Code(code)` | `GET …/auth-with-oauth2/{provider}`, `POST …/auth-with-oauth2-code` |
| `requestVerification(email)`, `confirmVerification(token)` | `POST …/request-verification`, `…/confirm-verification` |
| `requestPasswordReset(email)`, `confirmPasswordReset(token, password, passwordConfirm)` | `POST …/request-password-reset`, `…/confirm-password-reset` |

**Refresh otomatis.** Sebelum permintaan berotorisasi, token yang kedaluwarsa dalam ≤ 30 detik (`refreshSkew`) ditukar dulu; bila server tetap menjawab 401, SDK me-refresh sekali lalu mengulang permintaan. Banyak permintaan serentak berbagi satu refresh (refresh token berotasi dan tidak boleh dipakai dua kali); antartab dikunci lewat Web Locks. Sesi yang ditolak server (401/400) dihapus dari `authStore`; galat sementara (jaringan, 429, 5xx) mempertahankannya.

**OAuth2.** `redirect` adalah path di **server KancilBase** (server menolak URL penuh), tempat provider mengembalikan pengguna dengan `?oauth_code=…` atau `?error=…`. Paling mudah bila aplikasi dan API satu origin (reverse proxy). Setelah kembali panggil `await pb.collection("users").completeOAuth2()`: ia menukar kode, menyimpan sesi, dan membersihkan URL; `?error=` melempar `KancilError` (`reason` = kode galat server).

## Records

```ts
interface Post { title: string; owner: string; views?: number }
const posts = pb.collection<Post>("posts");

const page = await posts.getList(1, 20, {
  filter: pb.filter("title ~ {:q} && owner = {:id}", { q: userInput, id: me.id }), // nilai di-escape
  sort: "-created_at",
  expand: ["owner"],
  fields: ["id", "title"],
});
page.items; page.totalItems; // skipTotal: true → total = -1

const all = await posts.getFullList({ filter: "views > 10", batch: 200 });
const one = await posts.getOne("RECORD_ID", { expand: "owner" });
const first = await posts.getFirstListItem(pb.filter("slug = {:s}", { s: "halo" })); // tak ada → KancilError 404
const made = await posts.create({ title: "Halo" });
await posts.update(made.id, { views: 1 });
await posts.delete(made.id);
```

**Jangan menggabung input pengguna ke filter dengan string biasa.** `pb.filter()` mengganti `{:nama}` dengan literal yang di-escape sesuai grammar server (`'…'`, `\` dan `\'`); nilai bisa string, angka, boolean, `null`, atau `Date`, tipe lain ditolak (`TypeError`). Penggantian satu lintasan, jadi nilai yang berisi `{:lain}` tetap literal. Jangan taruh placeholder di dalam tanda kutip.

Galat: `400` memuat `fieldErrors` / `fieldDetails` (mis. `data.filter = { code: "invalid_filter", message, pos }`), `401/403/404` tersedia sebagai `isUnauthorized/isForbidden/isNotFound`.

## Realtime

```ts
const off = pb.collection("posts").subscribe("*", (e) => {
  console.log(e.action, e.record.id, e.replay ? "(dikirim ulang)" : "");
}, {
  onReset: () => reloadPosts(),            // event lama sudah dibersihkan server: muat ulang datamu
  onError: (err) => console.error(err),    // 401/403/404/400 atau sesi dicabut: tidak disambung ulang otomatis
});
pb.collection("posts").subscribe("RECORD_ID", (e) => { /* satu record */ });
pb.realtime.subscribe("comments", (e) => { /* topik mentah: "collection" atau "collection/<id>" */ });

pb.realtime.onStatus((status) => console.log(status)); // idle | connecting | connected | reconnecting | error
off(); // berhenti; langganan terakhir dilepas = koneksi ditutup
```

Satu koneksi SSE (`GET /api/realtime?topics=…`) melayani semua topik; beberapa `subscribe` dalam satu tick berbagi satu koneksi, dan koneksi dibuka ulang saat daftar topik berubah.

- **Transport.** Peramban memakai `EventSource` (token dan `lastEventId` lewat query); Node, Deno, Bun memakai fetch stream (header `Authorization` dan `Last-Event-ID`, tanpa dependensi). Atur dengan `new KancilBase(url, { realtime: { transport: "fetch" | "eventsource", EventSource } })`.
- **Sambung ulang.** Backoff eksponensial dengan jitter (dasar = `retry:` dari server, maksimum 30 dtk, `Retry-After` dihormati) dan `Last-Event-ID` otomatis, jadi event yang terlewat dikirim ulang (`e.replay === true`). Langganan yang baru dibuat tidak menerima event lama dari replay. Server mengakhiri stream saat access token habis (`token_expired`): SDK me-refresh token lalu menyambung lagi dari id terakhir. Login/logout/ganti akun juga menyambung ulang (hak akses berubah).
- **`reset` → muat ulang data.** Bila server tak bisa memutar ulang semua event yang terlewat (sudah dibersihkan dari outbox), `onReset` dipanggil: muat ulang datamu dengan REST. SDK lalu **melupakan id replay**, jadi sambung ulang berikutnya tidak memutar ulang dari id lama dan tidak memicu `reset` berulang. Aplikasi yang tidak boleh melewatkan satu event pun sebaiknya memuat ulang datanya setelah tiap sambung ulang (lihat `site/id/reference/realtime-sse.md`).
- **Sesi hilang (refresh gagal, dicabut, kedaluwarsa).** Bila refresh ditolak server (401/400), `authStore` **dikosongkan** dan, karena identitas berubah, langganan **berlanjut sebagai anonim**: hanya event yang lolos rule `view` untuk pengguna anonim yang diterima, event privat tidak lagi. Bila rule collection menolak anonim, `onError` dipanggil (401/403) dan koneksi berhenti sampai ada login baru atau langganan baru. Stream yang diakhiri server dengan `session_revoked` memanggil `onError` (`reason: "session_revoked"`) dan tidak menyambung ulang; begitu `authStore` dikosongkan (mis. permintaan REST berikutnya gagal refresh) atau pengguna login lagi, perilaku di atas berlaku. Galat jaringan/5xx saat refresh **tidak** mengosongkan sesi. Pasang `authStore.onChange` bila aplikasi perlu mengarahkan pengguna ke halaman login.
- **Galat fatal** (400 `realtime_topic_limit`, 401, 403 `realtime_hidden_rule`, 404, sesi dicabut) tidak disambung ulang: `onError` dipanggil dan status menjadi `error` sampai ada langganan baru, login/logout, atau `pb.realtime.reconnect()`. 429 dan 5xx dicoba lagi.
- Record yang dihapus: setelah event `delete`, langganan record itu dilepas (sama seperti server).

## Berkas

```ts
// 1) unggah (status `pending`), 2) pasang id-nya ke field `file` record
const info = await pb.files.upload("posts", "cover", fileInput.files[0], { onProgress: ({ loaded, total }) => bar(loaded / total!) });
const post = await pb.collection("posts").create({ title: "Halo", cover: info.id });

// field maxFiles > 1: array id, urutan = urutan tersimpan
const fotos = await pb.files.uploadMany("posts", "fotos", fileList);
await pb.collection("posts").update(post.id, { fotos: fotos.map((f) => f.id) });

const src = await pb.files.getUrl(info.id);   // URL bertanda tangan berumur pendek (publik: URL polos); di-cache sampai mendekati kedaluwarsa
await pb.files.delete(info.id);               // berkas terpasang: field record dikosongkan / berkas keluar dari daftar
```

`upload()` menerima `File`/`Blob`, `Buffer`/`Uint8Array`/`ArrayBuffer`, string, `ReadableStream`, atau stream Node (`fs.createReadStream(...)`, apa pun yang `AsyncIterable`). Di Node, stream dikirim sebagai multipart yang disusun SDK (tidak dimuat utuh di memori); beri `size` bila ukurannya diketahui supaya server bisa menolak berkas terlalu besar sebelum membaca body. Di peramban, `onProgress` memakai `XMLHttpRequest` (fetch belum punya progres unggah) dan stream dikumpulkan jadi `Blob` dulu.

Galat unggah berupa `FileUploadError` (turunan `KancilError`) dengan `kind`: `too_large` (413; `maxBytes`, `limit`), `mime_not_allowed` (415; `detected`, `allowed`), `rate_limited` / `pending_quota` (429; `retryAfter`), `empty`, `interrupted`, `storage_unavailable`:

```ts
try { await pb.files.upload("posts", "cover", file); }
catch (e) { if (isFileUploadError(e) && e.kind === "too_large") alert(`Maksimal ${e.maxBytes! / 1048576} MB`); else throw e; }
```

## Error

Semua kegagalan melempar `KancilError { status, code, message, data }` (bentuk sama dengan badan error server). `status: 0` berarti tidak ada respons (jaringan, dibatalkan, timeout).
`fieldErrors` memetakan `data.<field>.message`; `requestId` berasal dari header `X-Request-Id`; `retryAfter` dari `Retry-After`.

## Pengembangan

```bash
cd sdk/js
npm ci
npm run typecheck && npm run lint && npm test          # tes unit (server tiruan), tanpa jaringan
npm run build && npm run check:size && npm run check:pack && npm run smoke
```

**Tes integrasi** menjalankan binary `kancil` sungguhan dengan Postgres kosong (CORS aktif) lalu menguji paket hasil build (`dist/`): auth + refresh berotasi, CRUD + pembangun filter, realtime (replay setelah koneksi diputus), unggah berkas dari Node, dan header CORS.

```bash
go build -o /tmp/kancil ./cmd/kancil            # dari root repo
createdb kancil_sdk                             # database KOSONG: tes mengisinya
cd sdk/js && npm run build
KANCIL_BIN=/tmp/kancil KANCIL_TEST_DATABASE_URL='postgres://postgres:kancil@localhost:5432/kancil_sdk?sslmode=disable' npm run test:integration
```

Setiap run butuh database kosong (tes membuat superuser pertama). Di CI (`.github/workflows/sdk.yml`) variabel yang hilang membuat tes gagal, bukan dilewati.

## Rilis

Workflow `sdk-publish.yml`: di PR yang menyentuh `sdk/` ia menjalankan verifikasi penuh + `npm publish --dry-run` (tidak pernah memublikasikan). Saat tag `sdk-v<versi>` atau `v<versi>` didorong dan `<versi>` sama dengan `sdk/js/package.json`, ia menjalankan `npm publish --provenance` memakai secret repo `NPM_TOKEN` (ditambahkan maintainer; tanpa secret, job gagal dengan pesan yang jelas). Versi prarilis (`-alpha`, `-rc`) terbit di dist-tag `next`. Tag `v*` yang tidak sama dengan versi SDK hanya memberi peringatan; `sdk-v*` yang tidak sama menggagalkan workflow.
