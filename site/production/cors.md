# CORS: `KANCIL_CORS_ORIGINS`

A web app on another origin (for example an SPA at `https://app.example.com` calling the API at
`https://api.example.com`) can only call KancilBase when the server sends CORS headers. By default
there are **no CORS headers at all**.

| | |
|---|---|
| Environment | `KANCIL_CORS_ORIGINS` |
| Flag | `--cors-origins` |
| Contents | `*`, or a comma-separated list of exact origins: `scheme://host[:port]` without a path, for example `https://app.example.com,http://localhost:5173` |
| Default | empty (disabled) |

An invalid value (no scheme, a path, a subdomain wildcard, `*` mixed with other origins) stops
`kancil serve` with a message naming the value. The active setting is shown in the startup
message (`CORS  …`).

## Behaviour

- **Exact origin**: an `Origin` that is on the list is echoed in `Access-Control-Allow-Origin`, with
  `Vary: Origin` and `Access-Control-Allow-Credentials: true`. Matching must be exact (scheme, host,
  and port; case is ignored). Other origins get no CORS header: the server still processes their
  request, but the browser refuses to let the page read the result.
- **`*`**: `Access-Control-Allow-Origin: *`, **never** together with `Access-Control-Allow-Credentials`.
  The `Authorization` token can still be sent (it is not the browser's credentials mode); cookies cannot.
- **Preflight** (`OPTIONS` with `Origin` and `Access-Control-Request-Method`) from an allowed origin is
  answered `204` with `Access-Control-Allow-Methods: GET, HEAD, POST, PUT, PATCH, DELETE`,
  `Access-Control-Allow-Headers: Authorization, Content-Type, Last-Event-ID`, and
  `Access-Control-Max-Age: 600`. From a disallowed origin: `403` (`data.code = cors_origin_denied`)
  with no CORS headers.
- **Ordinary responses** to an allowed origin carry
  `Access-Control-Expose-Headers: X-Request-Id, Retry-After, ETag, Content-Disposition` so the SDK can
  read the request id, the `429` wait time, and file metadata.
- **Never given CORS headers**: `/api/admin/*` (including `/api/admin/setup`) and the admin UI `/_/`.
  Both are only for the server's own origin; a preflight to them is treated like an ordinary request.
- **Every other path follows the same rules**: REST `/api/collections/*`, SSE `/api/realtime`
  (the `Last-Event-ID` header is allowed), `GET /api/files/{id}` (including public files and `/url`),
  plugin endpoints `/api/plugins/*`, and `routerAdd` endpoints on any path.

## Examples

```bash
# Production: only the official web app
KANCIL_CORS_ORIGINS=https://app.example.com kancil serve

# Local development: Vite on :5173
kancil dev --cors-origins http://localhost:5173
```

`*` suits a public API with no login (for example public files or open data). For an app with
login, list the exact origin.
