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
}

export const defaultSchemaSettings: SchemaSettings = {
  env: "dev",
  allowSchemaChangesInProduction: false,
  writeMigrationFiles: true,
  migrationsDir: "./migrations",
  warnRuleDrift: true,
};

/** Apakah perubahan skema (collection/field) boleh dilakukan dari admin UI saat ini? */
export function schemaEditable(s: SchemaSettings): boolean {
  return s.env === "dev" || s.allowSchemaChangesInProduction;
}

export const SCHEMA_LOCKED_REASON = "Perubahan skema dari UI dimatikan di production. Jalankan migrasi lewat CLI, atau aktifkan di Migrasi → Pengaturan mode.";
