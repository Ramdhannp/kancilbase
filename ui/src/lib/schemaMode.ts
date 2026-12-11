// Pengaturan mode skema (PRD FR-03, V01-15), dari GET/PATCH /api/admin/settings/schema.
import { api } from "@/lib/http";

export type KancilEnv = "dev" | "production";

export interface SchemaSettings {
  /** Dari KANCIL_ENV; tidak bisa diubah dari UI. */
  env: KancilEnv;
  /** Perubahan skema dari UI diizinkan saat ini (dev, atau production yang sudah dibuka). */
  allowSchemaChanges: boolean;
  /** Izin eksplisit di `_settings` untuk mengubah skema saat production. */
  allowSchemaChangesInProduction: boolean;
  /** Siapa, kapan, dan mengapa izin terakhir diubah (jejak audit). */
  changedBy?: string;
  changedAt?: string;
  reason?: string;
  /** Peringatan yang harus diakui sebelum izin dibuka. */
  unlockWarnings: string[];
  writeMigrationFiles: boolean;
  migrationsDir: string;
  migrationsDirSource: string;
  migrationsDirExists: boolean;
  migrationFiles: number;
  configFile?: string;
}

/** Nilai sebelum server menjawab: terkunci supaya aksi skema tidak terbuka sebelum status diketahui. */
export const defaultSchemaSettings: SchemaSettings = {
  env: "dev",
  allowSchemaChanges: false,
  allowSchemaChangesInProduction: false,
  unlockWarnings: [],
  writeMigrationFiles: false,
  migrationsDir: "./migrations",
  migrationsDirSource: "default",
  migrationsDirExists: false,
  migrationFiles: 0,
};

export async function fetchSchemaSettings(signal?: AbortSignal): Promise<SchemaSettings> {
  const r = await api.get<SchemaSettings>("/api/admin/settings/schema", { signal });
  return { ...defaultSchemaSettings, ...r, env: r.env === "production" ? "production" : "dev", unlockWarnings: r.unlockWarnings ?? [] };
}

/**
 * PATCH …/settings/schema: buka/kunci perubahan skema di production. Membuka butuh `confirm: true`
 * (tanpa itu 409 confirmation_required berisi `data.warnings`) dan sebaiknya `reason`.
 */
export async function saveSchemaLock(input: { allow: boolean; confirm?: boolean; reason?: string }): Promise<SchemaSettings> {
  const r = await api.patch<SchemaSettings>("/api/admin/settings/schema", { allowSchemaChangesInProduction: input.allow, confirm: input.confirm, reason: input.reason?.trim() || undefined });
  return { ...defaultSchemaSettings, ...r, env: r.env === "production" ? "production" : "dev", unlockWarnings: r.unlockWarnings ?? [] };
}

/** Apakah perubahan skema (collection/field) boleh dilakukan dari admin UI saat ini? */
export function schemaEditable(s: SchemaSettings): boolean {
  return s.allowSchemaChanges;
}

export const SCHEMA_LOCKED_REASON = "Perubahan skema dari UI dimatikan di production. Jalankan migrasi lewat CLI, atau aktifkan di Migrasi → Pengaturan mode.";
