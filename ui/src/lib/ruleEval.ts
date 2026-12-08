// Evaluator rule sisi browser untuk panel uji akses (data tiruan).
// Sintaks mengikuti PRD 2.3; backend nanti mengompilasi rule yang sama menjadi SQL.
import type { Collection, CollectionRecord } from "@/data/types";

type Tok =
  | { t: "op"; v: string }
  | { t: "str"; v: string }
  | { t: "num"; v: number }
  | { t: "id"; v: string }
  | { t: "lp" }
  | { t: "rp" };

const OPS = ["&&", "||", "!=", ">=", "<=", "!~", "?=", "=", ">", "<", "~"];

export class RuleSyntaxError extends Error {
  constructor(
    message: string,
    public pos: number,
  ) {
    super(message);
  }
}

function tokenize(src: string): (Tok & { pos: number })[] {
  const out: (Tok & { pos: number })[] = [];
  let i = 0;
  while (i < src.length) {
    const ch = src[i];
    if (/\s/.test(ch)) {
      i++;
      continue;
    }
    if (ch === "(" || ch === ")") {
      out.push({ t: ch === "(" ? "lp" : "rp", pos: i });
      i++;
      continue;
    }
    if (ch === '"' || ch === "'") {
      // Sama dengan lexer server: escape \' \" \\ di dalam string.
      let j = i + 1;
      let v = "";
      while (j < src.length && src[j] !== ch) {
        if (src[j] === "\\" && j + 1 < src.length) {
          v += src[j + 1];
          j += 2;
          continue;
        }
        v += src[j++];
      }
      if (j >= src.length) throw new RuleSyntaxError("Tanda kutip tidak ditutup.", i);
      out.push({ t: "str", v, pos: i });
      i = j + 1;
      continue;
    }
    const op = OPS.find((o) => src.startsWith(o, i));
    if (op) {
      out.push({ t: "op", v: op, pos: i });
      i += op.length;
      continue;
    }
    const num = src.slice(i).match(/^-?\d+(\.\d+)?/);
    if (num) {
      out.push({ t: "num", v: Number(num[0]), pos: i });
      i += num[0].length;
      continue;
    }
    const id = src.slice(i).match(/^@?[A-Za-z_][\w]*(\.[A-Za-z_][\w]*)*([+-]\d+[smhdwy])?/);
    if (id) {
      out.push({ t: "id", v: id[0], pos: i });
      i += id[0].length;
      continue;
    }
    throw new RuleSyntaxError(`Karakter “${ch}” tidak dikenal.`, i);
  }
  return out;
}

export type Node =
  | { k: "and" | "or"; a: Node; b: Node }
  | { k: "cmp"; op: string; a: Operand; b: Operand }
  | { k: "public" };

export type Operand = { k: "lit"; v: string | number | boolean | null } | { k: "ref"; path: string; pos: number };

/** Mengurai rule menjadi AST. Melempar RuleSyntaxError dengan posisi karakter. */
export function parseRule(src: string): Node {
  const toks = tokenize(src);
  let i = 0;
  const peek = () => toks[i];
  const end = () => (toks.length ? toks[toks.length - 1].pos + 1 : 0);

  function operand(): Operand {
    const tk = toks[i++];
    if (!tk) throw new RuleSyntaxError("Rule berhenti di tengah; nilai yang dibandingkan belum ada.", end());
    if (tk.t === "str") return { k: "lit", v: tk.v };
    if (tk.t === "num") return { k: "lit", v: tk.v };
    if (tk.t === "id") {
      if (tk.v === "true" || tk.v === "false") return { k: "lit", v: tk.v === "true" };
      if (tk.v === "null") return { k: "lit", v: null };
      return { k: "ref", path: tk.v, pos: tk.pos };
    }
    throw new RuleSyntaxError("Diharapkan field, variabel, atau nilai.", tk.pos);
  }

  function primary(): Node {
    const tk = peek();
    if (!tk) throw new RuleSyntaxError("Rule berhenti di tengah.", end());
    if (tk.t === "lp") {
      i++;
      const n = or();
      if (peek()?.t !== "rp") throw new RuleSyntaxError("Kurung tutup “)” kurang.", peek()?.pos ?? end());
      i++;
      return n;
    }
    if (tk.t === "id" && tk.v === "@public") {
      i++;
      return { k: "public" };
    }
    const a = operand();
    const op = toks[i++];
    if (!op || op.t !== "op" || op.v === "&&" || op.v === "||") throw new RuleSyntaxError("Diharapkan operator pembanding (=, !=, >, ~, ...).", op?.pos ?? end());
    const b = operand();
    return { k: "cmp", op: op.v, a, b };
  }

  function and(): Node {
    let n = primary();
    while (peek()?.t === "op" && (peek() as { v: string }).v === "&&") {
      i++;
      n = { k: "and", a: n, b: primary() };
    }
    return n;
  }

  function or(): Node {
    let n = and();
    while (peek()?.t === "op" && (peek() as { v: string }).v === "||") {
      i++;
      n = { k: "or", a: n, b: and() };
    }
    return n;
  }

  if (!toks.length) throw new RuleSyntaxError("Rule kosong.", 0);
  const n = or();
  if (i < toks.length) throw new RuleSyntaxError("Ada sisa teks yang tidak terbaca.", toks[i].pos);
  return n;
}

