import type { HookExecution, HookFile, HookKind } from "@/data/hooks";
import type { Plugin } from "@/data/plugins";
import { cronTable, routeTable } from "@/lib/hooks";

/** Jumlah yang berjalan sekarang, dipisah menurut asalnya, plus yang terdaftar tetapi tidak berjalan. */
export interface LogicCount {
  /** Total yang berjalan (file hooks + plugin). */
  running: number;
  fromFiles: number;
  fromPlugins: number;
  /** Terdaftar tetapi tidak berjalan: plugin nonaktif/gagal dimuat, route tertutup, jadwal tidak valid. */
  idle: number;
  /** Eksekusi gagal (error atau timeout) dalam 24 jam terakhir. */
  failed24h: number;
}

export interface LogicSummary {
  hooks: LogicCount;
  endpoints: LogicCount;
  jobs: LogicCount & { next: { name: string; at: Date } | null };
  /** File hooks yang gagal dimuat (hook di dalamnya tidak aktif). */
  brokenFiles: string[];
}

export const FAILED_WINDOW_MS = 24 * 3600_000;

/** Plugin yang sedang melayani endpoint/hook-nya: aktif dan berhasil dimuat. */
function pluginRuns(p: Plugin): boolean {
  return p.enabled && !p.error;
}

function failedSince(executions: HookExecution[], kind: HookKind, now: Date): number {
  const since = now.getTime() - FAILED_WINDOW_MS;
  return executions.filter((e) => e.kind === kind && (e.status === "error" || e.status === "timeout") && new Date(e.at).getTime() >= since).length;
}

/**
 * Ringkasan logika yang berjalan: hook data, endpoint kustom, dan job terjadwal dari file kb_hooks
 * dan dari plugin. Plugin hanya berkontribusi hook dan endpoint (bukan job). File yang gagal dimuat
 * tidak punya registrasi aktif, jadi tidak ikut terhitung.
 */
export function summarizeLogic(input: { files: HookFile[]; executions: HookExecution[]; plugins: Plugin[]; now: Date }): LogicSummary {
  const { files, executions, plugins, now } = input;
  const loaded = files.filter((f) => f.status === "loaded");
  const pluginItems = (kind: "hook" | "route") => {
    const mine = plugins.flatMap((p) => p.contributions.filter((c) => c.kind === kind).map(() => p));
    return { running: mine.filter(pluginRuns).length, idle: mine.filter((p) => !pluginRuns(p)).length };
  };

  const recordHooks = loaded.flatMap((f) => f.registrations).filter((r) => r.kind === "record").length;
  const ph = pluginItems("hook");
  const routes = routeTable(files, executions);
  const pr = pluginItems("route");
  const jobs = cronTable(files, executions, now, 1);
  const activeJobs = jobs.filter((j) => j.active);
  const next = activeJobs
    .filter((j) => j.next[0])
    .map((j) => ({ name: j.name, at: j.next[0] }))
    .sort((a, b) => a.at.getTime() - b.at.getTime())[0];

  return {
    hooks: { running: recordHooks + ph.running, fromFiles: recordHooks, fromPlugins: ph.running, idle: ph.idle, failed24h: failedSince(executions, "record", now) },
    endpoints: {
      running: routes.filter((r) => r.active).length + pr.running,
      fromFiles: routes.filter((r) => r.active).length,
      fromPlugins: pr.running,
      idle: routes.filter((r) => !r.active).length + pr.idle,
      failed24h: failedSince(executions, "route", now),
    },
    jobs: { running: activeJobs.length, fromFiles: activeJobs.length, fromPlugins: 0, idle: jobs.length - activeJobs.length, failed24h: failedSince(executions, "cron", now), next: next ?? null },
    brokenFiles: files.filter((f) => f.status === "error").map((f) => f.path),
  };
}
