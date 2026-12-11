import type { HookConflict, HookExecution, HookFile, HookRegistration, HooksRuntime, ReloadEvent } from "@/data/hooks";
import { api } from "@/lib/http";

// JS Hooks lewat /api/admin/hooks* (internal/api/hooks.go, cron.go).

interface ServerReg {
  kind: "record" | "route" | "cron";
  event?: string;
  collection?: string;
  method?: string;
  path?: string;
  auth?: string;
  name?: string;
  schedule?: string;
  scheduleError?: string;
  file: string;
  line: number;
}

interface ServerFile {
  path: string;
  language: string;
  status: "loaded" | "error";
  error?: { message: string; line: number; column: number };
  loadedAt: string;
  sizeBytes: number;
  registrations: ServerReg[];
}

export interface CronRunSummary {
  scheduledAt: string;
  status: string;
  instance: string;
  durationMs: number | null;
  error: string | null;
}

interface HooksResponse {
  enabled: boolean;
  dir?: string;
  files: ServerFile[];
  conflicts: HookConflict[];
  cronRuns: Record<string, CronRunSummary>;
  reloads: ReloadEvent[];
  runtime: { hotReload: boolean; timeoutMs: number; esbuild: string };
}

export interface HooksState {
  /** false: server berjalan tanpa folder hooks. */
  enabled: boolean;
  dir: string;
  files: HookFile[];
  conflicts: HookConflict[];
  cronRuns: Record<string, CronRunSummary>;
  reloads: ReloadEvent[];
  runtime: Omit<HooksRuntime, "env">;
}

function reg(r: ServerReg): HookRegistration {
  if (r.kind === "record") return { kind: "record", event: r.event as never, collection: r.collection ?? "", line: r.line };
  if (r.kind === "route") return { kind: "route", method: (r.method ?? "GET") as never, path: r.path ?? "", line: r.line, auth: (r.auth || "public") as never };
  return { kind: "cron", name: r.name ?? "", schedule: r.schedule ?? "", line: r.line };
}

function mapState(r: HooksResponse): HooksState {
  return {
    enabled: r.enabled,
    dir: r.dir ?? "./kb_hooks",
    files: (r.files ?? []).map((f) => ({
      path: f.path,
      language: f.language === "ts" ? "ts" : "js",
      status: f.status,
      error: f.error,
      loadedAt: f.loadedAt,
      sizeBytes: f.sizeBytes,
      registrations: (f.registrations ?? []).map(reg),
    })),
    conflicts: r.conflicts ?? [],
    cronRuns: r.cronRuns ?? {},
    reloads: r.reloads ?? [],
    runtime: r.runtime,
  };
}

export async function fetchHooks(signal?: AbortSignal): Promise<HooksState> {
  return mapState(await api.get<HooksResponse>("/api/admin/hooks", { signal }));
}

/** POST /api/admin/hooks/reload: muat ulang folder sekarang; mengembalikan keadaan terbaru. */
export async function reloadHooks(): Promise<HooksState> {
  return mapState(await api.post<HooksResponse>("/api/admin/hooks/reload"));
}

/** GET /api/admin/hooks/logs: eksekusi terbaru dari memori server (teks sudah disamarkan). */
export async function fetchExecutions(params: { status?: string; file?: string; limit?: number } = {}, signal?: AbortSignal): Promise<HookExecution[]> {
  const r = await api.get<{ items: HookExecution[] }>("/api/admin/hooks/logs", { query: { status: params.status, file: params.file, limit: params.limit ?? 200 }, signal });
  return r.items;
}

export interface CronRunItem {
  scheduledAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  trigger: string;
  status: string;
  instance: string;
  durationMs: number | null;
  error: string | null;
  warning: string | null;
}

export interface CronRunsResult {
  items: CronRunItem[];
  stats: { total: number; ok: number; error: number; skipped: number; avgMs: number | null; p95Ms: number | null; maxMs: number | null };
}

export function fetchCronRuns(name: string, signal?: AbortSignal): Promise<CronRunsResult> {
  return api.get<CronRunsResult>(`/api/admin/hooks/cron/${encodeURIComponent(name)}/runs`, { query: { limit: 20 }, signal });
}

export interface CronRunNow {
  job: string;
  status: string;
  trigger: string;
  durationMs: number;
  error?: string;
  warning?: string;
  output?: string[];
}

/** POST …/cron/{name}/run: jalankan job sekarang (404 tidak terdaftar, 409 masih berjalan). */
export function runCronNow(name: string): Promise<CronRunNow> {
  return api.post<CronRunNow>(`/api/admin/hooks/cron/${encodeURIComponent(name)}/run`);
}
