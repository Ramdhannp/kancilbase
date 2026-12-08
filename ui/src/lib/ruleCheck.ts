// Pemeriksaan statis rule sebelum disimpan: sintaks (parser yang sama dengan evaluator),
// field & variabel yang dirujuk, serta peringatan semantik per operasi (PRD 2.3).
import type { Collection, RuleOperation } from "@/data/types";
import { parseRule, RuleSyntaxError, type Node, type Operand } from "@/lib/ruleEval";

export interface RuleProblem {
  message: string;
  /** Posisi karakter (0-based) di teks rule, bila diketahui. */
  pos?: number;
}

export interface RuleCheck {
  error: RuleProblem | null;
  warnings: RuleProblem[];
}

const TIME_VARS = /^@(now([+-]\d+[smhdwy])?|todayStart|year|month)$/;

function refs(n: Node, out: (Operand & { k: "ref" })[] = []): (Operand & { k: "ref" })[] {
  if (n.k === "and" || n.k === "or") {
    refs(n.a, out);
    refs(n.b, out);
  } else if (n.k === "cmp") {
    for (const o of [n.a, n.b]) if (o.k === "ref") out.push(o);
  }
  return out;
}

function hasPublic(n: Node): boolean {
  return n.k === "public" || ((n.k === "and" || n.k === "or") && (hasPublic(n.a) || hasPublic(n.b)));
}

/** Menelusuri `a.b.c` mulai dari collection `start`; mengembalikan pesan error atau null. */
function walkPath(parts: string[], start: Collection | undefined, collections: Collection[], label: string): string | null {
  let col = start;
  for (let i = 0; i < parts.length; i++) {
    const name = parts[i];
    if (!col) return null;
    const f = col.fields.find((x) => x.name === name);
    if (!f) return `Field “${name}” tidak ada di ${col.name}${label}.`;
    if (i < parts.length - 1) {
      if (f.type !== "relation") return `“${name}” bukan relation, jadi “.${parts[i + 1]}” tidak bisa ditelusuri.`;
      col = collections.find((c) => c.name === f.relationTo);
    }
  }
  return null;
}

export function checkRule(rule: string | null, op: RuleOperation, collection: Collection, collections: Collection[]): RuleCheck {
  const warnings: RuleProblem[] = [];
  if (rule === null || rule.trim() === "") return { error: null, warnings };
  let ast: Node;
  try {
    ast = parseRule(rule);
  } catch (e) {
    if (e instanceof RuleSyntaxError) return { error: { message: e.message, pos: e.pos }, warnings };
    return { error: { message: (e as Error).message }, warnings };
  }

  if (ast.k !== "public" && hasPublic(ast)) {
    warnings.push({ message: "@public sebaiknya berdiri sendiri; digabung dengan kondisi lain hasilnya mudah salah dibaca." });
  }

  const auth = collections.find((c) => c.name === "users") ?? collections.find((c) => c.type === "auth");
  for (const r of refs(ast)) {
    const parts = r.path.split(".");
    if (parts[0].startsWith("@")) {
      if (TIME_VARS.test(r.path)) continue;
      if (parts[0] !== "@request") return { error: { message: `Variabel “${parts[0]}” tidak dikenal.`, pos: r.pos }, warnings };
      const scope = parts[1];
      if (scope === "auth") {
        if (parts.length === 2) continue; // @request.auth = id pengguna
        const err = walkPath(parts.slice(2), auth, collections, " (pengguna login)");
        if (err) return { error: { message: err, pos: r.pos }, warnings };
      } else if (scope === "body") {
        if (op === "list" || op === "view" || op === "delete") {
          warnings.push({ message: `@request.body tidak ada pada operasi ${op}; kondisi ini selalu kosong.`, pos: r.pos });
        }
        if (parts.length > 2 && !collection.fields.some((f) => f.name === parts[2])) {
          warnings.push({ message: `Body untuk “${parts[2]}” tidak akan pernah terisi: field itu tidak ada di ${collection.name}.`, pos: r.pos });
        }
      } else if (scope === "query") {
        continue;
      } else {
        return { error: { message: `Variabel “@request.${scope ?? ""}” tidak dikenal. Pakai auth, body, atau query.`, pos: r.pos }, warnings };
      }
      continue;
    }
    const err = walkPath(parts, collection, collections, "");
    if (err) return { error: { message: err, pos: r.pos }, warnings };
  }

  return { error: null, warnings };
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
