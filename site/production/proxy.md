# Behind a reverse proxy: `KANCIL_TRUSTED_PROXIES`

Behind a load balancer or reverse proxy, the direct connection to KancilBase always comes from the
proxy's address. With no configuration, every client looks like one address: the rate limits for
login, upload, and anonymous realtime per address lump everyone together, and URLs the server
builds use the wrong scheme (`http` when the client uses `https`).

KancilBase does **not** trust `X-Forwarded-For` / `X-Forwarded-Proto` by default, because any client
can fill those headers in (changing the value would bypass every rate limiter). Register your proxy
so headers from it are trusted:

| | |
|---|---|
| Environment | `KANCIL_TRUSTED_PROXIES` |
| Flag | `--trusted-proxies` |
| Contents | a comma-separated list of CIDRs, for example `10.0.0.0/8,127.0.0.1/32,fd00::/8`; a single address without `/n` counts as `/32` or `/128` |
| Default | empty (no trusted proxy) |

A value that is not a CIDR/IP stops `kancil serve` with a message naming the value.

## The rules

- **A direct connection not from a trusted CIDR** (or an empty setting): the old behaviour. The client
  address = the direct connection address, the scheme = `https` when the connection is TLS and
  `http` otherwise. Proxy headers are ignored.
- **A direct connection from a trusted CIDR**:
  - **Client address** = the **rightmost** entry in `X-Forwarded-For` that is not a trusted proxy.
    Entries to its left can be forged by the client, so they are not used while there are still
    non-proxy entries on its right. Several header lines are joined in order. A chain of nested
    proxies (`client, lb1, lb2`) works when every layer is on the list. When every entry is a trusted
    proxy, the leftmost entry is used. An entry that is not an IP address stops the walk (the result is
    the last valid address). Without `X-Forwarded-For`, the direct connection address.
  - **Scheme** = the rightmost `X-Forwarded-Proto` entry (`http` or `https`; other values are ignored).
- IPv4, IPv6, `ip:port`, and `[ip6]:port` are recognised; the result is always written in canonical form.
- `Host` is not taken from `X-Forwarded-Host`: set `KANCIL_PUBLIC_URL` when the public domain differs
  from what the server sees.

One central function (`internal/clientip`) decides the address and scheme once per request; the
result is used by every rate limiter (login, upload, email, anonymous realtime), `_logs`, `_sessions`,
schema change audits, and URL builders (API examples, the OAuth2 redirect URI).

## Startup warning

When `KANCIL_ENV=production` and `KANCIL_PUBLIC_URL` has the `https` scheme but
`KANCIL_TRUSTED_PROXIES` is empty, the server logs a warning at start: there is almost certainly a
proxy terminating TLS in front of it.

## Example

```bash
KANCIL_ENV=production \
KANCIL_PUBLIC_URL=https://api.example.com \
KANCIL_TRUSTED_PROXIES=10.0.0.0/8 \
DATABASE_URL=postgres://… kancil serve
```

Make sure the proxy **overwrites or appends** `X-Forwarded-For` (rather than passing the client's
header through unchanged) and that only proxies that are really on the path are on the list; do not
include ranges a client could also use (for example `0.0.0.0/0`).

## An nginx server block

KancilBase serves plain HTTP, so TLS ends at the proxy. This block is derived from the one used in
the automated multi-instance test (`deploy/multi/nginx.conf`), with HTTPS added:

```nginx
server {
  listen 443 ssl;
  server_name api.example.com;
  # ssl_certificate / ssl_certificate_key …

  location / {
    proxy_pass http://kancil;                       # an upstream block with your instances
    proxy_http_version 1.1;
    proxy_set_header Connection "";
    proxy_set_header Host $http_host;
    proxy_set_header X-Forwarded-For $remote_addr;  # overwrite, do not append the client's header
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;                            # SSE (/api/realtime) must not be buffered
    proxy_cache off;
    proxy_read_timeout 1h;                          # long-lived SSE connections
    client_max_body_size 20m;                       # at least the largest file field limit
  }
}
```
