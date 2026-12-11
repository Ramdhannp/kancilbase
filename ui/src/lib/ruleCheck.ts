// Tipe hasil pemeriksaan rule dari server (POST …/rules/validate) dan potongan teks untuk
// menandai posisi galat. Penguraian dan evaluasi rule dikerjakan server.

export interface RuleProblem {
  message: string;
  /** Posisi karakter (0-based) di teks rule, bila diketahui. */
  pos?: number;
}

export interface RuleCheck {
  error: RuleProblem | null;
  warnings: RuleProblem[];
}

/** Potongan teks di sekitar posisi error + penanda `^` untuk ditampilkan monospace. */
export function caretExcerpt(rule: string, pos: number): { line: string; caret: string } {
  const lineStart = rule.lastIndexOf("\n", pos - 1) + 1;
  const lineEndRaw = rule.indexOf("\n", pos);
  const lineEnd = lineEndRaw < 0 ? rule.length : lineEndRaw;
  const from = Math.max(lineStart, pos - 30);
  const to = Math.min(lineEnd, pos + 30);
  const prefix = from > lineStart ? "…" : "";
  const line = prefix + rule.slice(from, to) + (to < lineEnd ? "…" : "");
  return { line, caret: " ".repeat(prefix.length + pos - from) + "^" };
}
