import type { Migration, MigrationStatus } from "@/data/migrations";
import type { Impact } from "@/lib/migrationImpact";
import { api } from "@/lib/http";

// Migrasi lewat /api/admin/migrations* (internal/api/migrations.go).

interface HistoryEntry {
  name: string;
  scope: string;
  status: "applied" | "pending" | "changed" | "missing";
  recordedChecksum?: string;
  currentChecksum?: string;
  appliedAt?: string;
  appliedVia?: string;
  durationMs?: number;
}

interface PreviewFile {
  file: string;
  status: string;
  summary?: string;
  destructive: boolean;
  impacts: Impact[];
  conflicts: { collection: string; key: string; message?: string; severity: string }[];
  dryRun: string;
  error?: string;
}

export interface MigrationList {
  items: Migration[];
  dir: string;
  /** Pratinjau dihitung server; false bila dry-run tidak bisa dijalankan (daftar tetap tampil). */
  previewed: boolean;
  /** Ada file yang dry-run-nya gagal/terblokir. */
  blocked: boolean;
}

const KINDS = new Set(["create_table", "drop_table", "add_column", "drop_column", "alter_column", "index", "rule", "other"]);
const SEVERITIES = new Set(["safe", "warn", "danger"]);
/** Jenis/tingkat yang tidak dikenal UI (mis. `metadata`) diperlakukan sebagai `other`/`warn` agar halaman tidak rusak. */
const normalizeImpact = (i: Impact): Impact => ({ ...i, kind: KINDS.has(i.kind) ? i.kind : "other", severity: SEVERITIES.has(i.severity) ? i.severity : "warn" });

const mapStatus = (s: HistoryEntry["status"]): MigrationStatus => (s === "changed" ? "drift" : s);

/** Riwayat file (folder vs `_migrations`) digabung dengan pratinjau dampak untuk file yang belum jalan atau berubah. */
export async function fetchMigrations(signal?: AbortSignal): Promise<MigrationList> {
  const list = await api.get<{ items: HistoryEntry[]; dir: string }>("/api/admin/migrations", { query: { scope: "project" }, signal });
  let previews: PreviewFile[] = [];
  let previewed = true;
  let blocked = false;
  try {
    const p = await api.get<{ files: PreviewFile[]; blocked: boolean }>("/api/admin/migrations/preview", { signal });
    previews = p.files ?? [];
    blocked = p.blocked;
  } catch (e) {
    if (e instanceof DOMException) throw e;
    previewed = false;
  }
  const byFile = new Map(previews.map((p) => [p.file, p]));
  const items = list.items.map<Migration>((h) => {
    const p = byFile.get(h.name);
    return {
      file: h.name,
      status: mapStatus(h.status),
      checksum: h.currentChecksum ?? null,
      appliedChecksum: h.recordedChecksum ?? null,
      appliedAt: h.appliedAt ?? null,
      appliedVia: h.appliedVia === "cli" || h.appliedVia === "ui" ? h.appliedVia : null,
      durationMs: h.durationMs ?? null,
      summary: p?.summary ?? "",
      collections: [...new Set((p?.impacts ?? []).map((i) => i.table).filter(Boolean))],
      destructive: p?.destructive ?? false,
      impacts: p?.impacts?.map(normalizeImpact),
      conflicts: p?.conflicts,
      dryRun: p?.dryRun,
      error: p?.error,
    };
  });
  return { items, dir: list.dir, previewed, blocked };
}

export interface RunResult {
  /** File yang dijalankan, berurutan. */
  ran: string[];
}

/** POST /api/admin/migrations/run: file destruktif harus disebut di `confirm`; konflik metadata butuh `force`. */
export function runMigrations(confirm: string[], force: boolean): Promise<RunResult> {
  return api.post<RunResult>("/api/admin/migrations/run", { confirm, force });
}

export interface StartupReport {
  at: string;
  env: string;
  ruleDriftChecked: boolean;
  ruleDrift: { collection: string; op?: string }[];
  pending: string[];
  drifted: string[];
  missing: string[];
  publicWrites: { collection: string; ops: string[] }[];
  schemaUnlocked: boolean;
  warnings: string[];
}

export function fetchStartupReport(refresh = false, signal?: AbortSignal): Promise<StartupReport> {
  return api.get<StartupReport>("/api/admin/migrations/startup-report", { query: { refresh: refresh ? "true" : undefined }, signal });
}

export interface MetaState {
  type?: string;
  fields?: { name: string }[];
  rules?: Record<string, string | null>;
  name?: string;
}

export interface MetaChange {
  collection: string;
  op: string;
  before?: MetaState;
  after?: MetaState;
}

export interface ExportResult {
  empty: boolean;
  file?: string;
  summary?: string;
  destructive: boolean;
  sql: string[];
  changes: MetaChange[];
  content?: string;
  dryRun: boolean;
  mode?: string;
  migration?: string;
  warnings?: string[];
}

/** POST /api/admin/migrations/export?mode=preview|write: selisih metadata vs file migrasi (kancil migrate snapshot). */
export function exportMigration(mode: "preview" | "write", signal?: AbortSignal): Promise<ExportResult> {
  return api.post<ExportResult>("/api/admin/migrations/export", undefined, { query: { mode }, signal });
}

/** Unduh isi file migrasi (.sql) lewat mode=download; server mencatatnya sudah jalan di database ini. */
export async function downloadMigration(): Promise<{ file: string; content: string }> {
  const r = await api.post<ExportResult>("/api/admin/migrations/export", undefined, { query: { mode: "download" } });
  return { file: r.file ?? "snapshot.sql", content: r.content ?? "" };
}
