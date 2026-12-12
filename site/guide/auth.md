# Auth

There are two separate kinds of account:

- **Superusers** (`_superusers`): server administrators. They use `/api/admin/*` and the admin UI
  and bypass every rule. Created through the setup page or `kancil superuser create`.
- **App users**: records in a collection of type `auth` (default: `users`). Their permissions are
  decided by [rules](/guide/rules) through `@request.auth.*`.

Login uses an **access token** (a JWT, valid for 15 minutes) and a **refresh token** (valid for 7
days, rotating). Send the access token in the `Authorization: Bearer <token>` header.

## Sign-up

Sign-up is an ordinary `create` on an auth collection, so that collection's `create` rule decides
who may sign up. It is locked by default; open it with `@public` for self-service sign-up:

```bash
curl -s -X PATCH $B/api/admin/collections/users/rules -H "$H1" -H "$H2" -d '{"rules":{"create":"@public"}}'

curl -s -X POST $B/api/collections/users/records -H "$H2" -d '{
  "email": "ani@example.com", "password": "a-long-secret-1",
  "passwordConfirm": "a-long-secret-1", "name": "Ani"
}'
# {"created_at":"…","email":"ani@example.com","id":"4a8d147c-…","name":"Ani","updated_at":"…","verified":false}
```

Emails are unique, case-insensitively. Passwords must be at least 10 characters and pass the same
policy as superusers (no part of the email, not a common password, not one repeated character).
Responses never contain `password` or `password_hash`. When email is configured, a verification
email is sent automatically (see below).

## Password login

```bash
curl -s -X POST $B/api/collections/users/auth-with-password -H "$H2" \
  -d '{"identity":"ani@example.com","password":"a-long-secret-1"}'
```

```json
{
  "token": "eyJhbGciOi…",
  "refreshToken": "rt_…",
  "collection": "users",
  "record": { "id": "4a8d147c-…", "email": "ani@example.com", "name": "Ani", "verified": false, "created_at": "…", "updated_at": "…" },
  "expiresAt": "2026-12-12T03:40:07Z",
  "refreshExpiresAt": "2026-12-19T03:25:07.530095Z"
}
```

- Superusers use the same endpoint with the collection `_superusers`.
- A wrong email and a wrong password get the same answer (`400`, `"Email atau password salah."`),
  so account existence cannot be guessed.
- Failed logins are limited **per instance**: 5 per minute for an IP + collection + email
  combination, and 20 per 5 minutes per IP. Beyond that the response is `429` with a
  `Retry-After` header. Behind a proxy, set `KANCIL_TRUSTED_PROXIES` so the real client IP is the
  one being counted.

## Rotating refresh tokens

```bash
curl -s -X POST $B/api/collections/users/auth-refresh -H "$H2" -d '{"refreshToken":"rt_…"}'
```

The response has the same shape as login and contains a **new** refresh token; the old one stops
working immediately. The session lifetime (`refreshExpiresAt`) does not move, so users still have
to log in again after 7 days. Reusing an old refresh token outside a short grace period (30
seconds, for legitimate concurrent requests) is treated as theft: **the whole session is
revoked**. Failures are answered `401` with `data.reason`: `expired` (the session lifetime ended)
or `revoked` (revoked, reused, or unknown).

