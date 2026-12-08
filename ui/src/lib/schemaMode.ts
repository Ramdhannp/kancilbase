// Pengaturan mode skema (PRD FR-03, V01-15). Nanti dibaca dari KANCIL_ENV + _settings.

export type KancilEnv = "dev" | "production";

export interface SchemaSettings {
  /** Dari variabel lingkungan KANCIL_ENV; tidak bisa diubah dari UI. */
  env: KancilEnv;
  /** Setting eksplisit di _settings: izinkan perubahan skema dari UI saat production. */
  allowSchemaChangesInProduction: boolean;
  /** Dev: tulis setiap perubahan skema sebagai file di folder migrasi. */
  writeMigrationFiles: boolean;
  migrationsDir: string;
  /** Peringatan saat startup bila rule di database berbeda dari file migrasi terakhir. */
  warnRuleDrift: boolean;
  /** Siapa dan kapan perubahan skema di production dibuka (jejak audit di _settings). */
  allowedBy?: string;
  allowedAt?: string;
}

export const defaultSchemaSettings: SchemaSettings = {
  env: "dev",
  allowSchemaChangesInProduction: false,
  writeMigrationFiles: true,
  migrationsDir: "./migrations",
  warnRuleDrift: true,
};

const STORE_KEY = "kb_mock_schema_settings";
type Persisted = Pick<SchemaSettings, "allowSchemaChangesInProduction" | "writeMigrationFiles" | "warnRuleDrift" | "allowedBy" | "allowedAt">;

/**
 * Pengaturan saat halaman dibuka. `env` berasal dari KANCIL_ENV (demo: ?env=production), sisanya dari `_settings`
 * yang bertahan setelah muat ulang.
 */
export function loadSchemaSettings(): SchemaSettings {
  const env: KancilEnv = new URLSearchParams(window.location.search).get("env") === "production" ? "production" : "dev";
  let saved: Partial<Persisted> = {};
  try {
    saved = JSON.parse(localStorage.getItem(STORE_KEY) ?? "{}");
  } catch {
    // pakai bawaan
  }
  const bool = (v: unknown, d: boolean) => (typeof v === "boolean" ? v : d);
  return {
    ...defaultSchemaSettings,
    env,
    allowSchemaChangesInProduction: bool(saved.allowSchemaChangesInProduction, false),
    writeMigrationFiles: bool(saved.writeMigrationFiles, true),
    warnRuleDrift: bool(saved.warnRuleDrift, true),
    allowedBy: typeof saved.allowedBy === "string" ? saved.allowedBy : undefined,
    allowedAt: typeof saved.allowedAt === "string" ? saved.allowedAt : undefined,
  };
}

export type SaveResult = { ok: true; savedAt: string } | { ok: false; message: string };

/** PATCH /api/admin/settings (tiruan). Demo galat: ?server=error (500) atau ?server=down. */
export async function saveSchemaSettings(s: SchemaSettings): Promise<SaveResult> {
  await new Promise((r) => setTimeout(r, 450));
  const server = new URLSearchParams(window.location.search).get("server");
  if (server === "down") return { ok: false, message: "Server tidak terjangkau. Perubahan dibatalkan; periksa koneksimu lalu coba lagi." };
  if (server === "error") return { ok: false, message: "Server gagal menyimpan pengaturan. Perubahan dibatalkan; coba lagi sebentar." };
  const data: Persisted = {
    allowSchemaChangesInProduction: s.allowSchemaChangesInProduction,
    writeMigrationFiles: s.writeMigrationFiles,
    warnRuleDrift: s.warnRuleDrift,
    allowedBy: s.allowedBy,
    allowedAt: s.allowedAt,
  };
  try {
    localStorage.setItem(STORE_KEY, JSON.stringify(data));
  } catch {
    // diabaikan: data tiruan
  }
  return { ok: true, savedAt: new Date().toISOString() };
}

/** Apakah perubahan skema (collection/field) boleh dilakukan dari admin UI saat ini? */
export function schemaEditable(s: SchemaSettings): boolean {
  return s.env === "dev" || s.allowSchemaChangesInProduction;
}

export const SCHEMA_LOCKED_REASON = "Perubahan skema dari UI dimatikan di production. Jalankan migrasi lewat CLI, atau aktifkan di Migrasi → Pengaturan mode.";
