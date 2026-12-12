// Tipe halaman Plugin; bentuknya mengikuti GET /api/admin/plugins. Nilai rahasia tidak pernah ada di
// sini: server hanya mengirim status terisi (env/database) dan nama variabel lingkungannya.

export type PluginContributionKind = "route" | "hook" | "job";

export type PluginSettingType = "string" | "number" | "boolean" | "url" | "enum";

/** Skema + status satu pengaturan (pluginSettingItem di server). */
export interface PluginSetting {
  key: string;
  label: string;
  hint?: string;
  type: PluginSettingType;
  options?: string[];
  /** Keterangan nilai bawaan; plugin yang menerapkannya. */
  default?: string;
  required: boolean;
  /** Rahasia: hanya dari variabel lingkungan `envName`; API menolak menyimpannya. */
  secret: boolean;
  envName: string;
  /** Variabel lingkungan terisi (diutamakan atas database). */
  setInEnv: boolean;
  /** Ada di `_plugins.config`. */
  setInDb: boolean;
  /** Nilai tersimpan; hanya untuk pengaturan non-rahasia dari database. */
  value?: string | number | boolean;
}

export interface PluginRoute {
  method: string;
  path: string;
  auth: string;
}

export interface PluginHook {
  event: string;
  collection: string;
  order: number;
}

export interface PluginJob {
  name: string;
  fullName: string;
  schedule: string;
}

export interface Plugin {
  /** Nama unik (kolom `_plugins.name`), dipakai di URL: /api/plugins/<name>/… */
  name: string;
  title: string;
  version: string;
  description: string;
  author: string;
  /** Plugin resmi KancilBase (bukan komunitas). */
  official: boolean;
  /** Ada barisnya di `_plugins`. */
  installed: boolean;
  /** Kodenya terdaftar di binary server ini. Tidak dimuat = tidak bisa diaktifkan. */
  loaded: boolean;
  /** Status tersimpan di database. */
  enabled: boolean;
  /** Status di instance ini (bisa tertinggal sesaat dari `enabled` bila diubah dari instance lain). */
  active: boolean;
  installedAt: string | null;
  updatedAt: string | null;
  settings: PluginSetting[];
  routes: PluginRoute[];
  hooks: PluginHook[];
  jobs: PluginJob[];
}
