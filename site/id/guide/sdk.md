# JS SDK

`kancilbase` adalah SDK JavaScript/TypeScript untuk KancilBase: auth, records, realtime, dan
berkas, tanpa dependensi runtime. Berjalan di peramban dan Node 18+ (juga Deno dan Bun untuk
realtime streaming). Ukuran bundle sekitar 8,8 KB gzip.

::: warning Status pra-rilis
Versi saat ini `0.5.0-alpha.0` dan **belum dipublikasikan ke npm**; paket terbit saat rilis
`v0.5.0` (membutuhkan `NPM_TOKEN` dari maintainer). Sampai itu, bangun dari sumber:

```bash
cd sdk/js && npm ci && npm run build      # hasil di sdk/js/dist
```

Setelah rilis: `npm install kancilbase`.
:::

```ts
import { KancilBase, LocalStorageAuthStore } from "kancilbase";

// Peramban: sesi bertahan di localStorage. Node: biarkan bawaan (memori).
const pb = new KancilBase("https://api.contoh.id", { authStore: new LocalStorageAuthStore() });

await pb.collection("users").authWithPassword("ani@contoh.id", "rahasia-panjang-1");
pb.authStore.get()?.record;                 // akun yang login
pb.authStore.onChange((session) => console.log(session ? "masuk" : "keluar"));

await pb.collection("users").logout();
```

Opsi konstruktor (`new KancilBase(url, opsi)`): `authStore`, `fetch`, `headers`, `timeout` (ms),
`realtime` (`transport`, `EventSource`), dan `refreshSkew` (detik, bawaan 30).

::: tip Aplikasi web di origin lain
Peramban hanya boleh memanggil API di origin lain bila server mengirim header CORS. Atur
`KANCIL_CORS_ORIGINS` (mis. `https://app.contoh.id`); admin UI dan `/api/admin/*` tidak pernah ikut
CORS. Alternatifnya, layani aplikasi dan API dari satu origin lewat reverse proxy.
:::

