import type { Plugin, PluginSetting } from "@/data/plugins";

/** Isian form: nilai teks per kunci pengaturan NON-rahasia (rahasia tidak punya isian). */
export type ConfigDraft = Record<string, string>;

/** Pengaturan yang bisa diubah lewat API: bukan rahasia. */
export function editableSettings(p: Plugin): PluginSetting[] {
  return p.settings.filter((s) => !s.secret);
}

function stored(s: PluginSetting): string {
  if (s.value === undefined || s.value === null) return "";
  return String(s.value);
}

export function initialDraft(p: Plugin): ConfigDraft {
  return Object.fromEntries(editableSettings(p).map((s) => [s.key, stored(s)]));
}

export function isDirty(p: Plugin, draft: ConfigDraft): boolean {
  const base = initialDraft(p);
  return editableSettings(p).some((s) => (draft[s.key] ?? "") !== base[s.key]);
}

/** Perubahan yang dikirim: hanya kunci yang berbeda; teks kosong = hapus (null). Tipe mengikuti skema. */
export function buildPatch(p: Plugin, draft: ConfigDraft): Record<string, string | number | boolean | null> {
  const base = initialDraft(p);
  const patch: Record<string, string | number | boolean | null> = {};
  for (const s of editableSettings(p)) {
    const raw = draft[s.key] ?? "";
    if (raw === base[s.key]) continue;
    const v = raw.trim();
    if (v === "") patch[s.key] = null;
    else if (s.type === "boolean") patch[s.key] = v === "true";
    else if (s.type === "number") patch[s.key] = Number(v);
    else patch[s.key] = v;
  }
  return patch;
}

/** Pemeriksaan ringan di klien; aturan lengkap (format kunci, dll.) tetap dari server dan tampil per field. */
export function checkConfig(p: Plugin, draft: ConfigDraft): Record<string, string> {
  const errors: Record<string, string> = {};
  for (const s of editableSettings(p)) {
    const v = (draft[s.key] ?? "").trim();
    if (!v) {
      if (s.required && !s.setInEnv && s.type !== "boolean") errors[s.key] = "Wajib diisi.";
      continue;
    }
    if (s.type === "number" && (!Number.isFinite(Number(v)) || !/^-?\d+(\.\d+)?$/.test(v))) errors[s.key] = "Harus berupa angka.";
    if (s.type === "enum" && !s.options?.includes(v)) errors[s.key] = "Pilih salah satu opsi.";
  }
  return errors;
}
