// Info instance untuk halaman setup (GET /api/admin/setup selama belum ada superuser).
// Hanya data yang aman dilihat publik: tidak ada DATABASE_URL, host, atau kredensial.

/** Cara server dijalankan: Docker Compose (jalur A), `kancil dev` (jalur B), atau `kancil serve`. */
export type Runner = "docker" | "dev" | "serve";

export interface InstanceInfo {
  runner: Runner;
  env: "dev" | "production";
  version: string;
  postgres: {
    /** Versi mayor, mis. "16". */
    version: string;
    /** Asal database, untuk ditampilkan apa adanya. */
    source: "docker" | "embedded" | "external";
  };
  /** Folder data Postgres lokal (`kancil dev`), relatif ke folder proyek. */
  dataDir?: string;
  migrationsDir: string;
  /** Jumlah migrasi (sistem + proyek) yang sudah dijalankan saat start. */
  migrationsApplied: number;
  /** ISO, waktu server menyala: dasar hitungan target < 5 menit sampai CRUD. */
  startedAt: string;
}

const BASE: Omit<InstanceInfo, "runner" | "env" | "postgres" | "dataDir"> = {
  version: "0.1.0",
  migrationsDir: "./migrations",
  migrationsApplied: 7,
  startedAt: new Date(Date.now() - 70_000).toISOString(),
};

export const instanceMocks: Record<Runner, InstanceInfo> = {
  docker: { ...BASE, runner: "docker", env: "dev", postgres: { version: "16", source: "docker" } },
  dev: { ...BASE, runner: "dev", env: "dev", postgres: { version: "16", source: "embedded" }, dataDir: "./kb_data" },
  serve: { ...BASE, runner: "serve", env: "production", postgres: { version: "15", source: "external" } },
};

/** Demo: ?runner=dev|serve di URL memilih skenario; bawaan Docker (jalur A di PRD). */
export function mockInstance(): InstanceInfo {
  const r = new URLSearchParams(window.location.search).get("runner");
  return instanceMocks[r === "dev" || r === "serve" ? r : "docker"];
}

export const RUNNER_LABEL: Record<Runner, string> = {
  docker: "Docker Compose",
  dev: "kancil dev",
  serve: "kancil serve",
};

export const POSTGRES_SOURCE_LABEL: Record<InstanceInfo["postgres"]["source"], string> = {
  docker: "container Docker (layanan db)",
  embedded: "lokal, dari cache ~/.kancilbase/postgres",
  external: "eksternal lewat DATABASE_URL",
};

/** Perintah CLI membuat superuser, sesuai cara server dijalankan. */
export function superuserCommand(runner: Runner, email = "admin@contoh.id"): string {
  const cmd = `kancil superuser create --email ${email}`;
  return runner === "docker" ? `docker compose exec kancil ${cmd}` : cmd;
}
