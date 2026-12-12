# kancilbase

SDK JavaScript/TypeScript untuk [KancilBase](https://github.com/Ramdhannp/kancilbase) (Go + PostgreSQL BaaS). Berjalan di peramban dan Node 18+, tanpa dependensi runtime.

> Status: pra-rilis. Transport, error baku, auth, dan records sudah ada; realtime dan berkas menyusul (Plan 3 Fase E).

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

## Error

Semua kegagalan melempar `KancilError { status, code, message, data }` (bentuk sama dengan badan error server). `status: 0` berarti tidak ada respons (jaringan, dibatalkan, timeout).
`fieldErrors` memetakan `data.<field>.message`; `requestId` berasal dari header `X-Request-Id`; `retryAfter` dari `Retry-After`.

## Pengembangan

```bash
npm ci
npm run typecheck && npm run lint && npm test
npm run build && npm run check:size && npm run check:pack
```