Storing a refresh token on the client has a security trade-off; see [Security notes](#security-notes).
With the [JS SDK](/guide/sdk), refreshing is automatic.

## Logout and sessions

```bash
# Log out this device (the token may already be expired); 204 on success
curl -s -X POST $B/api/collections/users/auth-logout -H "Authorization: Bearer $USER_TOKEN"
# Log out of all devices
curl -s -X POST $B/api/collections/users/auth-logout -H "$H2" -d '{"refreshToken":"rt_…","all":true}'

GET    /api/collections/users/sessions        # your own active sessions ("current" marks this one)
DELETE /api/collections/users/sessions/{id}   # sign one device out
DELETE /api/collections/users/sessions        # sign out all other devices
```

Changing a password revokes all the account's other sessions, except the one used to change it.
Superusers can list and revoke anyone's sessions from the admin UI (`/api/admin/sessions`).

## Changing your password or email

A signed-in user changes their own `password` or `email` with a normal record update
(`PATCH /api/collections/users/records/{id}`, allowed by the collection's `update` rule). Because a
stolen access token must not become a permanent account takeover, this also needs the **current
password** in the `oldPassword` field:

```bash
curl -s -X PATCH $B/api/collections/users/records/$USER_ID -H "$H2" -H "Authorization: Bearer $USER_TOKEN" \
  -d '{"oldPassword":"a-long-secret-1","password":"a-new-long-secret-2","passwordConfirm":"a-new-long-secret-2"}'
# a missing or wrong oldPassword → 400 {"data":{"oldPassword":{"message":"…"}}}
# too many wrong attempts       → 429 with Retry-After
```

- `oldPassword` is required whenever the body changes `password`, or changes `email` to a different
  address (the same address, or one that differs only in letter case, does not need it). Other fields
  never need it.
- A wrong `oldPassword` counts against the same limiter as login (5 failures per 60 seconds per
  account, 20 per 5 minutes per IP); after that the answer is `429` even for the right password.
- The check is made against the **target account's** password, after the `update` rule has allowed the
  request. A caller who is not the owner but passes a custom `update` rule therefore also needs the
  target's password, which in practice means only the owner (or a superuser) can do it. Build
  "an admin resets someone's password" on a superuser session, or on
  [password reset by email](#email-verification-and-password-reset).
- Superusers (admin API or a superuser token) do not need `oldPassword`; their own account uses
  `PATCH /api/admin/me` with `currentPassword`.
- `oldPassword` is never stored, returned, or logged, and it is not visible to rules
  (`@request.body.*`) or JS hooks. Changes made by server code in a hook run with full rights and
  are not subject to it. Password reset by email token does not need it either.
- This is a **breaking change** for clients that changed a password or email without it. With the
  [JS SDK](/guide/sdk#changing-a-password-or-email) pass `oldPassword` to `update()`.

## Email verification and password reset

These need SMTP. Non-secret settings (server, port, TLS mode, sender, `app.url`) are stored in the
database through the admin UI **Settings → Email** or `PATCH /api/admin/settings/email`; the SMTP
username and password come **only from the environment**: `KANCIL_SMTP_USERNAME` and
`KANCIL_SMTP_PASSWORD`.

```bash
curl -s -X PATCH $B/api/admin/settings/email -H "$H1" -H "$H2" -d '{
  "appUrl": "https://app.example.com", "host": "smtp.example.com", "port": 587,
  "tls": "starttls", "from": "no-reply@example.com", "fromName": "Example"
}'
```

`tls` is `starttls` (port 587, the default), `tls` (TLS from the start, port 465), or `none`
(development only, for example Mailpit). The admin UI has a **send test email** button. Until
`host`, `from`, and `appUrl` are all set, email requests are answered `503` with
`data.code = smtp_not_configured` and a `missing` list.

| Step | Endpoint |
| --- | --- |
| Resend verification | `POST /api/collections/{c}/request-verification` `{ "email" }` → `204` |
| Confirm verification | `POST /api/collections/{c}/confirm-verification` `{ "token" }` → `{ "email" }` |
| Request a password reset | `POST /api/collections/{c}/request-password-reset` `{ "email" }` → `204` (also for `_superusers`) |
| Confirm the reset | `POST /api/collections/{c}/confirm-password-reset` `{ "token", "password", "passwordConfirm" }` → `{ "email" }` |

- Requests always answer `204` for a valid address, whether or not an account exists, and are
  rate limited per address and per IP (`429`).
- A verification token is valid for 24 hours and a reset token for 1 hour; both are single-use.
- Links in the email are built from `appUrl` (never from the `Host` header) and point to the public
  account pages of the admin UI: `<appUrl>/_/#/auth/verify?token=…&collection=…` and `…/auth/reset?…`.
  An application with its own pages can call the confirm endpoints above directly.
- The email templates (subject and body) can be changed; the variables are <code v-pre>{{.Email}}</code>,
  <code v-pre>{{.Link}}</code>, and <code v-pre>{{.ExpiresIn}}</code>.
- `verified` can be used in rules, for example `@request.auth.verified = true`.

## OAuth2 (Google and GitHub)

1. In the provider's consent screen, register the redirect URL exactly as the admin UI shows it
   (**Settings → OAuth2**) or as `redirectUrl` in `GET /api/admin/settings/oauth2`:
   `<public URL>/api/oauth2-redirect`. Set `KANCIL_PUBLIC_URL` so that address is right.
2. Save the client ID and secret, then enable the provider:

   ```bash
   curl -s -X PATCH $B/api/admin/settings/oauth2 -H "$H1" -H "$H2" \
     -d '{"google":{"enabled":true,"clientId":"…apps.googleusercontent.com","clientSecret":"…"}}'
   ```

3. Check the available methods: `GET /api/collections/users/auth-methods` →
   `{ "password": true, "oauth2": [{ "name": "google", "label": "Google", "configured": true }, …], "emailEnabled": …, "signupOpen": … }`.

The flow: the browser opens `GET /api/collections/users/auth-with-oauth2/google?redirect=/my-page`
(`redirect` must be a **path on the KancilBase server**; full URLs are refused). KancilBase
redirects to the provider (with PKCE), the provider returns to `/api/oauth2-redirect`, and the
browser is sent to `redirect` with `?oauth_code=…` (valid for 60 seconds) or `?error=<code>`.
Exchange the code:

```bash
curl -s -X POST $B/api/collections/users/auth-with-oauth2-code -H "$H2" -d '{"code":"…"}'
# same response as auth-with-password
```

Error codes: `access_denied`, `state_mismatch`, `not_configured`, `not_linked`, `email_unverified`,
`signup_closed`, `provider_error`.

Account rules: the email at the provider **must be verified**. If an account with that email
already exists it is used (an unverified account is taken over safely: its old password is
replaced with a random one and its old sessions are revoked). If none exists, a new account is
created **only when the collection's `create` rule allows anonymous sign-up**; otherwise
`signup_closed`. A superuser can log in through OAuth2 only if the account already exists.

## Security notes

- **Refresh tokens on the client.** The admin UI keeps the superuser refresh token in
  `localStorage`, and the SDK's `LocalStorageAuthStore` keeps the user's refresh token in
  `localStorage`. That is a trade-off: a script injected into the same origin (XSS) can read it.
  Mitigations: a strict Content Security Policy, no untrusted third-party HTML or scripts, and avoid
  `LocalStorageAuthStore` when you do not need it (the SDK's default in-memory store is lost when
  the tab closes). Users can revoke sessions through the session endpoints above. A stolen
  access token alone cannot change the password or email, because that needs the current password
  ([Changing your password or email](#changing-your-password-or-email)).
- **Token in the realtime query.** `EventSource` cannot send headers, so browsers send the access
  token as `?token=` on `/api/realtime`. KancilBase's request log records only the **path**,
  without the query, but the logs of a proxy or load balancer in front of it may record the full
  URL. Configure the proxy not to log the query string for that path. Access tokens live 15
  minutes, and the stream is closed exactly when the token expires. See [Realtime](/guide/realtime).
- **OAuth2 secrets live in the database.** The client secret is stored in the settings table
  through `PATCH settings/oauth2` (not encrypted in the database; never returned to clients).
  Plugin secrets and SMTP credentials, by contrast, are read only from the environment. Protect
  access to the database and its backups, and rotate the provider secret if it leaks.
