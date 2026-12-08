// Pencarian cepat → filter REST API: kata kunci dicari (~, tanpa beda huruf besar/kecil)
// di semua field teks & select yang terlihat, lalu digabung dengan filter builder.
import type { Collection } from "@/data/types";

export function searchableFields(c: Collection): string[] {
  return c.fields.filter((f) => !f.hidden && !f.system && (f.type === "text" || f.type === "select")).map((f) => f.name);
}

/** Literal string untuk sintaks filter. Tidak ada escape, jadi pilih kutip yang tidak dipakai kata kunci. */
function quote(s: string): string {
  if (!s.includes('"')) return `"${s}"`;
  if (!s.includes("'")) return `'${s}'`;
  return `"${s.replace(/"/g, "")}"`;
}

/** `(title ~ "kata" || body ~ "kata")`, atau "" bila kata kunci kosong / tidak ada field teks. */
export function searchFilter(c: Collection, q: string): string {
  const term = q.trim();
  const fields = searchableFields(c);
  if (!term || fields.length === 0) return "";
  const lit = quote(term);
  return `(${fields.map((f) => `${f} ~ ${lit}`).join(" || ")})`;
}

/** Gabungkan dua filter dengan AND; masing-masing dibungkus kurung agar `||` tidak bocor. */
export function andFilters(...parts: string[]): string {
  const xs = parts.map((p) => p.trim()).filter(Boolean);
  if (xs.length <= 1) return xs[0] ?? "";
  return xs.map((p) => (p.startsWith("(") && p.endsWith(")") ? p : `(${p})`)).join(" && ");
}
