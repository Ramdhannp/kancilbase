# WhatsApp OTP plugin

The official plugin for sending OTP codes over WhatsApp and verifying them. The code is in
`internal/plugins/otpwhatsapp`; `serve` loads it automatically (`builtinPlugins()`), and it is
**disabled** until an admin enables it (`PATCH /api/admin/plugins/otp-whatsapp {"enabled": true}`).
Request logs are in the `_otp_logs` table (see [plugins-schema.md](plugins-schema.md)).

The plugin only **proves a phone number**: the verification result is recorded in `_otp_logs` and
returned to the caller. The plugin does not issue login tokens, create users, or change sessions.

## Settings

| Setting | Required | Contents |
| --- | --- | --- |
| `provider` | yes | `fonnte`, `wablas`, or `twilio` (case-insensitive). |
| `api_key` | yes | The provider's API key, 8+ characters with no spaces. Twilio: `AccountSID:AuthToken`. **Secret.** |
| `sender` | Twilio | The Twilio WhatsApp sender number, in the format `+14155238886`. |
| `provider_url` | no | The provider's base address (Wablas: your own server). Must be `https`, without user/query. Wablas default `https://console.wablas.com`. |
| `otp_ttl_minutes` | no | Code lifetime, 1–10 minutes (default 5). |
| `template` | no | The message body; must contain <code v-pre>{{code}}</code>, may contain <code v-pre>{{minutes}}</code>; at most 300 characters, no control characters other than newlines. |

Read from environment variables first, then (except `api_key`) from `_plugins.config`:

```bash
export KANCIL_PLUGIN_OTP_WHATSAPP_PROVIDER=fonnte
export KANCIL_PLUGIN_OTP_WHATSAPP_API_KEY=key-from-the-provider-dashboard
```

**`api_key` is only read from environment variables**: a value in `_plugins.config` is ignored and
deleted at server start (with a warning), and `PATCH /api/admin/plugins/otp-whatsapp/config`
refuses it with 400 `secret_must_be_env`. Other settings may be changed through that endpoint. When
any setting is empty or malformed, both endpoints answer **503** `plugin_not_configured` without
naming any value and without recording anything.

## `POST /api/plugins/otp-whatsapp/send` (public)

```json
{ "phone": "0812-3456-7890", "purpose": "login" }
```

`purpose`: `login`, `register`, or `reset`. The number may be `0812…`, `62812…`, `+62812…`, or
`0062812…` (a `00` prefix) (spaces, `-`, `.`, and parentheses are ignored); it is stored and sent as
E.164 (9–15 digits). Other fields are refused (400).

Success → **201**:

```json
{ "request_id": "…uuid…", "phone": "+62812****7890", "purpose": "login",
  "expires_at": "2026-12-08T10:05:00Z", "expires_in": 300 }
```

The code is **not** in the response. `request_id` is used in `verify`.

| Status | `data.code` | Meaning |
| --- | --- | --- |
| 400 | `invalid_request` | The body, number, or `purpose` is invalid. |
| 429 | `rate_limited` | A rate limit was hit; `retry_after_seconds` holds the delay (seconds). |
| 502 | `send_failed` | The provider refused or is unreachable. The log row becomes `send_failed`. |
| 503 | `plugin_not_configured` | The settings are incomplete. |

### Rate limits

Computed with the database clock and an advisory lock per number, so it is correct across
several instances and for parallel requests:

- A **delay** of 30 seconds between requests for the same number.
- **Per number** 3 requests per 10 minutes.
- **Global** 120 requests per minute for the whole plugin (the last guard against message cost).

`send_failed` counts too (the provider may still bill). A limited request is recorded as
`rate_limited`, at most once a minute per number, and is not counted.

A new code for the same number and `purpose` makes the old code `expired`
("Digantikan kode baru", replaced by a new code); other `purpose` values are unaffected.

## `POST /api/plugins/otp-whatsapp/verify` (public)

```json
{ "request_id": "…uuid…", "phone": "0812-3456-7890", "code": "123456" }
```

Success → **200** `{ "verified": true, "request_id": "…", "phone": "+62812****7890", "purpose": "login" }`
and the row becomes `verified`. A code works only once.

| Status | `data.code` | Meaning |
| --- | --- | --- |
| 400 | `invalid_request` | `request_id` is not a UUID, the number is invalid, or the code is not 6 digits. |
| 400 | `invalid_code` | A wrong code (`attempts_left` = remaining attempts), **or** an unknown id / a number that does not match / a code that is already finished. |
| 400 | `code_expired` | Past its lifetime; the row becomes `expired`. |
| 429 | `too_many_attempts` | The 5th wrong code; the row becomes `failed` and the code can no longer be used. |

An unknown id, a number that does not match, and a finished code are answered **the same way**
(`invalid_code` without `attempts_left`) and do **not** touch the attempt counter: someone who only
knows the `request_id` cannot use up the code owner's attempts or guess whether the id exists. The
row is locked (`FOR UPDATE`), so parallel guesses cannot get past the limit of 5 attempts.

## How the code works

The `_otp_logs` table has no column for the code, so the code is **not stored**. The 6-digit code
is derived with `HMAC-SHA256(key, id ‖ number hash ‖ purpose)` and recomputed at verification. The
key comes from `Options.Key`, or is derived from the server's JWT secret (`_settings`) with the
label `kancilbase/otp-whatsapp/v1`; every instance sharing the same database uses the same key.
As a result:

- Changing the server secret invalidates every active code (this is safe; users request again).
- A leak of the contents of `_otp_logs` reveals no code; without the server key even `phone_hash`
  cannot be reversed by guessing numbers.
- The chance of guessing correctly in 5 attempts = 5 / 1,000,000 per code.

## Providers

| Provider | Endpoint | Authentication |
| --- | --- | --- |
| `fonnte` | `POST https://api.fonnte.com/send` (form `target`, `message`) | Header `Authorization: <api_key>`; success = `{"status":true}`. |
| `wablas` | `POST {provider_url}/api/send-message` (JSON `phone`, `message`) | Header `Authorization: <api_key>`; success = `{"status":true}`. |
| `twilio` | `POST https://api.twilio.com/2010-04-01/Accounts/{SID}/Messages.json` (`To`, `From` = `whatsapp:+…`, `Body`) | Basic `SID:Token`; success = 201 with `sid`. |

Every adapter: a 10 second timeout, **redirects are not followed** (the API key is in the header),
and provider errors are replaced by a generic message (without the key, number, message body, or
address) before entering the log or the response. Other providers can be registered through
`Options.Providers` (the `Provider` interface).

## Current limitations

- The Fonnte, Wablas, and Twilio adapters were **only tested against mock servers** built from their
  public documentation; they have never been called against the real APIs. Try them with your own
  number first.
- The public endpoint can be abused to exhaust your message quota; the per-number and global rate
  limits only restrict, they do not prevent. Add per-IP limiting/CAPTCHA in front if needed.
- No token or session is issued, and there is no read endpoint for the log from the application
  side (a superuser can see `_otp_logs` in the admin UI, Plugins → OTP log,
  `GET /api/admin/plugins/logs/otp`).
- The message is sent while the database transaction is open (at most 10 seconds per request; a
  per-number lock).
- Only one `template` for all `purpose` values, and only the language you write yourself.
