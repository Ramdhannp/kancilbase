// Tipe respons GET /api/admin/overview (internal/api/overview.go). Hanya keadaan, tidak pernah rahasia.

export interface OverviewWarning {
  /** Kode stabil: migrations_pending, migrations_changed, migrations_missing, rule_drift, schema_unlocked, public_writes. */
  code: string;
  message: string;
  items?: string[];
}

export type QuickstartStepId = "superuser" | "collection" | "rules" | "record" | "email" | "file";

export interface Overview {
  version: string;
  env: "dev" | "production";
  startedAt: string;
  uptimeSeconds: number;
  postgres: { version: string; major: number };
  counts: {
    collections: number;
    systemCollections: number;
    /** Perkiraan statistik Postgres (recordsApproximate). */
    records: number;
    recordsApproximate: boolean;
    users: number;
    files: number;
  };
  smtp: { configured: boolean; credentialsConfigured: boolean };
  storage: { driver: string | null; available: string[] };
  oauth: { enabled: string[] };
  plugins: { active: string[]; loaded: number };
  hooks: { enabled: boolean; files: number; errors: number; recordHooks: number; routes: number; crons: number };
  realtime: { enabled: boolean; clients: number };
  warnings: OverviewWarning[];
  quickstart: { steps: { id: QuickstartStepId; done: boolean }[] };
}
