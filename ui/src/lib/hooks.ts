import { describeCron, nextRuns, parseCron } from "@/lib/cron";
import { RECORD_EVENTS, type HookExecution, type HookFile, type HttpMethod, type RecordEvent, type RouteAuth } from "@/data/hooks";

/** Satu hook data dalam rantai eksekusi sebuah event. */
export interface ChainItem {
  file: string;
  line: number;
  language: HookFile["language"];
}

export type ChainKey = `${string}|${RecordEvent}`;

export function chainKey(collection: string, event: RecordEvent): ChainKey {
  return `${collection}|${event}`;
}

/**
 * Menyusun rantai hook data per (collection, event) persis seperti runtime menjalankannya:
 * file dimuat berurutan menurut path (alfabet), lalu urutan pendaftaran di dalam file.
 * File yang gagal dimuat tidak punya registrasi aktif sehingga tidak masuk rantai.
 */
export function recordHookChains(files: HookFile[]): Map<ChainKey, ChainItem[]> {
  const chains = new Map<ChainKey, ChainItem[]>();
  const ordered = [...files].filter((f) => f.status === "loaded").sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
  for (const f of ordered) {
    const regs = f.registrations.filter((r) => r.kind === "record").sort((a, b) => a.line - b.line);
    for (const r of regs) {
      if (r.kind !== "record") continue;
      const key = chainKey(r.collection, r.event);
      const list = chains.get(key) ?? [];
      list.push({ file: f.path, line: r.line, language: f.language });
      chains.set(key, list);
    }
  }
  return chains;
}

/** Nama collection yang disebut hook data, terurut. */
export function hookedCollections(files: HookFile[]): string[] {
  const names = new Set<string>();
  for (const f of files) for (const r of f.registrations) if (r.kind === "record") names.add(r.collection);
  return [...names].sort();
}

/** Kolom matriks: operasi × fase, urut sesuai RECORD_EVENTS. */
export const EVENT_COLUMNS: { event: RecordEvent; op: "Create" | "Update" | "Delete"; phase: "before" | "after" }[] = RECORD_EVENTS.map((event) => {
  const m = /^onRecord(Before|After)(Create|Update|Delete)$/.exec(event)!;
  return { event, phase: m[1].toLowerCase() as "before" | "after", op: m[2] as "Create" | "Update" | "Delete" };
});

// ---------------------------------------------------------------------------------------
// Endpoint kustom (routerAdd)

/** Prefix yang dipakai route bawaan; route kustom di bawahnya tidak pernah terpanggil. */
export const RESERVED_PREFIXES = ["/api/collections/", "/api/admin/", "/api/realtime", "/api/files/", "/_/"];

export type RouteIssue =
  | { kind: "builtin"; message: string }
  | { kind: "duplicate"; message: string; winner: { file: string; line: number } };

export interface RouteEntry {
  method: HttpMethod;
  path: string;
  auth: RouteAuth;
  file: string;
  line: number;
  /** false bila route ini tertutup route lain (bawaan atau kustom yang dimuat lebih dulu). */
  active: boolean;
  issues: RouteIssue[];
  calls: number;
  errors: number;
  avgMs: number | null;
  lastAt: string | null;
}

/** Path dengan parameter dinormalisasi: /api/stats/:collection sama dengan /api/stats/:name. */
export function routeShape(path: string): string {
  return path
    .replace(/\/+$/, "")
    .split("/")
    .map((seg) => (seg.startsWith(":") || (seg.startsWith("{") && seg.endsWith("}")) ? ":" : seg))
    .join("/");
}

/**
 * Daftar endpoint kustom dari semua routerAdd, dengan statistik dari log eksekusi.
 * Aturan runtime yang ditiru: route bawaan selalu menang; untuk method + path yang sama,
 * route yang dimuat lebih dulu (path file alfabet, lalu baris) yang dipakai.
 */
