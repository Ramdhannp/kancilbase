// Log audit perubahan skema/rule/pengaturan, disusun di klien dari data server yang sudah dimuat halaman
// Migrasi: riwayat rule (`_logs`), migrasi yang dijalankan (`_migrations`), dan pengaturan skema (`_settings`).
import type { Collection, RuleLogEntry } from "@/data/types";
import type { Migration } from "@/data/migrations";
import type { SchemaSettings } from "@/lib/schemaMode";

export type AuditKind = "rule" | "migration" | "settings";

export interface AuditEvent {
  id: string;
  at: string;
  kind: AuditKind;
  title: string;
  detail: string;
  actor: string;
  /** Asal perubahan: admin UI, CLI, atau server (mis. startup). */
  source: "admin UI" | "CLI";
  /** Hanya untuk rule: nilai sebelum dan sesudah. */
  before?: string | null;
  after?: string | null;
}

export const KIND_LABEL: Record<AuditKind, string> = { rule: "Rule", migration: "Migrasi", settings: "Pengaturan" };

export function buildAuditLog(input: { ruleLogs: RuleLogEntry[]; migrations: Migration[]; collections: Collection[]; settings: SchemaSettings }): AuditEvent[] {
  const name = (id: string) => input.collections.find((c) => c.id === id)?.name ?? id;
  const events: AuditEvent[] = [];

  for (const l of input.ruleLogs) {
    events.push({ id: `rule:${l.id}`, at: l.at, kind: "rule", title: `Rule ${name(l.collectionId)}.${l.op} diubah`, detail: "Perubahan rule akses collection.", actor: l.actor, source: "admin UI", before: l.before, after: l.after });
  }
  for (const m of input.migrations) {
    if (!m.appliedAt) continue;
    events.push({
      id: `mig:${m.file}`,
      at: m.appliedAt,
      kind: "migration",
      title: `Migrasi ${m.file} dijalankan`,
      detail: `${m.summary}${m.destructive ? " (destruktif)" : ""}${m.durationMs != null ? ` · ${m.durationMs} ms` : ""}`,
      actor: m.appliedVia === "cli" ? "kancil migrate up" : "superuser",
      source: m.appliedVia === "cli" ? "CLI" : "admin UI",
    });
  }
  if (input.settings.allowSchemaChangesInProduction && input.settings.changedBy && input.settings.changedAt) {
    events.push({
      id: "set:allow-prod",
      at: input.settings.changedAt,
      kind: "settings",
      title: "Perubahan skema dari UI di production dibuka",
      detail: `Setting eksplisit di _settings: tabel produksi bisa berubah tanpa file migrasi yang di-review.${input.settings.reason ? ` Alasan: ${input.settings.reason}.` : ""}`,
      actor: input.settings.changedBy,
      source: "admin UI",
    });
  }
  return events.sort((a, b) => b.at.localeCompare(a.at));
}

const csvCell = (v: string) => (/[",\n]/.test(v) ? `"${v.replace(/"/g, '""')}"` : v);

/** CSV untuk diunduh; sel yang diawali = + - @ diberi tanda kutip tunggal supaya tidak dibaca sebagai rumus spreadsheet. */
export function auditToCsv(events: AuditEvent[]): string {
  const safe = (v: string) => (/^[=+\-@]/.test(v) ? `'${v}` : v);
  const rows = events.map((e) => [e.at, KIND_LABEL[e.kind], e.title, e.detail, e.actor, e.source, e.before ?? "", e.after ?? ""].map((c) => csvCell(safe(String(c)))).join(","));
  return ["waktu,jenis,judul,detail,pelaku,sumber,sebelum,sesudah", ...rows].join("\n");
}
