import type { Plugin, PluginContributionKind } from "@/data/plugins";

/** Keadaan yang dilihat pengguna: gabungan kolom `enabled`, error muat, dan kelengkapan konfigurasi. */
export type PluginStatus = "active" | "disabled" | "needs_config" | "error";

/** Pengaturan wajib yang belum terisi. */
export function missingSettings(p: Plugin) {
  return p.settings.filter((s) => s.required && !s.filled);
}

export function pluginStatus(p: Plugin): PluginStatus {
  if (!p.enabled) return "disabled";
  if (p.error) return "error";
  if (missingSettings(p).length > 0) return "needs_config";
  return "active";
}

export function countContributions(p: Plugin, kind: PluginContributionKind): number {
  return p.contributions.filter((c) => c.kind === kind).length;
}

/** Plugin yang butuh perhatian: gagal dimuat atau aktif tetapi konfigurasinya belum lengkap. */
export function needsAttention(p: Plugin): boolean {
  const s = pluginStatus(p);
  return s === "error" || s === "needs_config";
}

/** Dampak menonaktifkan plugin: route yang akan berhenti menjawab dan hook yang berhenti jalan. */
export function disableImpact(p: Plugin) {
  return {
    routes: p.contributions.filter((c) => c.kind === "route"),
    hooks: p.contributions.filter((c) => c.kind === "hook"),
  };
}
