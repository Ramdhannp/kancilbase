# Midtrans plugin

The official payment plugin for [Midtrans Snap](https://docs.midtrans.com/). The code is in
`internal/plugins/midtrans`; `serve` loads it automatically (`builtinPlugins()`), and it is
**disabled** until an admin enables it (`PATCH /api/admin/plugins/midtrans {"enabled": true}`).

## Settings

| Setting | Required | Contents |
| --- | --- | --- |
| `server_key` | yes | `SB-Mid-server-…` (sandbox) or `Mid-server-…` (production). **Secret.** |
| `client_key` | no | `SB-Mid-client-…` / `Mid-client-…`; returned in the checkout response for Snap.js. |
| `production` | no | `true` = use `app.midtrans.com`; the default is sandbox. A sandbox key with `production=true` (or the reverse) counts as not configured. |
| `amount_source` | **yes** | `collection`: the server reads the amount from the order record (safe, for production). `client`: the amount comes from the client's request, **only allowed when `KANCIL_ENV=dev`** (a warning is logged on every checkout). Empty or invalid: checkout is refused with **503** `payment_not_configured` and a clear reason. |
| `order_collection` | if `collection` | The orders collection. The `order_id` in checkout is the **record id** in this collection. |
| `order_amount_field` | if `collection` | A `number` field holding the amount in rupiah (a whole number, > 0, below the provider's limit). |
| `order_status_field` | no | When set, it is updated after a verified callback (see below). An order that is already `paid` is refused with 409 `order_already_paid`. |

Values are read from environment variables first, then (for non-secret settings only) from `_plugins.config`:

```bash
export KANCIL_PLUGIN_MIDTRANS_SERVER_KEY=SB-Mid-server-xxxxxxxx
export KANCIL_PLUGIN_MIDTRANS_CLIENT_KEY=SB-Mid-client-xxxxxxxx
export KANCIL_PLUGIN_MIDTRANS_PRODUCTION=false
```

**`server_key` is only read from environment variables.** A value stored in `_plugins.config` is
ignored (and deleted at server start, with a warning); `PATCH /api/admin/plugins/midtrans/config`
refuses this key with 400 `secret_must_be_env`. `client_key` and `production` may be changed through
that endpoint (see [plugin-authoring.md](plugin-authoring.md)). When a key is empty, malformed, or
does not match the mode, both endpoints answer **503** `plugin_not_configured` without naming any value.

Non-secret settings (`amount_source`, `order_*`) are set through `PATCH /api/admin/plugins/midtrans/config`
or environment variables (`KANCIL_PLUGIN_MIDTRANS_AMOUNT_SOURCE`, …); see [plugin-authoring.md](plugin-authoring.md).
An application that installs the plugin from its own code can use `Options.Resolve` instead of
`amount_source` (it receives the client's amount, or 0 when none was sent).

## `POST /api/plugins/midtrans/checkout` (login required)

```json
{ "order_id": "5f0c…uuid-of-the-order-record",
  "customer": { "name": "Budi", "email": "budi@example.com", "phone": "08123456789" } }
```

With `amount_source=collection`, `order_id` is the order record's id and **the server reads the
amount** from that record's `order_amount_field`. The record is read **as the caller**, under the
orders collection's `view` rule: an order the caller may not see (or that does not exist) → **404**
`order_not_found`, the same as an ordinary `GET`. An `amount` sent by the client is ignored entirely
(it may be omitted). A record amount that is not a whole number > 0 → 422 `order_amount_invalid`.
With `amount_source=client` (dev only) the body is `{ "order_id": "INV-001", "amount": 150000, … }`:
`order_id` is 1–100 characters, `amount` is a whole rupiah number from 1 to 99,999,999,999.
`customer` is optional; other fields are refused (400).

`201` response:

```json
{ "id": "…uuid…", "order_id": "INV-001", "amount": 150000, "status": "pending",
  "token": "…snap token…", "redirect_url": "https://app.sandbox.midtrans.com/snap/v4/redirection/…",
  "client_key": "SB-Mid-client-…" }
```

- One call = one `_payment_transactions` row (`plugin=midtrans`, `status=pending`, `method=snap`).
  **That row's id is sent to Midtrans as the `order_id`**, so the same order may be tried again (a
  new row, a new id); the application's order number is sent as `custom_field1`.
- The row is created and Midtrans is called in one transaction: if Midtrans fails there is no
  orphan row. When Midtrans rejects the data (400/422, for example a bad email) → **422**
  `provider_rejected` with ≤ 5 messages (masked, ≤ 200 characters). A wrong server key, a 5xx, or a
  network failure → a generic **500**; the details are only in the log.
- Redirects from Midtrans are not followed (the `Authorization` header holds the server key).

> **The amount is no longer trusted from the client.** Without a valid `amount_source`, checkout
> answers 503; `client` is refused outside `KANCIL_ENV=dev`. The orders collection's `view` rule
> decides who may bill that order, so write a rule such as `owner = @request.auth.id`.

## `POST /api/plugins/midtrans/callback` (public)

Register `https://<domain>/api/plugins/midtrans/callback` in the Midtrans Dashboard → Settings →
Payment → Notification URL.

0. **Per-IP rate limit** (the connection's peer address, not `X-Forwarded-For`): 300 callbacks per
   minute, and 20 rejected callbacks (bad signature) per 5 minutes; exceeding it → **429**
   `rate_limited` with a `Retry-After` header. Per instance (memory). Legitimate Midtrans callbacks
   come from few IPs, so the numbers are generous; change them through `midtrans.Options.Limits` if needed.
1. **Signature** `signature_key = SHA512(order_id + status_code + gross_amount + server_key)`
   compared in constant time. Wrong → **401** `invalid_signature`; a row that is still `pending` is
   marked `callback_check = invalid_signature`; `paid`/`refunded` rows are untouched.
2. An order id that is not a UUID or does not exist (for this plugin) → 404 `transaction_not_found`.
3. **Amount**: `gross_amount` must equal the bill (a fraction other than zero is refused) → otherwise
   **409** `amount_mismatch` and the status does not change.
4. Midtrans status → transaction status:

| Midtrans | Result |
| --- | --- |
| `settlement` + `status_code 200` | `paid` |
| `capture` + `status_code 200` + `fraud_status accept` | `paid` |
| any other `capture` (challenge, no fraud status) | stays `pending` (message: held for a fraud check) |
| `pending` | `pending` |
| `deny`, `cancel`, `failure` | `failed` |
| `expire` | `expired` |
| `refund`, `partial_refund`, `chargeback`, `partial_chargeback` | `refunded` |
| any other status | ignored, a 200 reply (so Midtrans does not retry) |

5. **Transitions**: `pending` may become anything; `paid` may only become `refunded`; `failed`,
   `expired`, and `refunded` are final. A duplicate or late notification changes nothing (200,
   `ignored: true` when the transition is refused). The row is locked `FOR UPDATE`, so simultaneous
   notifications run in sequence.
6. What is stored: `status`, `callback_check = verified`, `method` (= `payment_type`), `provider_ref`
   (= `transaction_id`, filled only once), `paid_at` (the server time of the first `paid`/`refunded`),
   `message`. A provider id already used by another transaction → **409** `provider_ref_conflict`.
7. **Order status** (when `order_status_field` is set and `amount_source=collection`): after the
   transaction row changes to `paid`, `failed`, `expired`, or `refunded`, that field on the order
   record is written with the same status name, **through the record update path** (the
   `onRecordBeforeUpdate`/`After…` hooks run with `e.system = true`, and a realtime event is written
   to the outbox). The field must accept that value (for example a `select` with the options
   `unpaid, paid, failed, expired, refunded`). `pending` and duplicate callbacks write nothing. The
   write happens inside the callback transaction: if it fails (a database error), the callback is
   cancelled and Midtrans resends it. An order that has been deleted, or a field/value rejected by
   validation, is only logged so the callback does not keep failing.

A successful `200` reply: `{ "ok": true, "status": "paid" }`.

Midtrans verification = a SHA-512 signature with the server key (a secret held only by the server
and Midtrans) plus an amount match; that is enough to reject fake notifications, so the plugin
does not call `GET /v2/{order_id}/status` again (unlike Xendit, whose token is static).

## Current limitations

- Payment results live in `_payment_transactions` (not a collection, not through `/api/collections`);
  application collections only get the status through `order_status_field`. A superuser can see them in the admin UI (Plugins → Payment log, `GET /api/admin/plugins/logs/payments`).
- There is no endpoint yet for reading status/history or for refunds from the application side.
- The callback rate limit is per instance (memory), not centralised in the database.
- `checkout` calls Midtrans while the database transaction is open (at most the route timeout, 5 seconds).