export function routeTable(files: HookFile[], executions: HookExecution[]): RouteEntry[] {
  const ordered = [...files].filter((f) => f.status === "loaded").sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
  const seen = new Map<string, { file: string; line: number }>();
  const out: RouteEntry[] = [];
  for (const f of ordered) {
    for (const r of [...f.registrations].sort((a, b) => a.line - b.line)) {
      if (r.kind !== "route") continue;
      const issues: RouteIssue[] = [];
      const reserved = RESERVED_PREFIXES.find((p) => r.path === p.replace(/\/$/, "") || r.path.startsWith(p));
      if (reserved) {
        issues.push({ kind: "builtin", message: `Bentrok dengan route bawaan ${reserved}…; route bawaan yang dipakai.` });
      }
      const key = `${r.method} ${routeShape(r.path)}`;
      const winner = seen.get(key);
      if (winner) {
        issues.push({ kind: "duplicate", message: `Sudah didaftarkan di ${winner.file}:${winner.line}; route ini diabaikan.`, winner });
      } else if (!reserved) {
        seen.set(key, { file: f.path, line: r.line });
      }
      const target = `${r.method} ${r.path}`;
      const runs = executions.filter((e) => e.kind === "route" && e.file === f.path && e.target === target);
      out.push({
        method: r.method,
        path: r.path,
        auth: r.auth ?? "public",
        file: f.path,
        line: r.line,
        active: issues.length === 0,
        issues,
        calls: runs.length,
        errors: runs.filter((e) => e.status === "error" || e.status === "timeout").length,
        avgMs: runs.length ? Math.round(runs.reduce((n, e) => n + e.durationMs, 0) / runs.length) : null,
        lastAt: runs.length ? runs.map((e) => e.at).sort()[runs.length - 1] : null,
      });
    }
  }
  return out.sort((a, b) => (a.path === b.path ? a.method.localeCompare(b.method) : a.path.localeCompare(b.path)));
}

/** Membungkus nilai dengan kutip tunggal untuk shell. */
function shellQuote(s: string): string {
  return "'" + s.split("'").join("'\\''") + "'";
}

/** Contoh curl untuk mencoba endpoint; parameter path diganti contoh nilai. */
export function routeCurl(baseUrl: string, r: Pick<RouteEntry, "method" | "path" | "auth">): string {
  const url = baseUrl + r.path.replace(/:([A-Za-z_]\w*)/g, "contoh-$1");
  const lines = [r.method === "GET" ? `curl ${shellQuote(url)}` : `curl -X ${r.method} ${shellQuote(url)}`];
  if (r.auth !== "public") lines.push(`  -H "Authorization: Bearer $${r.auth === "superuser" ? "SUPERUSER_TOKEN" : "TOKEN"}"`);
  if (r.method !== "GET" && r.method !== "DELETE") lines.push("  -H 'Content-Type: application/json'", "  -d '{}'");
  return lines.join(" \\\n");
}

// ---------------------------------------------------------------------------------------
// Job terjadwal (cronAdd)

export interface CronEntry {
  name: string;
  schedule: string;
  file: string;
  line: number;
  /** Jadwal valid dan nama belum dipakai job lain. */
  active: boolean;
  error: string | null;
  /** Nama sama sudah didaftarkan lebih dulu di file:baris ini. */
  duplicateOf: { file: string; line: number } | null;
  description: string;
  next: Date[];
  runs: HookExecution[];
}

/**
 * Daftar job dari semua cronAdd. Jadwal tidak valid ditolak saat dimuat; nama job unik
 * sehingga pendaftaran kedua dengan nama yang sama diabaikan (yang dimuat lebih dulu menang).
 */
export function cronTable(files: HookFile[], executions: HookExecution[], now: Date, nextCount = 5): CronEntry[] {
  const ordered = [...files].filter((f) => f.status === "loaded").sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
  const seen = new Map<string, { file: string; line: number }>();
  const out: CronEntry[] = [];
  for (const f of ordered) {
    for (const r of [...f.registrations].sort((a, b) => a.line - b.line)) {
      if (r.kind !== "cron") continue;
      const parsed = parseCron(r.schedule);
      const duplicateOf = seen.get(r.name) ?? null;
      if (!duplicateOf && parsed.ok) seen.set(r.name, { file: f.path, line: r.line });
      const active = parsed.ok && !duplicateOf;
      out.push({
        name: r.name,
        schedule: r.schedule,
        file: f.path,
        line: r.line,
        active,
        error: parsed.ok ? null : parsed.error,
        duplicateOf,
        description: describeCron(r.schedule),
        next: active ? nextRuns(r.schedule, now, nextCount) : [],
        runs: executions.filter((e) => e.kind === "cron" && e.file === f.path && e.target === `cron ${r.name}`).sort((a, b) => (a.at < b.at ? 1 : -1)),
      });
    }
  }
  return out;
}

/** "dalam 2 j 15 m" / "dalam 3 hari" untuk jarak ke waktu berikutnya. */
export function relativeIn(target: Date, now: Date): string {
  const mins = Math.max(0, Math.round((target.getTime() - now.getTime()) / 60000));
  if (mins < 1) return "kurang dari 1 menit lagi";
  if (mins < 60) return `dalam ${mins} m`;
  const h = Math.floor(mins / 60);
  if (h < 24) return `dalam ${h} j ${mins % 60} m`;
  return `dalam ${Math.floor(h / 24)} hari`;
}
