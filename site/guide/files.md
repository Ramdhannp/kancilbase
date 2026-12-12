# Files and storage

Files are used through fields of type `file`. The flow has two steps: **upload** the file (its
status is `pending`), then **attach its id** to a record (its status becomes `attached`). Files
that are never attached are cleaned up automatically (`files.orphan_ttl_hours`, 24 hours by default).

```bash
# A file field on the posts collection (admin)
curl -s -X POST $B/api/admin/collections/posts/fields -H "$H1" -H "$H2" \
  -d '{"name":"cover","type":"file","mimeTypes":["image/*"],"maxSizeMB":1}'

# 1) Upload (login required; the multipart part is named "file")
curl -s -X POST "$B/api/files?collection=posts&field=cover" -H "Authorization: Bearer $USER_TOKEN" -F file=@photo.png
# {"id":"2f2c4ce9-…","name":"photo.png","mimeType":"image/png","size":70,"sha256":"…","status":"pending",
#  "collection":"posts","field":"cover","public":false,"createdAt":"…"}

# 2) Attach its id to a record
curl -s -X POST $B/api/collections/posts/records -H "Authorization: Bearer $USER_TOKEN" -H "$H2" \
  -d '{"title":"With a cover","cover":"2f2c4ce9-…"}'
# {"cover":"2f2c4ce9-…","title":"With a cover", …}

# 3) A short-lived signed URL (5 minutes)
curl -s $B/api/files/2f2c4ce9-…/url -H "Authorization: Bearer $USER_TOKEN"
# {"url":"http://…/api/files/2f2c4ce9-…?token=…","token":"…","expiresIn":300,"expiresAt":"…","public":false}
```

- The file type is determined from its **content** (not the name or a client header). A type not in
  `mimeTypes` is answered `415` (`data.code = mime_not_allowed`, `data.detected`, `data.allowed`);
  exceeding the size limit gives `413`.
- A user may hold at most 10 `pending` files at once and upload 30 times per minute per instance
  (`429`). Superusers are exempt from the `pending` quota, but not from the per-minute limit.
- Without a token a private file is answered `401`; with a token whose access fails the owning
  record's `view` rule, `404`.
- From the [JS SDK](/guide/sdk): `pb.files.upload()`, `pb.files.getUrl()`, `pb.files.delete()`.

## Storage drivers

The driver is chosen for **new uploads** in the admin UI (**Settings → Storage**) or through
`PATCH /api/admin/settings/storage`. Existing files keep being served by the driver recorded on
their row, so changing the driver does not move files that already exist (there is no
cross-driver migration tool yet).

| Driver | Good for | Trade-offs |
| --- | --- | --- |
| `local` (default) | One server, development, a single VPS | Files live on the server's disk (`--storage-dir` / `KANCIL_STORAGE_DIR`, default `./kb_storage`). Cannot be shared by several instances unless that folder is a shared volume. Database backups do **not** include the files. |
| `s3` | Production, several instances, large files | Any common S3 service (AWS S3, Cloudflare R2, and so on — anything compatible with the S3 API). Instances stay stateless; downloads redirect (`302`) to a short-lived S3 URL. Needs a bucket and credentials; file backups are handled on the provider side. |
| `postgres` | Small files, a single backup source | File contents are stored in the database: backup and restore stay simple, but database size, backups and restore time grow with them. Default limit 5 MB per file (`postgresMaxSizeMB`, maximum 100). |

Non-secret S3 settings are stored in the database; **credentials come only from the environment**:
`KANCIL_S3_ACCESS_KEY` and `KANCIL_S3_SECRET_KEY`.

```bash
curl -s -X PATCH $B/api/admin/settings/storage -H "$H1" -H "$H2" -d '{
  "driver": "s3",
  "s3": { "endpoint": "https://s3.ap-southeast-1.amazonaws.com", "region": "ap-southeast-1",
          "bucket": "app-files", "prefix": "prod/", "pathStyle": false }
}'
```

`endpoint` is a URL without a path. Choosing `s3` first tests the connection and the bucket and is
refused when the credentials or the bucket cannot be used. For providers that use path-style
addressing (common with self-hosted S3-compatible services), set `"pathStyle": true`. The global
size limit is `maxSizeMB` (1–100); a field with a larger limit is capped to that number.

Signed URLs use an HMAC key: set `KANCIL_FILE_SECRET` so it is the same on every instance (when
empty, the key is derived from the shared JWT secret stored in the database, so all instances still
use the same key).

## `file` field options

| Option | Default | Description |
|---|---|---|
| `maxSizeMB` | 5 | Size limit per file (maximum 100). |
| `mimeTypes` | all | Whitelist of types detected from the content (`image/*`, `application/pdf`, …). |
| `public` | `false` | A file that is already attached may be downloaded **without a token**. See below. |
| `maxFiles` | 1 | Maximum number of files (1–99). More than 1 makes a multi-file field. See below. |

