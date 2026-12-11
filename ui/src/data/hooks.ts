// Bentuk data halaman JS Hooks (dari GET /api/admin/hooks dan /api/admin/hooks/logs).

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
  /** Isi file; tidak dikirim oleh API (hanya metadata muat), jadi biasanya kosong. */
  source?: string;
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
  esbuild: string;
}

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
  /** Folder tidak bisa dibaca; versi sebelumnya tetap dipakai. */
  error?: string;
}

/** Konflik lintas file: route/cron ganda atau memakai path/nama yang dicadangkan. */
export interface HookConflict {
  kind: string;
  message: string;
  files: string[];
  key: string;
}