export interface EvalContext {
  collections: Collection[];
  collection: Collection;
  record: CollectionRecord | null;
  auth: CollectionRecord | null;
  body?: Record<string, unknown>;
  query?: Record<string, string>;
  now?: Date;
}

const UNIT_MS: Record<string, number> = { s: 1e3, m: 6e4, h: 36e5, d: 864e5, w: 6048e5, y: 31536e6 };

function resolve(op: Operand, ctx: EvalContext): unknown {
  if (op.k === "lit") return op.v;
  const now = ctx.now ?? new Date();
  const m = op.path.match(/^@now([+-])(\d+)([smhdwy])$/);
  if (m) return new Date(now.getTime() + (m[1] === "-" ? -1 : 1) * Number(m[2]) * UNIT_MS[m[3]]).toISOString();
  if (op.path === "@now") return now.toISOString();
  if (op.path === "@todayStart") return new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate())).toISOString();
  if (op.path === "@year") return now.getUTCFullYear();
  if (op.path === "@month") return now.getUTCMonth() + 1;

  const parts = op.path.split(".");
  let current: Record<string, unknown> | null;
  let col: Collection | undefined;
  if (parts[0] === "@request") {
    const scope = parts[1];
    if (scope === "auth") {
      current = ctx.auth;
      col = ctx.collections.find((c) => c.name === "users");
    } else if (scope === "body") current = ctx.body ?? {};
    else if (scope === "query") current = ctx.query ?? {};
    else throw new RuleSyntaxError(`Variabel “@request.${scope}” tidak dikenal.`, op.pos);
    parts.splice(0, 2);
    if (scope === "auth" && parts.length === 0) return ctx.auth?.id ?? "";
  } else if (parts[0].startsWith("@")) {
    throw new RuleSyntaxError(`Variabel “${parts[0]}” tidak dikenal.`, op.pos);
  } else {
    current = ctx.record;
    col = ctx.collection;
    if (!col.fields.some((f) => f.name === parts[0])) throw new RuleSyntaxError(`Field “${parts[0]}” tidak ada di ${col.name}.`, op.pos);
  }

  for (let idx = 0; idx < parts.length; idx++) {
    if (current == null) return null;
    const name = parts[idx];
    const v = current[name];
    if (idx === parts.length - 1) return v ?? (op.path.startsWith("@request.auth") ? "" : null);
    // Telusuri relasi: owner.name → record users milik owner.
    const f = col?.fields.find((x) => x.name === name);
    if (!f || f.type !== "relation") {
      if (col) throw new RuleSyntaxError(`“${name}” bukan relation, tidak bisa ditelusuri.`, op.pos);
      current = (v as Record<string, unknown>) ?? null;
      continue;
    }
    col = ctx.collections.find((c) => c.name === f.relationTo);
    current = col?.records.find((r) => r.id === v) ?? null;
  }
  return current;
}

function eq(a: unknown, b: unknown): boolean {
  if ((a === null || a === undefined || a === "") && (b === null || b === undefined || b === "")) return true;
  return a === b || (a != null && b != null && String(a) === String(b));
}

function cmp(a: unknown, b: unknown): number | null {
  if (a == null || b == null) return null;
  if (typeof a === "number" && typeof b === "number") return a - b;
  return String(a).localeCompare(String(b));
}

export function evalRule(node: Node, ctx: EvalContext): boolean {
  switch (node.k) {
    case "public":
      return true;
    case "and":
      return evalRule(node.a, ctx) && evalRule(node.b, ctx);
    case "or":
      return evalRule(node.a, ctx) || evalRule(node.b, ctx);
    case "cmp": {
      const a = resolve(node.a, ctx);
      const b = resolve(node.b, ctx);
      const c = cmp(a, b);
      switch (node.op) {
        case "=":
          return eq(a, b);
        case "!=":
          return !eq(a, b);
        case ">":
          return c !== null && c > 0;
        case ">=":
          return c !== null && c >= 0;
        case "<":
          return c !== null && c < 0;
        case "<=":
          return c !== null && c <= 0;
        case "~":
          return String(a ?? "").toLowerCase().includes(String(b ?? "").toLowerCase());
        case "!~":
          return !String(a ?? "").toLowerCase().includes(String(b ?? "").toLowerCase());
        case "?=":
          return Array.isArray(a) ? a.some((x) => eq(x, b)) : eq(a, b);
      }
    }
  }
  return false;
}

/** Apakah rule menyentuh data record (bukan hanya @request/@now)? Dipakai untuk pre-check. */
export function referencesRecord(node: Node): boolean {
  if (node.k === "public") return false;
  if (node.k === "and" || node.k === "or") return referencesRecord(node.a) || referencesRecord(node.b);
  return [node.a, node.b].some((o) => o.k === "ref" && !o.path.startsWith("@"));
}

export function usesAuth(node: Node): boolean {
  if (node.k === "public") return false;
  if (node.k === "and" || node.k === "or") return usesAuth(node.a) || usesAuth(node.b);
  return [node.a, node.b].some((o) => o.k === "ref" && o.path.startsWith("@request.auth"));
}
