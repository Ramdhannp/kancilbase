# JS SDK

`kancilbase` is the JavaScript/TypeScript SDK for KancilBase: auth, records, realtime, and files,
with no runtime dependencies. It runs in browsers and Node 18+ (and Deno and Bun for streaming
realtime). The bundle is about 8.8 KB gzipped.

::: warning Pre-release
The current version is `0.5.0-alpha.0` and it is **not published to npm yet**; the package ships
with the `v0.5.0` release (it needs an `NPM_TOKEN` from the maintainer). Until then, build it from
source:

```bash
cd sdk/js && npm ci && npm run build      # output in sdk/js/dist
```

After the release: `npm install kancilbase`.
:::

```ts
import { KancilBase, LocalStorageAuthStore } from "kancilbase";

// Browser: the session survives in localStorage. Node: keep the default (memory).
const pb = new KancilBase("https://api.example.com", { authStore: new LocalStorageAuthStore() });

await pb.collection("users").authWithPassword("ani@example.com", "a-long-secret-1");
pb.authStore.get()?.record;                 // the logged-in account
pb.authStore.onChange((session) => console.log(session ? "signed in" : "signed out"));

await pb.collection("users").logout();
```

Constructor options (`new KancilBase(url, options)`): `authStore`, `fetch`, `headers`, `timeout`
(ms), `realtime` (`transport`, `EventSource`), and `refreshSkew` (seconds, default 30).

::: tip Web apps on another origin
A browser may only call an API on another origin when the server sends CORS headers. Set
`KANCIL_CORS_ORIGINS` (for example `https://app.example.com`); the admin UI and `/api/admin/*`
never take part in CORS. Alternatively, serve the app and the API from one origin through a
reverse proxy.
:::

