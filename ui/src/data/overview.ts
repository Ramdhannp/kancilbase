// Data tiruan halaman Beranda panel. Nanti diganti GET /api/admin/overview
// (status instance + ringkasan collection, migrasi, hooks, realtime, dan aktivitas terbaru).

import type { InstanceInfo } from "@/data/instance";

export interface OverviewInstance extends Omit<InstanceInfo, "dataDir" | "migrationsDir"> {
  /** Alamat API publik yang dipakai aplikasi klien. */
  apiUrl: string;
  /** Penggunaan memori proses saat ini (MB); target idle < 50 MB. */
  memoryMB: number;
  /** Koneksi Postgres yang terpakai / maksimum pool. */
  dbConnections: { used: number; max: number };
}

export const overviewInstance: OverviewInstance = {
  runner: "docker",
  env: "dev",
  version: "0.1.0",
  postgres: { version: "16", source: "docker" },
  migrationsApplied: 7,
  startedAt: new Date(Date.now() - 3 * 3600_000 - 12 * 60_000).toISOString(),
  apiUrl: "http://localhost:8090/api",
  memoryMB: 31,
  dbConnections: { used: 4, max: 20 },
};

/** Jumlah request API per jam selama 12 jam terakhir (paling lama → terbaru). */
export const requestsPerHour: number[] = [42, 38, 25, 18, 12, 9, 15, 64, 128, 171, 203, 156];

export interface RequestStats {
  total24h: number;
  errorRate: number;
  p95Ms: number;
}

export const requestStats: RequestStats = { total24h: 1873, errorRate: 0.012, p95Ms: 38 };

export type ActivityKind = "record" | "collection" | "rule" | "migration" | "hook" | "auth";

export interface ActivityItem {
  id: string;
  at: string;
  kind: ActivityKind;
  /** Kalimat singkat; nama teknis ditulis di `target`. */
  text: string;
  target?: string;
  actor: string;
  /** Hash tujuan saat item diklik. */
  href?: string;
  tone?: "ok" | "warn" | "error";
}

const ago = (min: number) => new Date(Date.now() - min * 60_000).toISOString();

export const recentActivity: ActivityItem[] = [
  { id: "ac_1", at: ago(2), kind: "record", text: "Record baru dibuat di", target: "posts", actor: "users:rani@contoh.id", href: "#/collections" },
  { id: "ac_2", at: ago(9), kind: "hook", text: "Hook gagal, transaksi di-rollback:", target: "onRecordBeforeCreate orders", actor: "anon", href: "#/hooks/logs", tone: "error" },
  { id: "ac_3", at: ago(26), kind: "rule", text: "Rule list diubah di", target: "posts", actor: "admin@contoh.id", href: "#/collections" },
  { id: "ac_4", at: ago(48), kind: "migration", text: "Migrasi dijalankan:", target: "1733000400_add_posts_status.sql", actor: "kancil migrate up", href: "#/migrations", tone: "ok" },
  { id: "ac_5", at: ago(75), kind: "collection", text: "Collection baru dibuat:", target: "comments", actor: "admin@contoh.id", href: "#/collections" },
  { id: "ac_6", at: ago(130), kind: "auth", text: "Superuser masuk dari IP baru", actor: "admin@contoh.id", tone: "warn" },
];

export interface Health {
  /** Peringatan yang perlu ditindaklanjuti; kosong = semua aman. */
  label: string;
  detail: string;
  href: string;
  tone: "warn" | "error";
}
