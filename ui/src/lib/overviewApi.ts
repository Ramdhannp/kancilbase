import { api } from "@/lib/http";
import type { Overview, OverviewWarning } from "@/data/overview";

/** GET /api/admin/overview: ringkasan instance untuk Beranda dan Mulai cepat. */
export function fetchOverview(signal?: AbortSignal): Promise<Overview> {
  return api.get<Overview>("/api/admin/overview", { signal });
}

/** Tujuan tautan peringatan startup: halaman yang bisa menindaklanjutinya. */
export function warningHref(code: string): string {
  switch (code) {
    case "migrations_pending":
    case "migrations_changed":
    case "migrations_missing":
      return "#/migrations";
    case "schema_unlocked":
      return "#/migrations/settings";
    case "rule_drift":
    case "public_writes":
      return "#/collections";
    default:
      return "#/migrations";
  }
}

/** Peringatan yang membuat instance tidak boleh di-deploy begitu saja. */
export function warningTone(w: OverviewWarning): "error" | "warn" {
  return w.code === "migrations_changed" || w.code === "migrations_missing" || w.code === "public_writes" ? "error" : "warn";
}

export function formatUptime(seconds: number): string {
  const min = Math.max(0, Math.floor(seconds / 60));
  const h = Math.floor(min / 60);
  const d = Math.floor(h / 24);
  if (d > 0) return `${d} hari ${h % 24} jam`;
  if (h > 0) return `${h} jam ${min % 60} menit`;
  return min > 0 ? `${min} menit` : `${Math.max(0, Math.floor(seconds))} detik`;
}

/** "0.3.1" → "v0.3.1"; versi bukan angka (mis. "dev") ditampilkan apa adanya. */
export function versionLabel(v: string): string {
  return /^\d/.test(v) ? `v${v}` : v;
}
