import { api } from "@/lib/http";

// Klien API log: GET /api/admin/logs (baca `_logs`, terbaru dulu, paginasi server).

export type LogLevel = "info" | "warn" | "error";

export interface LogEntry {
  id: number;
  createdAt: string;
  level: LogLevel;
  message: string;
  kind: string;
  action: string;
  collection: string | null;
  recordId: string | null;
  actorCollection: string | null;
  actorId: string | null;
  method: string | null;
  path: string | null;
  status: number | null;
  latencyMs: number | null;
  ip: string | null;
  requestId: string | null;
  /** Data tambahan entri; data sensitif sudah disaring server. */
  data: unknown;
}

export interface LogsPage {
  page: number;
  perPage: number;
  totalItems: number;
  totalPages: number;
  items: LogEntry[];
}

export interface LogsFilter {
  level?: LogLevel[];
  kind?: string;
  actor?: string;
  status?: string;
  from?: string;
  q?: string;
  page: number;
  perPage: number;
}

export function fetchLogs(f: LogsFilter, signal?: AbortSignal): Promise<LogsPage> {
  return api.get<LogsPage>("/api/admin/logs", { query: { ...f, level: f.level?.join(",") || undefined }, signal });
}

/** Jenis log yang dikenal server (nilai `data.kind`); entri lain tetap tampil di "Semua jenis". */
export const KNOWN_KINDS = ["http", "admin", "file", "email", "rule_change", "schema_lock_change", "hook_exec", "housekeeping"] as const;

export const KIND_LABEL: Record<string, string> = {
  http: "Request HTTP",
  admin: "Aksi admin",
  file: "Berkas",
  email: "Email",
  rule_change: "Ubah rule",
  schema_lock_change: "Kunci skema",
  hook_exec: "Eksekusi hook",
  housekeeping: "Pembersihan",
};

export const LOG_LEVEL_LABEL: Record<LogLevel, string> = { info: "Info", warn: "Peringatan", error: "Galat" };

export const LOG_RANGES = [
  { id: "1h", label: "1 jam", ms: 3600_000 },
  { id: "24h", label: "24 jam", ms: 24 * 3600_000 },
  { id: "7d", label: "7 hari", ms: 7 * 24 * 3600_000 },
  { id: "all", label: "Semua", ms: Infinity },
] as const;
export type LogRangeId = (typeof LOG_RANGES)[number]["id"];

/** Batas bawah waktu (ISO) untuk parameter `from`. */
export function rangeFrom(range: LogRangeId, now: number = Date.now()): string | undefined {
  const ms = LOG_RANGES.find((r) => r.id === range)!.ms;
  return Number.isFinite(ms) ? new Date(now - ms).toISOString() : undefined;
}

/** Pelaku: "users · 1a2b3c4d", atau "—" bila tanpa pelaku (sistem/anonim). */
export function actorLabel(e: Pick<LogEntry, "actorCollection" | "actorId">): string {
  if (!e.actorCollection && !e.actorId) return "—";
  return `${e.actorCollection ?? "?"}${e.actorId ? ` · ${e.actorId.slice(0, 8)}` : ""}`;
}
