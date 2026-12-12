# Collections and fields

A collection is an ordinary PostgreSQL table managed by KancilBase: you define it through the
admin UI or the admin API, KancilBase runs the DDL, records the metadata in `_collections`, and
writes a **migration file** so the change can be reviewed and applied in other environments.

The examples on this page use `$B` (the server address) and the admin headers:

```bash
B=http://localhost:8090
H1="Authorization: Bearer $TOKEN"; H2='Content-Type: application/json'
```

## Collection types

| Type | Contents |
| --- | --- |
| `base` | A plain data table. Built-in fields: `id`, `created_at`, `updated_at`. |
| `auth` | Accounts for your app's users. Adds `email`, `password_hash` (hidden), `verified`, `name`. See [Auth](/guide/auth). |

A `users` collection (type `auth`) exists from the first install. Collection names use lowercase
letters, digits and `_`, start with a letter, and are at most 63 characters. The `_` prefix is
reserved for system collections (`_logs`, `_files`, `_superusers`, …), which cannot be created or
reached through the records API.

```bash
curl -s -X POST $B/api/admin/collections -H "$H1" -H "$H2" -d '{"name":"posts"}'
curl -s -X POST $B/api/admin/collections -H "$H1" -H "$H2" -d '{"name":"members","type":"auth"}'
```

A new collection is **locked**: every [rule](/guide/rules) is empty and only superusers can
access it. Sending `rules` when creating a collection is rejected; set rules afterwards.

## Field types

| Type | PostgreSQL column | Notes |
| --- | --- | --- |
| `text` | `text` | |
| `number` | `double precision` | |
| `bool` | `boolean NOT NULL DEFAULT false` | Always has a value, so `required` does not apply. |
| `date` | `timestamptz` | Sent and read as an RFC 3339 string. |
| `json` | `jsonb` | Supports `=`, `!=`, `~`, `!~` and the `?` variants in filters. |
| `relation` | `uuid REFERENCES <target>(id)` | Requires `relationTo`. See [Relations](#relations). |
| `select` | `text` | Requires `options` (a list of choices, no duplicates). |
| `file` | `text` (file id) | Options `maxSizeMB`, `mimeTypes`, `public`, `maxFiles`. See [Files](/guide/files). |

Common options: `required`, and `hidden` (the field is never sent to clients, never appears in
realtime events, and cannot be used for `sort`). Field names follow the same rules as collection
names. `id`, `created_at`, `updated_at`, `collection_id`, and `expand` are reserved.

```bash
curl -s -X POST $B/api/admin/collections/posts/fields -H "$H1" -H "$H2" \
  -d '{"name":"title","type":"text","required":true}'
curl -s -X POST $B/api/admin/collections/posts/fields -H "$H1" -H "$H2" \
  -d '{"name":"status","type":"select","options":["draft","published"]}'
curl -s -X POST $B/api/admin/collections/posts/fields -H "$H1" -H "$H2" \
  -d '{"name":"owner","type":"relation","relationTo":"users"}'
```

To change a field use `PATCH /api/admin/collections/{id}/fields/{field}` with the **complete
definition** after the change (including the new name when renaming); to remove it use
`DELETE …/fields/{field}`. A type can only change to a type it converts to safely:

| From | May become |
| --- | --- |
| `text` | `number`, `bool`, `date`, `json`, `select` |
| `number` | `text`, `json` |
| `bool` | `text`, `number` |
| `date`, `select`, `json` | `text` |
| `relation`, `file` | cannot be changed |

Values that fail to convert are reported first (row count and samples), before any DDL runs.

## Relations

A `relation` field is a real foreign key. Deleting a record that other records still reference is
answered with `409`. In a record the value is the target record's id; include the full target
with `expand`:

```bash
curl -s "$B/api/collections/posts/records?expand=owner" -H "Authorization: Bearer $USER_TOKEN"
```

- `expand=owner.team,comments` follows chains of relations (at most 6 levels and 20 paths per request).
- Back-relations are written `<collection>_via_<field>`, for example `comments_via_post`.
- A target record is only embedded when the caller **may view it** under the target collection's
  `view` rule; otherwise `expand` is empty, with no error.

## Safe changes: dry run and confirmation

Every schema endpoint accepts `?dryRun=true`: the response contains the `sql` that *would* run
and changes nothing.

```bash
curl -s -X DELETE "$B/api/admin/collections/posts/fields/title?dryRun=true" -H "$H1"
# {"sql":["ALTER TABLE \"posts\" DROP COLUMN \"title\""],"dryRun":true,
#  "warnings":["Nilai field ini di 1 record hilang dan tidak bisa dipulihkan."],
#  "destructive":true,"confirmWord":"posts", …}
```

A change that destroys data (dropping a field or a collection, and so on) is refused with `409`
`confirmation_required` until you repeat it with `?confirm=<confirmation word>` (or the
`X-Kancil-Confirm` header); the confirmation word is the collection name.

## Migration files

In `dev` mode every schema change is written as a file in `./migrations`:

```text
migrations/
  1797057650_create_posts.sql
  1797057651_posts_fields.sql
  1797057652_posts_rules.sql
```

Each file holds the DDL, a `-- kancil:down` section that reverses it when possible, and the
before/after `_collections` metadata. Commit this folder to your repository. The commands:

```bash
kancil migrate status          # list files: applied, pending, or changed
kancil migrate up              # apply pending files (needs DATABASE_URL)
kancil migrate down --yes      # roll back one migration (without --yes it is only a dry run)
kancil migrate snapshot        # write the difference between the database and the files as a new file
```

`migrate up` uses an advisory lock and checksums; a file whose content changed after it was
applied is flagged as changed in `migrate status`. Destructive files need `--yes` or
`--confirm <file-name>`.

## From dev to production

1. Change the schema in a `dev` environment (admin UI or API). Migration files are written.
2. Commit the `migrations/` folder together with your code.
3. On deploy, run `kancil migrate up` **before** the new server takes traffic.

With `KANCIL_ENV=production`, collection and field changes from the admin UI/API are **refused**
(`403` `schema_locked`) by default, so the production schema only changes through reviewed
migrations. Rules can still be changed (and are audited). Unlocking the production schema must be
acknowledged explicitly and should be followed by `kancil migrate snapshot`; see
[Docker and deployment](/production/docker) for the deploy flow.
