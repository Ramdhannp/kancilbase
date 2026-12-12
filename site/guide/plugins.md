# Plugins

A plugin is Go code that is **compiled into the KancilBase binary** and adds record hooks,
endpoints (`/api/plugins/<name>/…`), and scheduled jobs. Unlike [JS hooks](/guide/hooks), plugins
are not loaded from a folder at runtime: installing one happens at build time, while
**enabling** and configuring it happens at runtime.

KancilBase ships three official plugins. All of them are **disabled** until you enable them:

| Plugin | For | Page |
| --- | --- | --- |
| `midtrans` | Payments through Midtrans Snap | [Midtrans plugin](/reference/plugin-midtrans) |
| `xendit` | Payments through Xendit Invoice | [Xendit plugin](/reference/plugin-xendit) |
| `otp-whatsapp` | Send and verify OTPs over WhatsApp (Fonnte, Wablas, Twilio) | [WhatsApp OTP plugin](/reference/plugin-otp-whatsapp) |

## Enabling and configuring

Use the admin UI (**Plugins**) or the admin API:

```bash
curl -s $B/api/admin/plugins -H "$H1"                                   # list, status, settings schema
curl -s -X PATCH $B/api/admin/plugins/midtrans -H "$H1" -H "$H2" -d '{"enabled": true}'
curl -s -X PATCH $B/api/admin/plugins/midtrans/config -H "$H1" -H "$H2" \
  -d '{"config": {"amount_source": "collection", "order_collection": "orders", "order_amount_field": "total"}}'
```

A disabled plugin's endpoints answer `404`. An enabled plugin whose settings are incomplete
answers `503` `plugin_not_configured`, without naming any value:

```text
POST /api/plugins/midtrans/checkout → 503 {"code":503,"message":"Plugin Midtrans belum dikonfigurasi.","data":{"code":"plugin_not_configured"}}
```

### Secrets come only from the environment

Settings are read from the environment first, using the pattern `KANCIL_PLUGIN_<NAME>_<KEY>`:

```bash
export KANCIL_PLUGIN_MIDTRANS_SERVER_KEY=SB-Mid-server-xxxxxxxx
export KANCIL_PLUGIN_XENDIT_SECRET_KEY=xnd_development_xxxxxxxx
export KANCIL_PLUGIN_XENDIT_CALLBACK_TOKEN=token-from-the-dashboard
export KANCIL_PLUGIN_OTP_WHATSAPP_API_KEY=key-from-the-provider-dashboard
```

Settings marked **secret** (API keys, callback tokens) are **never** stored in the database and are
refused by `PATCH …/config` (`400` `secret_must_be_env`); only non-secret settings (mode, order
collection, template, and so on) may be set through the admin UI or API. This differs from the
OAuth2 client secret, which is stored in the database (see [Auth](/guide/auth#security-notes)).

## Payments (Midtrans and Xendit)

The flow is the same for both plugins:

1. Create an orders collection (for example `orders`) with a `number` field holding the amount in rupiah.
2. Set `amount_source = collection`, `order_collection`, and `order_amount_field`. With
   `collection`, the **server reads the amount from the order record**, never from the client. The
   `client` mode (amount taken from the request) is only allowed when `KANCIL_ENV=dev`.
3. A logged-in client calls `POST /api/plugins/midtrans/checkout` (or
   `POST /api/plugins/xendit/invoice`) with `{ "order_id": "<order record id>" }`. The order is read
   **as the caller**, under the orders collection's `view` rule.
4. The `201` response contains the payment link (`redirect_url` / `invoice_url`). Send the user there.
5. Register the callback in the provider's dashboard: `https://<domain>/api/plugins/midtrans/callback`
   or `…/xendit/callback`. The callback is verified (Midtrans signature, Xendit callback token)
   before the transaction status and, when `order_status_field` is set, the order status are updated.

Every transaction is recorded in `_payment_transactions` and shown in the admin UI under
**Plugins → Payment log**. Error codes, amount limits, and current limitations are on each plugin's page.

## WhatsApp OTP

`POST /api/plugins/otp-whatsapp/send` sends a code to a phone number, and
`POST /api/plugins/otp-whatsapp/verify` verifies it. The plugin only **proves ownership of the
number**: it does not create accounts or login tokens. Combine it with [JS hooks](/guide/hooks) or
your own application code if you want to turn it into a login. Provider details, rate limits, and
error codes are on the [WhatsApp OTP plugin](/reference/plugin-otp-whatsapp) page.

## Writing your own plugin

A Go plugin can register record hooks, endpoints, jobs, and a settings schema. The guide is
[Writing Go plugins](/reference/plugin-authoring) (with the `slugartikel` example) and
[Plugin hooks](/reference/plugin-hooks). Because plugins are compiled into the binary, using your
own means building your own binary from source.
