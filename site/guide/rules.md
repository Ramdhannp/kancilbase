# Access rules

Every collection has five rules, one per operation: `list`, `view`, `create`, `update`, `delete`.
A rule is a small expression that decides **who may do what to which record**. KancilBase does
not use PostgreSQL RLS: rules are compiled to parameterised `WHERE` fragments that are merged into
the CRUD query, so access control and filtering are computed by the database in a single query.

## Three states of a rule

| Rule | Meaning |
| --- | --- |
| empty (`null`) | Superusers only. This is the state of a new collection. |
| `@public` | Anyone, including anonymous callers. |
| expression | Allowed when the expression is true for the caller (and for the record concerned). |

Superusers always pass. An invalid rule (for example one that refers to a deleted field)
**always denies** and is logged by the server; it never opens access.

## Syntax

```text
status = "published" || (owner = @request.auth.id && views >= 10)
```

| Element | Form |
| --- | --- |
| Comparison | `=`, `!=`, `>`, `>=`, `<`, `<=`, `~` (contains, case-insensitive), `!~` |
| "Any" comparison | `?=`, `?!=`, `?>`, `?>=`, `?<`, `?<=`, `?~`, `?!~`: true when **some element** matches (for arrays/json) |
| Combining | `&&` (and), `\|\|` (or), parentheses `( … )` |
| Values | strings `'…'` or `"…"` (escapes `\'`, `\"`, `\\`), numbers, `true`, `false`, `null` |
| Fields | a field name; through relations with dots: `owner.team = "a"` |
| `@public` | always true |

Limits: 4096 characters, 32 levels of nested parentheses, 64 conditions. At least one side of a
comparison must be a field or a variable.

### Variables

| Variable | Contents |
| --- | --- |
| `@request.auth.id`, `@request.auth.<field>` | The logged-in user's record (for example `@request.auth.verified`). For anonymous callers `@request.auth.id` is `""`. |
| `@request.body.<field>` | The request body (for `create` and `update`). |
| `@request.query.<name>` | A query parameter of the request. |
| `@now`, `@todayStart`, `@todayEnd`, `@year`, `@month` | Server time (UTC). `@now`, `@todayStart` and `@todayEnd` accept an offset: `@now-7d`, `@now+2h` (units `s`, `m`, `h`, `d`, `w`, `y`). |

### Common recipes

```text
@request.auth.id != ""                                  # any logged-in user
owner = @request.auth.id                                # the record's owner
status = "published" || owner = @request.auth.id        # the public reads published ones, the owner reads everything
@request.auth.verified = true                           # verified accounts only
@request.body.owner = @request.auth.id                  # create: only on your own behalf
created_at > @now-7d                                    # only the last 7 days
```

## When a rule is evaluated

- **`list`** and **`view`**: the rule becomes a filter. Records that do not pass are absent from
  `list` (the response is still `200`, with a shorter list), and `view` answers `404`.
- **`create`**: the new record is `INSERT`ed inside a transaction, then the rule is evaluated
  against its row. A failure means `ROLLBACK`: nothing is stored. `@request.body.*` holds the
  original body.
- **`update`**: the rule is evaluated against the record **before** the change; `@request.body.*`
  holds the new values, so a rule can restrict changes (for example forbid changing `owner`).
- **`delete`**: evaluated against the record about to be deleted.

Rules and [JS hooks](/guide/hooks) play different roles: rules answer "allowed or not", hooks
change or validate data. For `create`, a `before` hook runs **before** the rule is evaluated; for
`update` and `delete`, a `before` hook only runs once the row has passed the rule.

## Status codes

KancilBase tells "must log in", "not allowed", and "does not exist" apart without leaking the
existence of records the caller may not see:

| Situation | Status |
| --- | --- |
| Not logged in (or token invalid/expired) while the rule depends on `@request.auth` | `401` |
| `list` | always `200` (records that do not pass are silently filtered out) |
| `view`, `update`, `delete` on a record the caller **may not see** (or that does not exist) | `404` |
| `update`, `delete` on a record the caller may see, but the rule refuses the operation | `403` |
| `create` refused by the rule | `403` |
| `delete` of a record still referenced by another relation | `409` |

The error body is always `{"code": <status>, "message": "…", "data": {…}}`, for example
`{"code":403,"message":"Rule menolak akses.","data":{}}` (the `message` text is Indonesian). A
`401` response carries the header `WWW-Authenticate: Bearer`, and an expired token is answered
`401` even for `@public` rules.

A real example on a collection with the rule `create = @request.auth.id != "" && @request.body.owner = @request.auth.id`:

```text
anonymous                       → 401
logged in, owner = own id       → 200 (record created)
logged in, owner = someone else → 403 (nothing is stored)
```

## Setting and testing rules

```bash
# Save (only the operations you send change; null empties a rule)
curl -s -X PATCH $B/api/admin/collections/posts/rules -H "$H1" -H "$H2" -d '{
  "rules": {
    "list":   "status = \"published\" || owner = @request.auth.id",
    "view":   "status = \"published\" || owner = @request.auth.id",
    "create": "@request.auth.id != \"\"",
    "update": "owner = @request.auth.id",
    "delete": "owner = @request.auth.id"
  },
  "reason": "open public read access"
}'
```

- A bad rule is answered `400` with its position: `data["rules.view"] = {"message": "Field “titel” tidak ada di posts.", "pos": 0}`.
- `POST …/rules/validate` checks rules without saving them (always `200`, one result per operation).
  It only checks syntax and fields; a "never passes" warning can appear for rules that depend on
  `@request.body`, because the body is unknown during validation. Confirm the real behaviour with
  the simulation below.
- `POST …/rules/simulate` answers the status a given caller (anonymous, a user, or a superuser)
  would receive, with the decision steps, using real data and changing nothing.
- Every rule change is recorded (who, when, before/after, reason) and written to the `…_rules.sql`
  migration file; the history is at `GET …/rules/history`. Rules may be changed even while the
  production schema is locked.

The admin UI provides a rule editor, an **Access Tester** (the simulation above), and an API Explorer.

## Things to watch for

- **`hidden` fields** may be used in rules for REST, but such a collection cannot be broadcast to
  regular users through [realtime](/guide/realtime) (subscriptions are refused with `403`
  `realtime_hidden_rule`).
- **`?filter=` does not bypass rules**: the client's filter is combined with the rule (`AND`), so
  a caller can only narrow results they may already see.
- **Never concatenate user input into a filter string.** From the SDK use `pb.filter()`
  ([JS SDK](/guide/sdk)); from other code, escape quotes and `\`.
