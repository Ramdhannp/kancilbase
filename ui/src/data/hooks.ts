// Data tiruan halaman JS Hooks. Nanti diganti GET /api/admin/hooks (isi folder kb_hooks/
// yang dimuat runtime goja) dan GET /api/admin/hooks/executions (log eksekusi terbaru).

export const HOOKS_DIR = "./kb_hooks";

export type RecordEvent =
  | "onRecordBeforeCreate"
  | "onRecordAfterCreate"
  | "onRecordBeforeUpdate"
  | "onRecordAfterUpdate"
  | "onRecordBeforeDelete"
  | "onRecordAfterDelete";

export const RECORD_EVENTS: RecordEvent[] = [
  "onRecordBeforeCreate",
  "onRecordAfterCreate",
  "onRecordBeforeUpdate",
  "onRecordAfterUpdate",
  "onRecordBeforeDelete",
  "onRecordAfterDelete",
];

export type HttpMethod = "GET" | "POST" | "PATCH" | "PUT" | "DELETE";

/** Middleware akses route: public (tanpa middleware), $apis.requireAuth(), $apis.requireSuperuser(). */
export type RouteAuth = "public" | "auth" | "superuser";

export type HookRegistration =
  | { kind: "record"; event: RecordEvent; collection: string; line: number }
  | { kind: "route"; method: HttpMethod; path: string; line: number; auth?: RouteAuth }
  | { kind: "cron"; name: string; schedule: string; line: number };

export type HookKind = HookRegistration["kind"];

export interface HookFile {
  /** Path relatif terhadap kb_hooks/, mis. posts.js */
  path: string;
  language: "js" | "ts";
  status: "loaded" | "error";
  /** Pesan kompilasi/muat bila status error (file lain tetap jalan). */
  error?: { message: string; line: number; column: number };
  loadedAt: string;
  sizeBytes: number;
  registrations: HookRegistration[];
  source: string;
}

export type ExecutionStatus = "ok" | "error" | "timeout" | "skipped";

export interface HookExecution {
  id: string;
  at: string;
  file: string;
  /** Mis. "onRecordBeforeCreate posts", "GET /api/health-check", "cron cleanup". */
  target: string;
  kind: HookKind;
  status: ExecutionStatus;
  durationMs: number;
  /** Ringkasan pesan: error, alasan skipped (pre-check rule gagal), dsb. */
  message?: string;
  /** Hook before* yang gagal membuat transaksi di-ROLLBACK. */
  rolledBack?: boolean;
  /** Id request (header X-Request-Id) untuk mencocokkan dengan log HTTP. */
  requestId?: string;
  /** Record yang memicu hook data. */
  recordId?: string;
  /** Pemanggil: "anon", "users:<id>", "superuser", "cron". */
  actor?: string;
  /** Stack trace JavaScript bila error. */
  stack?: string;
  /** Keluaran console.log / $app.logger() selama eksekusi. */
  output?: string[];
}

export interface HooksRuntime {
  env: "dev" | "production";
  hotReload: boolean;
  timeoutMs: number;
  /** VM goja dibuat saat dibutuhkan (lazy), maksimal sebanyak ini. */
  poolMax: number;
  poolActive: number;
  esbuild: string;
}

export const hooksRuntime: HooksRuntime = {
  env: "dev",
  hotReload: true,
  timeoutMs: 5000,
  poolMax: 8,
  poolActive: 2,
  esbuild: "0.25 (embedded)",
};

/** Satu siklus muat ulang dari watcher (polling folder, debounce 300 ms; hanya mode dev). */
export interface ReloadEvent {
  id: string;
  at: string;
  /** "watcher" = file disimpan, "manual" = tombol Muat ulang, "startup" = server start. */
  trigger: "watcher" | "manual" | "startup";
  /** File yang berubah dan memicu muat ulang (kosong untuk manual/startup). */
  changed: string[];
  status: "ok" | "partial" | "error";
  durationMs: number;
  loaded: number;
  failed: string[];
}

