# JS hooks

JS hooks are JavaScript or TypeScript files in the `kb_hooks/` folder that add server logic without
recompiling KancilBase. Three things can be registered:

| Function | For |
| --- | --- |
| `onRecordBeforeCreate/Update/Delete`, `onRecordAfterCreate/Update/Delete` | Running code around record operations |
| `routerAdd(method, path, handler, ...middleware)` | Custom HTTP endpoints |
| `cronAdd(name, schedule, handler)` | Scheduled jobs |

The folder is read from `--hooks-dir` / `KANCIL_HOOKS_DIR` (default `./kb_hooks`) and **must exist**
when the server starts; otherwise hooks are inactive. Every `.js` and `.ts` file in it (recursive,
sorted by path) is loaded. TypeScript is transpiled by the esbuild embedded in the binary (the
minimal build without esbuild accepts only `.js`). A file that fails to load does not stop other
files; its error (with the line number) appears in the admin UI **Hooks** page.

In `dev` mode, file changes reload automatically. In `production`, reload by restarting the server
or with `POST /api/admin/hooks/reload` (superuser).

::: warning This is not Node.js
Hooks run in an embedded JavaScript interpreter ([goja](https://github.com/dop251/goja)), not
Node. There is no `require`/`import` of modules, no `fetch`, and no file access. Only the global
functions below exist. Each execution is limited to **5 seconds** (hooks and endpoints) or **60
seconds** (cron); beyond that it is cancelled.
:::

## Record hooks

```js
// kb_hooks/posts.js
onRecordBeforeCreate("posts", (e) => {
  const title = String(e.record.get("title") || "").trim();
  if (title.toLowerCase().includes("spam")) {
    throw new BadRequestError("Title rejected.", { title: { message: "Forbidden word." } });
  }
  e.record.set("title", title);
  if (!e.record.get("status")) e.record.set("status", "draft");
  e.next();                     // REQUIRED in a before hook: without it the operation is cancelled
});

onRecordAfterCreate("posts", (e) => {
  $app.logger().info("new post", e.record.get("title"));
});
```

Collection arguments: `onRecordBeforeCreate("posts", fn)`, several collections
`onRecordBeforeCreate(fn, "posts", "comments")`, or no name (`onRecordBeforeCreate(fn)`) for every
collection.

The `e` object:

| Member | Contents |
| --- | --- |
| `e.record` | `get(name)`, `set(name, value)`, `has(name)`, `toJSON()`, `id`. In `before` create/update: the data about to be stored (you may change it). In `before` delete and every `after`: the full record. |
| `e.original` | The row before the operation (update/delete), or `null` |
| `e.auth` | The logged-in user's record (an object like `e.record`), or `null` (anonymous/superuser) |
| `e.system` | `true` when the server made the change itself (for example confirming an email verification); do not rely on `e.auth` in that case |
| `e.collection` | `{ name, type }` |
| `e.action` | `"create"`, `"update"`, or `"delete"` |
| `e.next()` | Continues to the next hook and, at the end of the chain, to the real operation (`before` hooks only) |

### Before vs after

| | `before*` | `after*` |
| --- | --- | --- |
| When | Inside the operation's transaction | After `COMMIT` |
| Changing data | Yes: change `e.record` and the result is what is stored (re-validated as trusted server code) | Has no effect on the response |
| Failure / `throw` | The operation is cancelled (`ROLLBACK`), the client receives the error | Only logged; the response is still a success |
| `e.next()` | Must be called, otherwise the operation is cancelled (500) | Not used |
| `$app.db()` | Uses the same transaction (rolled back with it) | Uses the pool (already outside the transaction) |
| Good for | Validation, defaults, normalisation, refusing the operation | Notifications, syncing to other systems, auditing |

Order for one `create` request: shape validation → `before` hooks → `INSERT` → the **`create`
rule** is evaluated against the new row → `COMMIT` → `after` hooks. For `update` and `delete` the
rule is evaluated first; `before` hooks only run when the row passes the rule.

Errors with an HTTP status: `throw new BadRequestError(message, data)` (400), `UnauthorizedError`
(401), `ForbiddenError` (403), `NotFoundError` (404), or `ApiError(status, message, data)`. `data`
is sent to the client (for example `{ title: { message: "…" } }` surfaces an error on that
field). Any other exception becomes a generic `500`; the details are only in the server log.

### Hooks vs rules

| | Rules | Hooks |
| --- | --- | --- |
| Answer | "Allowed or not?" | "What happens around this operation?" |
| Form | Declarative expressions compiled to SQL | JavaScript code |
| Effect on queries | Filters `list`/`view` with no code | Does not filter |
| Cost | Computed by the database in the same query | One VM per execution |
| Use for | Permissions (`owner = @request.auth.id`) | Complex validation, derived values, side effects |

Wherever possible **use rules for access** and hooks for data logic. A `before` hook can refuse an
operation, but do not make it the only access guard.

## `$app.db()`

```js
const rows = $app.db().query("SELECT count(*)::int AS n FROM posts WHERE owner = $1", e.auth.id);
const changed = $app.db().exec("UPDATE counters SET n = n + 1 WHERE name = $1", "posts");
```

`query` returns an array of rows (objects), `exec` the number of rows changed. Always use the
placeholders `$1`, `$2`, …, never string concatenation. Each statement runs inside a `SAVEPOINT`:
a SQL error you catch with `try/catch` only cancels that statement; one you do not catch cancels the
whole operation. `$app.db()` can only be called **inside a handler**, not while the file loads.

Deleting or changing records with raw SQL does **not** go through the record path: no rules, hooks,
or realtime events. Use it for tables you own.

## Custom endpoints

```js
routerAdd("GET", "/hello/:name", (e) => {
  return { hello: e.pathParam("name"), by: e.auth ? e.auth.get("email") : null };
}, $apis.requireAuth());
```

```bash
curl -s localhost:8090/hello/budi                                  # 401 {"code":401,"message":"Endpoint ini butuh login.","data":{}}
curl -s localhost:8090/hello/budi -H "Authorization: Bearer $USER_TOKEN"
# {"hello":"budi","by":"ani@example.com"}
```

- Methods: `GET`, `POST`, `PUT`, `PATCH`, `DELETE`. Path parameters are written `:id` or `{id}`.
- Middleware: `$apis.requireAuth()` (must be logged in) or `$apis.requireSuperuser()`. Without
  middleware the endpoint is open to anonymous callers.
- **Reserved** prefixes that cannot be overridden: `/api/collections`, `/api/admin`,
  `/api/realtime`, `/api/files`, `/api/health`, `/api/metrics`, `/api/plugins`, `/_/`. When two
  files register the same method + path, the one loaded first wins and the rest are reported as
  conflicts in the admin UI.
- `e` has `request.method/path/query/header(name)/body()/text()`, `params`, `pathParam(name)`,
  `auth`, `isSuperuser`, and the response senders `e.json(status, data)`, `e.string(status, text)`,
  `e.noContent([status])`, `e.setHeader(name, value)`. Returning a value from the handler is the
  same as `e.json(200, value)`; returning nothing gives `204`. `e.request.body()` answers `400`
  when the body is not JSON.
- The handler runs in **one transaction**: `COMMIT` on success, `ROLLBACK` if it throws.

## Scheduled jobs

```js
cronAdd("count-posts", "* * * * *", (e) => {
  const rows = $app.db().query("SELECT count(*)::int AS n FROM posts");
  console.log("post count:", rows[0].n, "at", e.scheduledAt);
});
```

The schedule is a 5-field cron expression (minute hour day-of-month month day-of-week) in
**UTC**: `*`, numbers, lists (`1,15`), ranges (`8-17`), steps (`*/15`), and the macros `@hourly`,
`@daily`, `@weekly`, `@monthly`, `@yearly`. `e` has `name` and `scheduledAt` (ISO, UTC). The
handler runs in a transaction (at most 60 seconds), so `$app.db()` is `COMMIT`ted on success and
`ROLLBACK`ed on failure. With several instances, one schedule is executed **once** (claimed in the
`_cron_runs` table), and a slow job never overlaps itself. The run history is in the admin UI
**Hooks** page, where you can also run a job now. Job names starting with `plugin:` are reserved
for plugins.

## Logs and debugging

`console.log/info/warn/error/debug` and `$app.logger().info(…)` write to the server log (with the
hook file name) and to the per-hook execution log: time, duration, status (`ok`, `error`,
`timeout`), message, stack, and whether the transaction was rolled back. See the admin UI
**Hooks** page or `GET /api/admin/hooks/logs`.