::: warning Token storage
`LocalStorageAuthStore` keeps the refresh token in `localStorage`, which a successfully injected
script (XSS) can read. Use it only when needed, and tighten your Content Security Policy. See the
[Auth security notes](/guide/auth#security-notes).
:::

## Auth

| Method (`pb.collection(name)`) | Endpoint |
|---|---|
| `authWithPassword(email, password)` | `POST …/auth-with-password` |
| `authRefresh()` | `POST …/auth-refresh` (rotating token) |
| `logout({ all? })` | `POST …/auth-logout` |
| `listAuthMethods()` | `GET …/auth-methods` |
| `oauth2Url(provider)`, `authWithOAuth2(provider)`, `authWithOAuth2Popup(provider)`, `completeOAuth2()`, `authWithOAuth2Code(code)` | `GET …/auth-with-oauth2/{provider}`, `POST …/auth-with-oauth2-code` |
| `requestVerification(email)`, `confirmVerification(token)` | `POST …/request-verification`, `…/confirm-verification` |
| `requestPasswordReset(email)`, `confirmPasswordReset(token, password, passwordConfirm)` | `POST …/request-password-reset`, `…/confirm-password-reset` |

**Automatic refresh.** Before an authorised request, a token that expires within ≤ 30 seconds
(`refreshSkew`) is exchanged first; if the server still answers 401, the SDK refreshes once and
repeats the request. Many concurrent requests share one refresh (refresh tokens rotate and must
not be used twice); tabs are coordinated through Web Locks. A session the server rejects
(401/400) is removed from `authStore`; temporary failures (network, 429, 5xx) keep it.

**OAuth2.** `redirect` is a path on the **KancilBase server** (the server refuses full URLs),
where the provider returns the user with `?oauth_code=…` or `?error=…`. It is easiest when the app
and API share one origin (reverse proxy). After returning, call
`await pb.collection("users").completeOAuth2()`: it exchanges the code, stores the session, and
cleans the URL; `?error=` throws a `KancilError` (`reason` = the server's error code). For
cross-origin setups use `oauth2Url()` + `authWithOAuth2Code()`.

## Records

```ts
interface Post { title: string; owner: string; views?: number }
const posts = pb.collection<Post>("posts");

const page = await posts.getList(1, 20, {
  filter: pb.filter("title ~ {:q} && owner = {:id}", { q: userInput, id: me.id }), // values are escaped
  sort: "-created_at",
  expand: ["owner"],
  fields: ["id", "title"],
});
page.items; page.totalItems; // skipTotal: true → total = -1

const all = await posts.getFullList({ filter: "views > 10", batch: 200 });
const one = await posts.getOne("RECORD_ID", { expand: "owner" });
const first = await posts.getFirstListItem(pb.filter("slug = {:s}", { s: "hello" })); // none → KancilError 404
const made = await posts.create({ title: "Hello" });
await posts.update(made.id, { views: 1 });
await posts.delete(made.id);
```

**Never concatenate user input into a filter with plain strings.** `pb.filter()` replaces
`{:name}` with a literal escaped according to the server grammar; values may be strings, numbers,
booleans, `null`, or `Date`, other types are rejected (`TypeError`). Replacement is single-pass, so
a value containing `{:other}` stays literal. Do not put placeholders inside quotes.

A `400` error carries `fieldErrors` / `fieldDetails` (for example `data.filter = { code: "invalid_filter", message, pos }`);
`401/403/404` are available as `isUnauthorized/isForbidden/isNotFound`.

### Changing a password or email

On an auth collection, a signed-in user who changes `password`, or changes `email` to a different
address, must pass `oldPassword`, the account's current password. This is **breaking** for code that
changed them without it. Other fields never need it, and superusers do not need it.

```ts
const users = pb.collection("users");
try {
  await users.update(me.id, { oldPassword: current, password: next, passwordConfirm: next });
} catch (e) {
  if (isKancilError(e) && e.fieldErrors.oldPassword) showError(e.fieldErrors.oldPassword); // missing or wrong
  else if (isKancilError(e) && e.isRateLimited) wait(e.retryAfter); // too many wrong attempts: 429
  else throw e;
}
```

The types are `AuthCredentialUpdate` (`oldPassword`, `password`, `passwordConfirm`, `email`). The other
sessions of the account are revoked; the session that made the change stays signed in. See
[Changing your password or email](/guide/auth#changing-your-password-or-email).

## Realtime

```ts
const off = pb.collection("posts").subscribe("*", (e) => {
  console.log(e.action, e.record.id, e.replay ? "(replayed)" : "");
}, {
  onReset: () => reloadPosts(),            // old events were purged by the server: reload your data
  onError: (err) => console.error(err),    // 401/403/404/400 or revoked session: not reconnected automatically
});
pb.collection("posts").subscribe("RECORD_ID", (e) => { /* one record */ });
pb.realtime.subscribe("comments", (e) => { /* raw topic: "collection" or "collection/<id>" */ });

pb.realtime.onStatus((status) => console.log(status)); // idle | connecting | connected | reconnecting | error
off(); // stop; releasing the last subscription closes the connection
```

One SSE connection serves all topics; several `subscribe` calls in the same tick share one
connection. Browsers use `EventSource`; Node, Deno, and Bun use a fetch stream. Reconnecting uses
exponential backoff with jitter and `Last-Event-ID` automatically; `onReset` is called when the
server cannot replay every missed event (after that the SDK forgets the replay id, so reload your
data). If refreshing the token fails, the subscription **continues as anonymous** and only receives
events that pass the anonymous rules; attach `authStore.onChange` to send the user to a login
page. Fatal errors (400 `realtime_topic_limit`, 401, 403 `realtime_hidden_rule`, 404, a revoked
session) are not reconnected and call `onError`. Details: [Realtime](/guide/realtime).

## Files

```ts
// 1) upload (status `pending`), 2) attach its id to the record's `file` field
const info = await pb.files.upload("posts", "cover", fileInput.files[0], { onProgress: ({ loaded, total }) => bar(loaded / total!) });
const post = await pb.collection("posts").create({ title: "Hello", cover: info.id });

// maxFiles > 1 field: an array of ids, order = stored order
const photos = await pb.files.uploadMany("posts", "photos", fileList);
await pb.collection("posts").update(post.id, { photos: photos.map((f) => f.id) });

const src = await pb.files.getUrl(info.id);   // short-lived signed URL (public: plain URL); cached until close to expiry
await pb.files.delete(info.id);
```

`upload()` accepts a `File`/`Blob`, `Buffer`/`Uint8Array`/`ArrayBuffer`, a string, a
`ReadableStream`, or a Node stream. In Node, a stream is sent as multipart without being held
entirely in memory (pass `size` when known). In browsers, `onProgress` uses `XMLHttpRequest` and a
stream is collected into a `Blob` first. Upload errors are a `FileUploadError` with a `kind`:
`too_large` (413), `mime_not_allowed` (415), `rate_limited` / `pending_quota` (429), `empty`,
`interrupted`, `storage_unavailable`:

```ts
try { await pb.files.upload("posts", "cover", file); }
catch (e) { if (isFileUploadError(e) && e.kind === "too_large") alert(`At most ${e.maxBytes! / 1048576} MB`); else throw e; }
```

## Errors

Every failure throws a `KancilError { status, code, message, data }` (the same shape as the
server's error body). `status: 0` means there was no response (network, aborted, timeout).
`fieldErrors` maps `data.<field>.message`; `requestId` comes from the `X-Request-Id` header;
`retryAfter` from `Retry-After`. The server's `message` text is currently Indonesian; rely on
`status`, `code`, and `data`.

The package README (`sdk/js/README.md`) covers development, the integration tests, and the SDK
release flow.
