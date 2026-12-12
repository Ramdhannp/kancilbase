# Xendit plugin

The official payment plugin for [Xendit Invoice](https://docs.xendit.co/). The code is in
`internal/plugins/xendit`; `serve` loads it automatically (`builtinPlugins()`), and it is
**disabled** until an admin enables it (`PATCH /api/admin/plugins/xendit {"enabled": true}`). The
parts shared with the Midtrans plugin are in `internal/plugins/paykit` (checkout validation, access
to `_payment_transactions`); see also [plugin-midtrans.md](plugin-midtrans.md).

## Settings

| Setting | Required | Contents |
| --- | --- | --- |
| `secret_key` | yes | `xnd_development_…` or `xnd_production_…` (with write permission for invoices). **Secret.** The mode (test/production) follows the key; there is no `production` setting. |
| `callback_token` | yes | The callback verification token from the Xendit Dashboard → Settings → Webhooks. 8–200 characters, no spaces. **Secret.** |
| `amount_source` | **yes** | `collection`: the server reads the amount from the order record (safe, for production). `client`: the amount comes from the client's request, **only allowed when `KANCIL_ENV=dev`** (a warning is logged on every checkout). Empty or invalid: checkout is refused with **503** `payment_not_configured` and a clear reason. |
| `order_collection` | if `collection` | The orders collection. The `order_id` in checkout is the **record id** in this collection. |
| `order_amount_field` | if `collection` | A `number` field holding the amount in rupiah (a whole number, > 0, below the provider's limit). |
| `order_status_field` | no | When set, it is updated after a verified callback (see below). An order that is already `paid` is refused with 409 `order_already_paid`. |

`secret_key` and `callback_token` are secrets: they are only read from environment variables.

```bash
export KANCIL_PLUGIN_XENDIT_SECRET_KEY=xnd_development_xxxxxxxx
export KANCIL_PLUGIN_XENDIT_CALLBACK_TOKEN=token-from-the-dashboard
```

Values stored in `_plugins.config` by older versions are ignored and deleted at server start (with
a warning); `PATCH /api/admin/plugins/xendit/config` refuses them with 400 `secret_must_be_env`.
When either is empty or malformed, both endpoints answer **503** `plugin_not_configured` without
naming any value.

Non-secret settings (`amount_source`, `order_*`) are set through `PATCH /api/admin/plugins/xendit/config`
or environment variables (`KANCIL_PLUGIN_XENDIT_AMOUNT_SOURCE`, …); see [plugin-authoring.md](plugin-authoring.md).
An application that installs the plugin from its own code can use `Options.Resolve` instead of
`amount_source` (it receives the client's amount, or 0 when none was sent).

## `POST /api/plugins/xendit/invoice` (login required)

```json
{ "order_id": "5f0c…uuid-of-the-order-record",
  "customer": { "name": "Budi", "email": "budi@example.com", "phone": "08123456789" } }
```

With `amount_source=collection`, `order_id` is the order record's id and **the server reads the
amount** from that record's `order_amount_field`. The record is read **as the caller** under the
orders collection's `view` rule: an order the caller may not see (or that does not exist) → **404**
`order_not_found`; already `paid` (when `order_status_field` is set) → 409 `order_already_paid`; an
invalid record amount → 422 `order_amount_invalid`. A client `amount` is ignored. With
`amount_source=client` (only `KANCIL_ENV=dev`) the body is `{ "order_id": "INV-001", "amount": 150000, … }`:
`order_id` is 1–100 characters, `amount` is a whole rupiah number from 1 to 1,000,000,000. `customer`
is optional; other fields are refused (400). `201` response:

```json
{ "id": "…uuid…", "order_id": "INV-001", "amount": 150000, "status": "pending",
  "invoice_id": "…Xendit invoice id…", "invoice_url": "https://checkout.xendit.co/web/…",
  "expiry_date": "2026-12-09T10:00:00.000Z" }
```

- One call = one `_payment_transactions` row (`plugin=xendit`, `pending`, `method=invoice`) + one
  invoice, in one transaction: if Xendit fails there is no orphan row. **The row id is sent as
  `external_id`** (the same order may be tried again); **the Xendit invoice id is stored in
  `provider_ref`**. The order number goes into `description` ("Pesanan INV-001").
- Xendit rejects the data (`API_VALIDATION_ERROR`, for example an amount below the minimum) → **422**
  `provider_rejected` with a masked message (≤ 200 characters). A wrong secret key, a 5xx, or a
  network failure → a generic **500**; the details are only in the log. Redirects are not followed.

> **The amount is no longer trusted from the client**, as with Midtrans: without a valid
> `amount_source`, invoice answers 503 `payment_not_configured`, and `client` is refused outside
> `KANCIL_ENV=dev`.

## `POST /api/plugins/xendit/callback` (public)

Register `https://<domain>/api/plugins/xendit/callback` as the **Invoice paid** and
**Invoice expired** webhook URL in the Xendit Dashboard.

0. **Per-IP rate limit** (the connection's peer address, not `X-Forwarded-For`): 300 callbacks per
   minute, and 20 rejected callbacks (bad token) per 5 minutes; exceeding it → **429** `rate_limited`
   with a `Retry-After` header. Per instance (memory); change it through `xendit.Options.Limits`.
1. **Token**: the `X-Callback-Token` header is compared in constant time with `callback_token`.
   Wrong or missing → **401** `invalid_callback_token`; a `pending` row named by its `external_id`
   is marked `callback_check = invalid_signature` (a `paid` row, a final row, or another plugin's
   row is untouched).
2. The body must contain `id` (the invoice id) and `external_id` (the transaction UUID); missing or
   not a UUID → 400 / 404 `transaction_not_found`.
3. **Matching**: `id` must equal `provider_ref` → otherwise **409** `provider_ref_mismatch`.
   `amount` must equal the bill (a whole number; `150000.0` is fine, a fraction is not) and, for a
   paid status, `paid_amount` (when sent) too → otherwise **409** `amount_mismatch`.
4. Xendit status → transaction status (case-insensitive):

| Xendit | Result |
| --- | --- |
| `PAID`, `SETTLED` | `paid` |
| `PENDING` | `pending` |
| `EXPIRED` | `expired` |
| `FAILED` | `failed` |
| other | ignored, a 200 reply |

   **Re-confirmation with Xendit**: Xendit does not sign the body, so for a status that changes the
   transaction (`paid`, `failed`, `expired`) the plugin calls `GET /v2/invoices/{id}` with the secret
   key before marking it. The `external_id` at Xendit must equal this transaction, the `amount` the
   bill, and the Xendit status the one the callback reports; otherwise → **409** `provider_mismatch`
   (also when Xendit answers 404 for that invoice) and the status does not change. Xendit being
   unreachable or answering another 4xx/5xx → **503** `provider_unavailable` with `Retry-After`, so
   Xendit resends. The confirmation is skipped for `pending` callbacks, duplicate/late ones (they
   change nothing), and fake callbacks. It happens outside the database transaction.
5. **Transitions** and idempotency are the same as Midtrans: `pending` → anything; `paid` only to
   `refunded` (an invoice callback does not send refunds, so that does not happen through this
   plugin); `failed`/`expired` are final; duplicate/late/simultaneous callbacks change nothing (the
   row is locked `FOR UPDATE`).
6. Stored: `status`, `callback_check = verified`, `method` (`payment_method/payment_channel`, for
   example `BANK_TRANSFER/BCA`; `invoice` when missing or implausible), `paid_at` (the server time of
   the first `paid`), `message`.

7. **Order status** (when `order_status_field` is set and `amount_source=collection`): after the
   transaction changes to `paid`, `failed`, or `expired`, that field on the order record is written
   with the same status name **through the record update path** (hooks run with `e.system = true`,
   a realtime event is written to the outbox). The write happens inside the callback transaction: if
   it fails, the callback is cancelled and Xendit resends. `pending`/duplicates write nothing; a
   deleted order or a value rejected by validation is only logged.

A successful `200` reply: `{ "ok": true, "status": "paid" }`.

## Current limitations

- Invoice only (not VA/e-wallet/QR directly, and no refunds). The buyer picks the payment method on the invoice page.
- The callback rate limit is per instance (memory), not centralised in the database.
- As with Midtrans: results are only in `_payment_transactions` (not an application collection; a
  collection only gets the status through `order_status_field`), with no read endpoint for the
  application side (a superuser can see them in the admin UI, Plugins → Payment log); `invoice`
  calls Xendit while the database transaction is open.
