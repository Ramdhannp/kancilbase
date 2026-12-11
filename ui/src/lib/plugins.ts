import type { Plugin, PluginSetting } from "@/data/plugins";

/** Keadaan yang dilihat pengguna: gabungan `enabled`, kode terpasang di binary, dan kelengkapan pengaturan. */
export type PluginStatus = "active" | "disabled" | "needs_config" | "error";

/** Pengaturan terisi bila ada di environment atau database. */
export function settingFilled(s: PluginSetting): boolean {
  return s.setInEnv || s.setInDb;
}

/** Pengaturan wajib yang belum terisi dari mana pun. */
export function missingSettings(p: Plugin): PluginSetting[] {
  return p.settings.filter((s) => s.required && !settingFilled(s));
}

/** Aktif di database tetapi kodenya tidak ada di binary server ini: tidak berjalan dan tidak bisa diaktifkan lagi. */
export function notLoaded(p: Plugin): boolean {
  return !p.loaded;
}

export function pluginStatus(p: Plugin): PluginStatus {
  if (!p.enabled) return "disabled";
  if (notLoaded(p)) return "error";
  if (missingSettings(p).length > 0) return "needs_config";
  return "active";
}

/** Status tersimpan sudah berubah (mis. dari instance lain) tetapi instance ini belum memuatnya. */
export function pendingReload(p: Plugin): boolean {
  return p.loaded && p.enabled !== p.active;
}

export function countContributions(p: Plugin, kind: "route" | "hook" | "job"): number {
  return kind === "route" ? p.routes.length : kind === "hook" ? p.hooks.length : p.jobs.length;
}

/** Plugin yang butuh perhatian: kode tidak ada atau aktif tetapi pengaturannya belum lengkap. */
export function needsAttention(p: Plugin): boolean {
  const s = pluginStatus(p);
  return s === "error" || s === "needs_config";
}

/** Dampak menonaktifkan plugin: endpoint dan hook yang berhenti, job yang dijadwalkan. */
export function disableImpact(p: Plugin) {
  return {
    routes: p.routes.map((r) => `${r.method} ${r.path}`),
    hooks: p.hooks.map((h) => `${h.event}(${JSON.stringify(h.collection)})`),
    jobs: p.jobs.map((j) => `${j.fullName} — ${j.schedule}`),
  };
}
