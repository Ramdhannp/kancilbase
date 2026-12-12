# kancilbase

SDK JavaScript/TypeScript untuk [KancilBase](https://github.com/Ramdhannp/kancilbase) (Go + PostgreSQL BaaS). Berjalan di peramban dan Node 18+, tanpa dependensi runtime.

> Status: pra-rilis. Kerangka transport + error baku sudah ada; modul auth, records, realtime, dan berkas menyusul (Plan 3 Fase E).

```ts
import { KancilBase, KancilError } from "kancilbase";

const pb = new KancilBase("https://api.contoh.id");

try {
  await pb.send("/api/health");
} catch (e) {
  if (e instanceof KancilError) console.error(e.status, e.code, e.message, e.data);
}
```

## Error

Semua kegagalan melempar `KancilError { status, code, message, data }` (bentuk sama dengan badan error server). `status: 0` berarti tidak ada respons (jaringan, dibatalkan, timeout).
`fieldErrors` memetakan `data.<field>.message`; `requestId` berasal dari header `X-Request-Id`; `retryAfter` dari `Retry-After`.

## Pengembangan

```bash
npm ci
npm run typecheck && npm run lint && npm test
npm run build && npm run check:size && npm run check:pack
```