/** Watcher membuat VM baru di belakang; VM lama selesai melayani request yang sedang jalan dulu. */
export const reloadEvents: ReloadEvent[] = [
  { id: "rl_4", at: "2026-12-07T04:20:51.000Z", trigger: "watcher", changed: ["orders.ts"], status: "partial", durationMs: 38, loaded: 5, failed: ["orders.ts"] },
  { id: "rl_3", at: "2026-12-07T04:12:09.000Z", trigger: "watcher", changed: ["audit.js", "posts.js"], status: "ok", durationMs: 41, loaded: 5, failed: [] },
  { id: "rl_2", at: "2026-12-07T03:58:30.000Z", trigger: "manual", changed: [], status: "ok", durationMs: 44, loaded: 5, failed: [] },
  { id: "rl_1", at: "2026-12-07T01:00:02.000Z", trigger: "startup", changed: [], status: "ok", durationMs: 63, loaded: 5, failed: [] },
];

// Urutan muat: path terurut alfabet; hook untuk event yang sama dijalankan sesuai urutan itu,
// lalu urutan pendaftaran di dalam file.
export const hookFiles: HookFile[] = [
  {
    path: "audit.js",
    language: "js",
    status: "loaded",
    loadedAt: "2026-12-07T04:12:09.000Z",
    sizeBytes: 731,
    registrations: [
      { kind: "record", event: "onRecordAfterCreate", collection: "posts", line: 3 },
      { kind: "record", event: "onRecordAfterDelete", collection: "posts", line: 8 },
      { kind: "record", event: "onRecordAfterCreate", collection: "comments", line: 13 },
      { kind: "record", event: "onRecordBeforeUpdate", collection: "users", line: 18 },
    ],
    source: `// Catatan aktivitas untuk dashboard admin.

onRecordAfterCreate("posts", (e) => {
  $app.logger().info("post dibuat", "id", e.record.id)
  e.next()
})

onRecordAfterDelete("posts", (e) => {
  $app.logger().warn("post dihapus", "id", e.record.id, "oleh", e.auth?.id)
  e.next()
})

onRecordAfterCreate("comments", (e) => {
  $app.logger().info("komentar baru", "post", e.record.get("post"))
  e.next()
})

onRecordBeforeUpdate("users", (e) => {
  // Email hanya boleh diubah lewat alur verifikasi.
  if (e.record.get("email") !== e.record.original().get("email")) {
    throw new BadRequestError("Ubah email lewat menu verifikasi.")
  }
  e.next()
})
`,
  },
  {
    path: "posts.js",
    language: "js",
    status: "loaded",
    loadedAt: "2026-12-07T04:12:09.000Z",
    sizeBytes: 1184,
    registrations: [
      { kind: "record", event: "onRecordBeforeCreate", collection: "posts", line: 3 },
      { kind: "record", event: "onRecordAfterUpdate", collection: "posts", line: 18 },
    ],
    source: `// Slug otomatis + catatan audit di transaksi yang sama dengan INSERT.

onRecordBeforeCreate("posts", (e) => {
  if (!e.record.get("slug")) {
    const slug = e.record.get("title").toLowerCase().trim().replace(/[^a-z0-9]+/g, "-")
    e.record.set("slug", slug)
  }

  // $app.db() di hook before* ikut transaksi: batal bila rule create gagal.
  $app.db().exec(
    "INSERT INTO post_audit (post_id, action) VALUES ($1, 'create')",
    e.record.id,
  )
  e.next()
})

// Efek samping eksternal di after*: hanya jalan bila data benar-benar tersimpan.
onRecordAfterUpdate("posts", (e) => {
  if (e.record.get("status") === "published") {
    $app.mail().send({
      to: e.record.expand("author").get("email"),
      subject: "Artikel kamu sudah terbit",
    })
  }
  e.next()
})
`,
  },
  {
    path: "routes/health.ts",
    language: "ts",
    status: "loaded",
    loadedAt: "2026-12-07T04:12:09.000Z",
    sizeBytes: 612,
    registrations: [
      { kind: "route", method: "GET", path: "/api/health-check", line: 3, auth: "public" },
      { kind: "route", method: "POST", path: "/api/contact", line: 10, auth: "public" },
      { kind: "route", method: "GET", path: "/api/stats/:collection", line: 19, auth: "superuser" },
    ],
    source: `// Endpoint kustom. TypeScript dikompilasi esbuild yang di-embed.

routerAdd("GET", "/api/health-check", (c) => {
  const row = $app.db().one("SELECT count(*)::int AS n FROM posts")
  return c.json(200, { ok: true, posts: row.n })
})

type ContactBody = { name: string; message: string }

routerAdd("POST", "/api/contact", (c) => {
  const body = c.body<ContactBody>()
  if (!body.message) {
    return c.json(400, { message: "Pesan wajib diisi." })
  }
  $app.db().exec("INSERT INTO messages (name, message) VALUES ($1, $2)", body.name, body.message)
  return c.json(201, { ok: true })
})

routerAdd("GET", "/api/stats/:collection", (c) => {
  const name = c.pathParam("collection")
  return c.json(200, { total: $app.count(name) })
}, $apis.requireSuperuser())
`,
  },
  {
    path: "jobs.js",
    language: "js",
    status: "loaded",
    loadedAt: "2026-12-07T04:12:09.000Z",
    sizeBytes: 802,
    registrations: [
      { kind: "cron", name: "cleanup", schedule: "0 3 * * *", line: 3 },
      { kind: "cron", name: "digest", schedule: "*/15 * * * 1-5", line: 11 },
      { kind: "cron", name: "weekly-report", schedule: "0 25 * * 1", line: 15 },
    ],
    source: `// Job harian: hapus draft kosong yang lebih tua dari 30 hari.

cronAdd("cleanup", "0 3 * * *", () => {
  const res = $app.db().exec(
    "DELETE FROM posts WHERE status = 'draft' AND title = '' AND created_at < now() - interval '30 days'",
  )
  console.log("draft dihapus:", res.rowsAffected)
})

// Ringkasan aktivitas tiap 15 menit, Senin sampai Jumat.
cronAdd("digest", "*/15 * * * 1-5", () => {
  $app.logger().info("digest", "posts", $app.count("posts"))
})

cronAdd("weekly-report", "0 25 * * 1", () => {
  $app.mail().send({ to: "tim@contoh.id", subject: "Laporan mingguan" })
})
`,
  },
  {
    path: "routes/legacy.js",
    language: "js",
    status: "loaded",
    loadedAt: "2026-12-07T04:12:09.000Z",
    sizeBytes: 388,
    registrations: [
      { kind: "route", method: "GET", path: "/api/health-check", line: 3, auth: "public" },
      { kind: "route", method: "POST", path: "/api/collections/posts/records", line: 7, auth: "auth" },
    ],
    source: `// Sisa dari versi lama; tunggu dihapus.

routerAdd("GET", "/api/health-check", (c) => {
  return c.string(200, "ok")
})

routerAdd("POST", "/api/collections/posts/records", (c) => {
  return c.json(410, { message: "Pakai endpoint baru." })
}, $apis.requireAuth())
`,
  },
  {
    path: "orders.ts",
    language: "ts",
    status: "error",
    error: { message: "Expected \")\" but found \"{\"", line: 4, column: 33 },
    loadedAt: "2026-12-07T04:20:51.000Z",
    sizeBytes: 355,
    registrations: [],
    source: `// Hitung total pesanan sebelum disimpan.

onRecordBeforeCreate("orders", (e) => {
  const items = e.record.get("items" {
  e.record.set("total", items.reduce((n, i) => n + i.price * i.qty, 0))
  e.next()
})
`,
  },
];