Options are changed through `PATCH /api/admin/collections/{id}/fields/{field}` (send the complete
field definition) or a migration file; `public` is also written in the migration metadata. Changing
`public` updates the flag of existing files in the same transaction, in both directions (`pending`
and `attached` files). `public` only applies to `file` fields and is dropped for other types.

## Multi-file fields (`maxFiles > 1`)

A field with `maxFiles > 1` **has no column** in the record table. Its list of files is stored in
order in `_record_files` (`position` 0, 1, 2, …); `maxFiles = 1` (the default) keeps the file id in
the record column. `maxFiles` is normalised: `1` is not written to the metadata, and types other
than `file` drop it.

- **Writing**: `POST`/`PATCH` on a record accept an **array of file ids** returned by uploads, for
  example `{"photos": ["<id1>", "<id2>"]}`. Array order is stored order. A `PATCH` that does not
  mention the field leaves the list unchanged; `[]` or `null` empties it. Every attachment is
  checked in the same transaction as the record (like a single field): the uploader (superusers
  are exempt and recorded), the target collection/field, status `pending`, not expired. A file
  that disappears from the list becomes `pending_delete`; those that remain are untouched.
- **Reading**: the response contains an ordered array of file ids (always an array, `[]` when
  empty). `?fields=` works like any other field. A realtime event snapshot carries only that array of ids.
- **Limits**: more than `maxFiles` files, duplicate ids, ids that are not UUIDs, or a shape other
  than an array → `400` with a per-field message. A `required` field rejects an empty list.
- **Deleting the record**: all its files are marked `pending_delete` in the same transaction.
- **`DELETE /api/files/{id}`** detaches one file from the list (the others stay, order preserved).
  The remaining list is computed inside the update transaction after the row is locked, so two
  simultaneous deletions do not overwrite each other.
- **Filter and sort**: a multi-file field is not a column, so it cannot be used in `filter`, rules,
  or `sort` (`400` with a clear message).
- **Changing `maxFiles`**: between values above 1 only the metadata changes (allowed even with data;
  lowering the limit does not trim existing lists, the new limit applies to later writes). Moving
  between 1 and more than 1 is **refused (`400`, field `maxFiles`) when any record already holds
  files in that field**: the value lives in a different place and converting data is out of scope,
  so empty the field or create a new one. Without data, the move only drops or adds an empty
  column, and is written as DDL in the migration file.
- Renaming or deleting the field moves or detaches its list in `_record_files` in the same transaction.

## Access to `GET /api/files/{id}`

1. A **public** file that is `attached`: no token at all. The response carries an `ETag` (SHA-256
   of the content) and `Cache-Control: public, max-age=3600`; a matching `If-None-Match` gets
   `304`, and `Range` is supported. A public file that is not yet attached, or has been detached
   or deleted, is not accessible to anyone.
2. `?token=` from `GET /api/files/{id}/url` (a short-lived signed URL).
3. The `Authorization` header: the owning record's `view` rule is evaluated on every request. A
   private file is answered with `Cache-Control: private, no-cache` (always revalidated, can still
   be `304` after passing the access check), and no access means `404`, the same as a file that
   does not exist.

SVG, HTML, XML, and other active types are **always downloaded** (`Content-Disposition: attachment`)
even when public, and every file response carries `X-Content-Type-Options: nosniff` and a CSP
`sandbox`, so an upload cannot run script on the API origin. The S3 driver redirects (`302`) to a
short-lived S3 URL.

## Deleting a file: `DELETE /api/files/{id}`

`204` on success. The physical content is removed by the cleaner (a periodic job) **after** the
database change is COMMITted.

| File state | Who may | Otherwise |
|---|---|---|
| `pending` | the uploader, or a superuser | `404` |
| `attached` | access to the owning record: its `view` rule passes **and** its `update` rule passes | no `view` → `404`; `view` passes but `update` is refused → `403` |
| `attached` with no owning record (collection/field already deleted) | the uploader, or a superuser | `404` |

- Not logged in → `401`. Already deleted or being deleted → `404`.
- For an `attached` file, deletion is a **record update** that empties that field (for a multi-file
  field: removes that file from the list): the file is detached from the record and marked
  `pending_delete` in one transaction, the `update` hook runs, and a realtime `update` event is sent
  for the owning record. A realtime snapshot carries only the file id (or `null`), never a URL.
- A `required` field cannot be emptied this way (`400`; for a multi-file field: the last file
  cannot be detached): replace the file through a record update.
- Every deletion is recorded in `_logs` as `file.delete` with the actor.
