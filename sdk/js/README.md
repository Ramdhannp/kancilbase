# kancilbase

SDK JavaScript/TypeScript untuk [KancilBase](https://github.com/Ramdhannp/kancilbase) (Go + PostgreSQL BaaS). Berjalan di peramban dan Node 18+, tanpa dependensi runtime.

> Status: pra-rilis. Transport, error baku, dan modul auth sudah ada; records, realtime, dan berkas menyusul (Plan 3 Fase E).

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

## Error

Semua kegagalan melempar `KancilError { status, code, message, data }` (bentuk sama dengan badan error server). `status: 0` berarti tidak ada respons (jaringan, dibatalkan, timeout).
`fieldErrors` memetakan `data.<field>.message`; `requestId` berasal dari header `X-Request-Id`; `retryAfter` dari `Retry-After`.

## Pengembangan

```bash
npm ci
npm run typecheck && npm run lint && npm test
npm run build && npm run check:size && npm run check:pack
```