export const hookExecutions: HookExecution[] = [
  { id: "ex_12", at: "2026-12-07T05:00:00.000Z", file: "jobs.js", target: "cron digest", kind: "cron", status: "ok", durationMs: 4, requestId: "cron-7f2a", actor: "cron", output: ["digest posts 42"] },
  {
    id: "ex_11",
    at: "2026-12-07T04:45:00.000Z",
    file: "jobs.js",
    target: "cron digest",
    kind: "cron",
    status: "error",
    durationMs: 2,
    message: "TypeError: $app.count is not a function (jobs.js:12:40)",
    requestId: "cron-6d4e",
    actor: "cron",
    stack: "TypeError: $app.count is not a function\n    at <anonymous> (jobs.js:12:40)\n    at cron digest (jobs.js:11:1)",
  },
  { id: "ex_10", at: "2026-12-07T05:03:10.000Z", file: "routes/health.ts", target: "GET /api/stats/:collection", kind: "route", status: "ok", durationMs: 21, requestId: "req_10bb42", actor: "superuser" },
  { id: "ex_9", at: "2026-12-07T05:02:41.000Z", file: "routes/health.ts", target: "GET /api/health-check", kind: "route", status: "ok", durationMs: 3, requestId: "req_9e7713", actor: "anon" },
  { id: "ex_8", at: "2026-12-07T05:01:12.000Z", file: "posts.js", target: "onRecordBeforeCreate posts", kind: "record", status: "ok", durationMs: 7, requestId: "req_8c1d2e", actor: "users:7b1e…c2", recordId: "a91f…03", output: ["slug: halo-dunia"] },
  {
    id: "ex_7",
    at: "2026-12-07T04:58:30.000Z",
    file: "posts.js",
    target: "onRecordBeforeCreate posts",
    kind: "record",
    status: "skipped",
    durationMs: 0,
    message: "Pre-check rule create gagal (403): hook tidak dijalankan.",
    requestId: "req_7a0b55",
    actor: "anon",
  },
  {
    id: "ex_6",
    at: "2026-12-07T04:55:02.000Z",
    file: "posts.js",
    target: "onRecordBeforeCreate posts",
    kind: "record",
    status: "error",
    durationMs: 12,
    message: "TypeError: Cannot read property 'toLowerCase' of null (posts.js:5:38)",
    rolledBack: true,
    requestId: "req_6c3f81",
    actor: "users:9d40…a1",
    stack: "TypeError: Cannot read property 'toLowerCase' of null\n    at <anonymous> (posts.js:5:38)\n    at onRecordBeforeCreate posts (posts.js:3:1)",
  },
  { id: "ex_5", at: "2026-12-07T04:40:19.000Z", file: "posts.js", target: "onRecordAfterUpdate posts", kind: "record", status: "ok", durationMs: 184, requestId: "req_51aa90", actor: "users:7b1e…c2", recordId: "5d02…9e", output: ["POST https://api.mailer.example/send Authorization: Bearer sk_live_9f8a7b6c5d4e3f2a", "email terkirim ke rani@contoh.id"] },
  {
    id: "ex_4",
    at: "2026-12-07T04:31:44.000Z",
    file: "routes/health.ts",
    target: "POST /api/contact",
    kind: "route",
    status: "timeout",
    durationMs: 5000,
    message: "Melebihi batas 5000 ms; VM dihentikan dan diganti.",
    requestId: "req_4d9e02",
    actor: "anon",
    output: ["mengirim notifikasi ke webhook…"],
  },
  { id: "ex_3", at: "2026-12-07T03:00:00.000Z", file: "jobs.js", target: "cron cleanup", kind: "cron", status: "ok", durationMs: 48, message: "draft dihapus: 3", requestId: "cron-3c19", actor: "cron", output: ["draft dihapus: 3"] },
  { id: "ex_2", at: "2026-12-06T22:15:08.000Z", file: "routes/health.ts", target: "POST /api/contact", kind: "route", status: "ok", durationMs: 9, requestId: "req_2f6c10", actor: "anon" },
  { id: "ex_1", at: "2026-12-06T03:00:00.000Z", file: "jobs.js", target: "cron cleanup", kind: "cron", status: "ok", durationMs: 51, message: "draft dihapus: 0", requestId: "cron-1a07", actor: "cron", output: ["draft dihapus: 0"] },
];
