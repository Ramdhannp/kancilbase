// Pembangun filter aman. Grammar server: internal/filter/lexer.go (lexString): string diapit '…' atau "…", dan backslash
// meloloskan karakter berikutnya, jadi escape yang benar cukup `\` → `\\` dan kutip pembungkus → `\'`. Semua byte lain
// (termasuk &&, ||, kurung, newline, unicode) tetap literal di dalam string.

export type FilterValue = string | number | boolean | null | Date;
export type FilterParams = Record<string, FilterValue>;

/** Literal string filter dengan escape yang benar: `it's` → `'it\'s'`. */
export function quoteString(s: string): string {
  return `'${s.replace(/\\/g, "\\\\").replace(/'/g, "\\'")}'`;
}

function numberLiteral(n: number): string {
  if (!Number.isFinite(n)) throw new TypeError(`Parameter filter harus angka hingga, bukan ${n}.`);
  const s = String(n);
  if (!/e/i.test(s)) return s;
  // Grammar server tidak mengenal notasi ilmiah (1e+21, 1e-7).
  return Math.abs(n) >= 1e21 ? BigInt(n).toString() : n.toFixed(20).replace(/0+$/, "").replace(/\.$/, "");
}

/** Satu nilai → literal filter. Tipe selain string/angka/boolean/null/Date ditolak (tidak ada cara aman menyisipkannya). */
export function filterLiteral(v: unknown): string {
  if (typeof v === "string") return quoteString(v);
  if (typeof v === "number") return numberLiteral(v);
  if (typeof v === "boolean") return v ? "true" : "false";
  if (v === null) return "null";
  if (v instanceof Date) {
    if (Number.isNaN(v.getTime())) throw new TypeError("Parameter filter berupa Date yang tidak valid.");
    return quoteString(v.toISOString());
  }
  throw new TypeError(`Tipe parameter filter tidak didukung (${v === undefined ? "undefined" : typeof v}); pakai string, angka, boolean, null, atau Date.`);
}

/**
 * Isi placeholder `{:nama}` pada ekspresi filter dengan nilai yang sudah di-escape:
 *
 *     filter("title ~ {:q} && owner = {:id}", { q: "it's", id: user.id })
 *     // → title ~ 'it\'s' && owner = 'u1'
 *
 * Penggantian satu lintasan: isi nilai tidak pernah dipindai ulang (nilai berisi `{:lain}` tetap literal).
 * Jangan taruh placeholder di dalam tanda kutip (`"{:q}"`): placeholder menghasilkan literal berkutip sendiri.
 * Placeholder tanpa parameter dibiarkan apa adanya sehingga server menolak filter (400), bukan menyisipkan sesuatu diam-diam.
 */
export function filter(expr: string, params: FilterParams = {}): string {
  return expr.replace(/\{:([A-Za-z_][A-Za-z0-9_]*)\}/g, (whole, name: string) =>
    Object.prototype.hasOwnProperty.call(params, name) ? filterLiteral(params[name]) : whole,
  );
}