::: warning Penyimpanan token
`LocalStorageAuthStore` menyimpan refresh token di `localStorage`, yang bisa dibaca skrip yang
berhasil disuntikkan (XSS). Pakai hanya bila perlu, dan perketat Content Security Policy-mu. Lihat
[Catatan keamanan Auth](/id/guide/auth#catatan-keamanan).
:::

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

**Refresh otomatis.** Sebelum permintaan berotorisasi, token yang kedaluwarsa dalam ≤ 30 detik
(`refreshSkew`) ditukar dulu; bila server tetap menjawab 401, SDK me-refresh sekali lalu mengulang
permintaan. Banyak permintaan serentak berbagi satu refresh (refresh token berotasi dan tidak boleh
dipakai dua kali); antartab dikunci lewat Web Locks. Sesi yang ditolak server (401/400) dihapus dari
`authStore`; galat sementara (jaringan, 429, 5xx) mempertahankannya.

**OAuth2.** `redirect` adalah path di **server KancilBase** (server menolak URL penuh), tempat
provider mengembalikan pengguna dengan `?oauth_code=…` atau `?error=…`. Paling mudah bila aplikasi
dan API satu origin (reverse proxy). Setelah kembali panggil
`await pb.collection("users").completeOAuth2()`: ia menukar kode, menyimpan sesi, dan membersihkan
URL; `?error=` melempar `KancilError` (`reason` = kode galat server). Untuk lintas origin, pakai
`oauth2Url()` + `authWithOAuth2Code()`.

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

**Jangan menggabung input pengguna ke filter dengan string biasa.** `pb.filter()` mengganti
`{:nama}` dengan literal yang di-escape sesuai grammar server; nilai bisa string, angka, boolean,
`null`, atau `Date`, tipe lain ditolak (`TypeError`). Penggantian satu lintasan, jadi nilai yang
berisi `{:lain}` tetap literal. Jangan taruh placeholder di dalam tanda kutip.

Galat `400` memuat `fieldErrors` / `fieldDetails` (mis. `data.filter = { code: "invalid_filter", message, pos }`);
`401/403/404` tersedia sebagai `isUnauthorized/isForbidden/isNotFound`.

### Mengganti password atau email

Di collection auth, pengguna yang sudah login dan mengganti `password`, atau mengganti `email` ke
alamat yang berbeda, wajib mengirim `oldPassword`, yaitu password akun saat ini. Ini **tidak
kompatibel** untuk kode yang mengganti keduanya tanpa itu. Field lain tidak pernah membutuhkannya,
dan superuser tidak butuh.

```ts
const users = pb.collection("users");
try {
  await users.update(me.id, { oldPassword: current, password: next, passwordConfirm: next });
} catch (e) {
  if (isKancilError(e) && e.fieldErrors.oldPassword) showError(e.fieldErrors.oldPassword); // kosong atau salah
  else if (isKancilError(e) && e.isRateLimited) wait(e.retryAfter); // terlalu banyak percobaan salah: 429
  else throw e;
}
```

Tipenya `AuthCredentialUpdate` (`oldPassword`, `password`, `passwordConfirm`, `email`). Sesi lain akun itu
dicabut; sesi yang melakukan perubahan tetap masuk. Lihat
[Mengganti password atau email](/id/guide/auth#mengganti-password-atau-email).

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

Satu koneksi SSE melayani semua topik; beberapa `subscribe` dalam satu tick berbagi satu koneksi.
Peramban memakai `EventSource`; Node, Deno, dan Bun memakai fetch stream. Sambung ulang memakai
backoff eksponensial dengan jitter dan `Last-Event-ID` otomatis; `onReset` dipanggil bila server
tak bisa memutar ulang semua event (setelah itu SDK melupakan id replay, jadi muat ulang datamu).
Bila refresh token gagal, langganan **berlanjut sebagai anonim** dan hanya menerima event yang lolos
rule anonim; pasang `authStore.onChange` untuk mengarahkan pengguna ke halaman login. Galat fatal
(400 `realtime_topic_limit`, 401, 403 `realtime_hidden_rule`, 404, sesi dicabut) tidak disambung
ulang dan memanggil `onError`. Rinciannya: [Realtime](/id/guide/realtime).

## Berkas

```ts
// 1) unggah (status `pending`), 2) pasang id-nya ke field `file` record
const info = await pb.files.upload("posts", "cover", fileInput.files[0], { onProgress: ({ loaded, total }) => bar(loaded / total!) });
const post = await pb.collection("posts").create({ title: "Halo", cover: info.id });

// field maxFiles > 1: array id, urutan = urutan tersimpan
const fotos = await pb.files.uploadMany("posts", "fotos", fileList);
await pb.collection("posts").update(post.id, { fotos: fotos.map((f) => f.id) });

const src = await pb.files.getUrl(info.id);   // URL bertanda tangan berumur pendek (publik: URL polos); di-cache sampai mendekati kedaluwarsa
await pb.files.delete(info.id);
```

`upload()` menerima `File`/`Blob`, `Buffer`/`Uint8Array`/`ArrayBuffer`, string, `ReadableStream`,
atau stream Node. Di Node, stream dikirim sebagai multipart tanpa dimuat utuh di memori (beri
`size` bila diketahui). Di peramban, `onProgress` memakai `XMLHttpRequest` dan stream dikumpulkan
jadi `Blob` dulu. Galat unggah berupa `FileUploadError` dengan `kind`: `too_large` (413),
`mime_not_allowed` (415), `rate_limited` / `pending_quota` (429), `empty`, `interrupted`,
`storage_unavailable`:

```ts
try { await pb.files.upload("posts", "cover", file); }
catch (e) { if (isFileUploadError(e) && e.kind === "too_large") alert(`Maksimal ${e.maxBytes! / 1048576} MB`); else throw e; }
```

## Error

Semua kegagalan melempar `KancilError { status, code, message, data }` (bentuk sama dengan badan
error server). `status: 0` berarti tidak ada respons (jaringan, dibatalkan, timeout). `fieldErrors`
memetakan `data.<field>.message`; `requestId` berasal dari header `X-Request-Id`; `retryAfter` dari
`Retry-After`. Teks `message` dari server saat ini berbahasa Indonesia; andalkan `status`, `code`,
dan `data`.

README paket (`sdk/js/README.md`) memuat panduan pengembangan, tes integrasi, dan alur rilis SDK.
