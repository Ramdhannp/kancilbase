import type { Plugin, PluginSetting } from "@/data/plugins";

/** Isian form: nilai teks per kunci pengaturan. Secret kosong = tidak diganti (nilai lama tetap). */
export type ConfigDraft = Record<string, string>;

export interface ConfigCheck {
  /** Menghalangi simpan. */
  errors: Record<string, string>;
  /** Tidak menghalangi simpan, tetapi perlu dibaca. */
  warnings: Record<string, string>;
}

export function initialDraft(p: Plugin): ConfigDraft {
  return Object.fromEntries(p.settings.map((s) => [s.key, s.secret ? "" : (s.value ?? (s.type === "boolean" ? "false" : ""))]));
}

export function isDirty(p: Plugin, draft: ConfigDraft): boolean {
  const base = initialDraft(p);
  return p.settings.some((s) => (draft[s.key] ?? "") !== base[s.key]);
}

/** Perubahan yang dikirim: nilai biasa selalu, secret hanya bila diisi ulang. */
export function buildPatch(p: Plugin, draft: ConfigDraft): Record<string, string> {
  const patch: Record<string, string> = {};
  for (const s of p.settings) {
    const v = (draft[s.key] ?? "").trim();
    if (s.secret) {
      if (v) patch[s.key] = v;
    } else patch[s.key] = s.type === "textarea" ? (draft[s.key] ?? "") : v;
  }
  return patch;
}

function checkOne(s: PluginSetting, raw: string): string | null {
  const v = s.type === "textarea" ? raw : raw.trim();
  if (!v) return s.required && !(s.secret && s.filled) ? "Wajib diisi." : null;
  if (s.type === "number") {
    if (!/^-?\d+$/.test(v)) return "Harus berupa bilangan bulat.";
    const n = Number(v);
    if (s.min !== undefined && n < s.min) return `Minimal ${s.min}.`;
    if (s.max !== undefined && n > s.max) return `Maksimal ${s.max}.`;
  }
  if (s.type === "select" && !s.options?.some((o) => o.value === v)) return "Pilih salah satu opsi.";
  if (s.maxLength !== undefined && v.length > s.maxLength) return `Maksimal ${s.maxLength} karakter (sekarang ${v.length}).`;
  if (s.pattern && !new RegExp(s.pattern.re).test(v)) return s.pattern.message;
  return null;
}

/** Aturan antar-isian untuk plugin resmi; `env` adalah mode server (dev/production). */
function crossChecks(p: Plugin, draft: ConfigDraft, env: "dev" | "production"): ConfigCheck {
  const errors: Record<string, string> = {};
  const warnings: Record<string, string> = {};
  const get = (k: string) => (draft[k] ?? "").trim();
  const changed = (k: string) => get(k) !== initialDraft(p)[k];
  if (p.name === "midtrans") {
    const prod = get("production") === "true";
    const client = get("client_key");
    const server = get("server_key");
    if (prod && client.startsWith("SB-")) errors.client_key = "Mode production butuh client key production (Mid-client-…), bukan sandbox.";
    if (!prod && client && !client.startsWith("SB-") && !errors.client_key) errors.client_key = "Mode sandbox butuh client key sandbox (SB-Mid-client-…).";
    if (server) {
      if (prod && server.startsWith("SB-")) errors.server_key = "Mode production butuh server key production (Mid-server-…), bukan sandbox.";
      if (!prod && !server.startsWith("SB-") && !errors.server_key) errors.server_key = "Mode sandbox butuh server key sandbox (SB-Mid-server-…).";
    } else if (changed("production")) {
      warnings.server_key = "Mode diubah, tetapi server key tersimpan tidak bisa diperiksa. Isi ulang server key agar cocok dengan mode ini.";
    }
    if (prod && env === "dev") warnings.production = "Server ini berjalan di mode dev; transaksi production akan menagih uang sungguhan.";
  }
  if (p.name === "xendit") {
    const key = get("secret_key");
    if (env === "dev" && key.startsWith("xnd_production_")) warnings.secret_key = "Kunci production dipakai di server mode dev; invoice yang dibuat menagih uang sungguhan.";
    if (env === "production" && key.startsWith("xnd_development_")) warnings.secret_key = "Kunci development dipakai di server production; pembayaran tidak akan nyata.";
  }
  if (p.name === "otp-whatsapp" && changed("provider") && !get("api_key")) {
    warnings.api_key = "Provider diganti, tetapi API key tersimpan masih milik provider lama. Isi ulang API key.";
  }
  return { errors, warnings };
}

export function checkConfig(p: Plugin, draft: ConfigDraft, env: "dev" | "production"): ConfigCheck {
  const errors: Record<string, string> = {};
  for (const s of p.settings) {
    const err = checkOne(s, draft[s.key] ?? "");
    if (err) errors[s.key] = err;
  }
  const cross = crossChecks(p, draft, env);
  // Galat dasar (mis. format) didahulukan; aturan antar-isian hanya mengisi yang belum bergalat.
  for (const [k, v] of Object.entries(cross.errors)) if (!errors[k]) errors[k] = v;
  return { errors, warnings: cross.warnings };
}

/** Terapkan perubahan yang berhasil disimpan ke plugin (tiruan penyimpanan server). */
export function applyPatch(p: Plugin, patch: Record<string, string>): Plugin {
  return {
    ...p,
    settings: p.settings.map((s) => {
      if (!(s.key in patch)) return s;
      if (s.secret) return { ...s, filled: true };
      const value = patch[s.key];
      return { ...s, value, filled: value !== "" };
    }),
  };
}
