// Server tiruan untuk API Explorer: meniru perilaku REST API (PRD 2.3) di atas data mock,
// termasuk status code baku per rule. Diganti fetch sungguhan saat backend tersambung.
import type { Collection, CollectionRecord, Field, RecordValue, RuleOperation } from "@/data/types";
import { ruleAccess, type HttpMethod } from "@/lib/api";
import { findReferences } from "@/lib/records";

/** Identitas pemanggil yang disimulasikan. */
export type AuthMode = "superuser" | "user" | "anon";

export interface MockRequest {
  method: HttpMethod;
  /** Path tanpa base URL, boleh membawa query string. */
  url: string;
  body?: unknown;
  auth: AuthMode;
}

export interface MockResponse {
  status: number;
  statusText: string;
  body: unknown;
  durationMs: number;
  /** Header X-Request-Id: dicantumkan di log server untuk menelusuri error. */
  requestId: string;
  /** Collection setelah request (create/update/delete mengubah data). */
  collections: Collection[];
}

const STATUS_TEXT: Record<number, string> = {
  200: "OK",
  204: "No Content",
  400: "Bad Request",
  401: "Unauthorized",
  403: "Forbidden",
  404: "Not Found",
  405: "Method Not Allowed",
  409: "Conflict",
  500: "Internal Server Error",
};

class HttpError extends Error {
  constructor(
    public status: number,
    message: string,
    public data: Record<string, unknown> = {},
  ) {
    super(message);
  }
}

const MAX_PER_PAGE = 500;

/**
 * Keputusan akses tanpa rule engine: superuser selalu boleh; rule kosong hanya superuser;
 * @public terbuka; "harus login" lolos bila ada sesi; rule bersyarat lain ditolak
 * (deny by default) sampai evaluator rule tersedia.
 */
function check(c: Collection, op: RuleOperation, auth: AuthMode): "ok" | "unauthenticated" | "denied" {
  if (auth === "superuser") return "ok";
  const access = ruleAccess(c.rules[op]);
  if (access.kind === "public") return "ok";
  if (access.kind === "login") return auth === "user" ? "ok" : "unauthenticated";
  if (access.kind === "conditional" && auth === "anon" && c.rules[op]?.includes("@request.auth")) return "unauthenticated";
  return "denied";
}

function visible(c: Collection): Field[] {
  return c.fields.filter((f) => !f.hidden);
}

function project(c: Collection, r: CollectionRecord, fields?: string[]): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const f of visible(c)) {
    if (fields && !fields.includes(f.name)) continue;
    out[f.name] = r[f.name] ?? null;
  }
  return out;
}

function split(v: string | null): string[] {
  return (v ?? "")
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);
}

function intParam(q: URLSearchParams, name: string, def: number): number {
  const v = q.get(name);
  if (v === null || v === "") return def;
  const n = Number(v);
  if (!Number.isInteger(n) || n < 1) throw new HttpError(400, `Parameter ${name} harus bilangan bulat ≥ 1.`, { [name]: v });
  return n;
}

// --- filter sederhana: a = 'x' && b >= 3 || c ~ 'kata' -------------------------------

type Cond = { field: string; op: string; value: RecordValue };

function parseValue(raw: string): RecordValue {
  const s = raw.trim();
  if (/^'.*'$|^".*"$/.test(s)) return s.slice(1, -1);
  if (s === "true" || s === "false") return s === "true";
  if (s === "null") return null;
  if (s !== "" && Number.isFinite(Number(s))) return Number(s);
  throw new Error(`nilai “${s}” harus diberi tanda kutip`);
}

function parseFilter(c: Collection, filter: string): Cond[][] {
  const known = new Set(visible(c).map((f) => f.name));
  let s = filter.trim();
  while (s.startsWith("(") && s.endsWith(")")) s = s.slice(1, -1).trim();
  return s.split("||").map((group) =>
    group.split("&&").map((part) => {
      const m = part.trim().replace(/^\(|\)$/g, "").match(/^([a-zA-Z_][\w]*)\s*(!=|>=|<=|!~|=|>|<|~)\s*(.+)$/);
      if (!m) throw new Error(`tidak bisa membaca “${part.trim()}”`);
      if (!known.has(m[1])) throw new Error(`field “${m[1]}” tidak ada`);
      return { field: m[1], op: m[2], value: parseValue(m[3]) };
    }),
  );
}

function compare(a: unknown, b: RecordValue): number {
  if (typeof a === "number" && typeof b === "number") return a - b;
  return String(a ?? "").localeCompare(String(b ?? ""));
}

function matches(r: CollectionRecord, groups: Cond[][]): boolean {
  return groups.some((g) =>
    g.every(({ field, op, value }) => {
      const v = r[field] ?? null;
      switch (op) {
        case "=":
          return v === value || (v !== null && value !== null && String(v) === String(value));
        case "!=":
          return !(v === value || (v !== null && value !== null && String(v) === String(value)));
        case ">":
          return v !== null && compare(v, value) > 0;
        case ">=":
          return v !== null && compare(v, value) >= 0;
        case "<":
          return v !== null && compare(v, value) < 0;
        case "<=":
          return v !== null && compare(v, value) <= 0;
        case "~":
          return String(v ?? "").toLowerCase().includes(String(value ?? "").toLowerCase());
        case "!~":
          return !String(v ?? "").toLowerCase().includes(String(value ?? "").toLowerCase());
      }
      return false;
    }),
  );
}

// --- validasi body --------------------------------------------------------------------

const EMAIL = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

function convert(f: Field, v: unknown, collections: Collection[]): RecordValue {
  if (v === null || v === "") return null;
  switch (f.type) {
    case "number":
      if (typeof v !== "number" || !Number.isFinite(v)) throw new Error("Harus berupa angka.");
      return v;
    case "bool":
      if (typeof v !== "boolean") throw new Error("Harus true atau false.");
      return v;
    case "date":
      if (typeof v !== "string" || Number.isNaN(new Date(v).getTime())) throw new Error("Tanggal tidak valid.");
      return new Date(v).toISOString();
    case "json":
      return v as RecordValue;
    case "select":
      if (typeof v !== "string" || !f.options?.includes(v)) throw new Error(`Pilih salah satu: ${f.options?.join(", ")}.`);
      return v;
    case "relation": {
      const target = collections.find((c) => c.name === f.relationTo);
      if (typeof v !== "string" || !target?.records.some((r) => r.id === v)) throw new Error("Record relasi tidak ditemukan.");
      return v;
    }
    default:
      if (typeof v !== "string") throw new Error("Harus berupa teks.");
      if (f.name === "email" && !EMAIL.test(v)) throw new Error("Format email tidak valid.");
      return v;
  }
}

function applyBody(c: Collection, body: unknown, collections: Collection[], base: CollectionRecord | null, auth: AuthMode) {
  if (body === null || typeof body !== "object" || Array.isArray(body)) throw new HttpError(400, "Body harus berupa objek JSON.");
  const input = body as Record<string, unknown>;
  const errors: Record<string, string> = {};
  const next: CollectionRecord = base ? { ...base } : ({ id: crypto.randomUUID() } as CollectionRecord);
  const isAuth = c.type === "auth";

  for (const [key, value] of Object.entries(input)) {
    if (isAuth && (key === "password" || key === "passwordConfirm")) continue;
    const f = c.fields.find((x) => x.name === key);
    if (!f || f.hidden) {
      errors[key] = "Field tidak dikenal.";
      continue;
    }
    if (f.system) {
      errors[key] = "Field sistem tidak bisa diisi.";
      continue;
    }
    if (isAuth && key === "verified" && auth !== "superuser") {
      errors[key] = "Hanya superuser yang boleh mengubah status verifikasi.";
      continue;
    }
    try {
      next[key] = convert(f, value, collections);
    } catch (e) {
      errors[key] = (e as Error).message;
    }
  }

  if (isAuth && (!base || "password" in input)) {
    const pw = input.password;
    if (typeof pw !== "string" || pw.length < 8) errors.password = "Minimal 8 karakter.";
    else if (input.passwordConfirm !== pw) errors.passwordConfirm = "Konfirmasi password tidak sama.";
  }

  for (const f of c.fields) {
    if (f.system || f.hidden || !f.required) continue;
    if (next[f.name] === undefined || next[f.name] === null) {
      if (!base || f.name in input) errors[f.name] ??= "Wajib diisi.";
    }
  }
  if (isAuth && typeof next.email === "string") {
    const email = next.email.toLowerCase();
    if (c.records.some((r) => r.id !== next.id && String(r.email).toLowerCase() === email)) errors.email = "Email sudah dipakai.";
  }
  if (Object.keys(errors).length) throw new HttpError(400, "Validasi gagal.", errors);

  const now = new Date().toISOString();
  if (!base) {
    for (const f of c.fields) if (next[f.name] === undefined) next[f.name] = f.type === "bool" ? false : null;
    next.created_at = now;
  }
  next.updated_at = now;
  return next;
}

// --- expand relasi (boleh bertingkat: post.owner) -------------------------------------

/** Pohon expand: nama field relation → expand di collection tujuannya. */
type ExpandTree = Map<string, ExpandTree>;

export const MAX_EXPAND_DEPTH = 6;

function parseExpand(c: Collection, collections: Collection[], raw: string | null): ExpandTree {
  const tree: ExpandTree = new Map();
  for (const path of split(raw)) {
    const parts = path.split(".");
    if (parts.length > MAX_EXPAND_DEPTH) throw new HttpError(400, `Expand maksimal ${MAX_EXPAND_DEPTH} tingkat.`, { expand: path });
    let node = tree;
    let col: Collection | undefined = c;
    for (const name of parts) {
      const f: Field | undefined = col?.fields.find((x) => x.name === name && x.type === "relation" && !x.hidden);
      if (!f) throw new HttpError(400, `“${name}” bukan field relation di ${col?.name}.`, { expand: path });
      if (!node.has(name)) node.set(name, new Map());
      node = node.get(name)!;
      col = collections.find((x) => x.name === f.relationTo);
    }
  }
  return tree;
}

/** Menempelkan `expand` ke record; relasi ke collection yang rule view-nya tidak lolos dilewati diam-diam. */
function withExpand(
  out: Record<string, unknown>,
  c: Collection,
  r: CollectionRecord,
  tree: ExpandTree,
  collections: Collection[],
  auth: AuthMode,
): Record<string, unknown> {
  const ex: Record<string, unknown> = {};
  for (const [name, sub] of tree) {
    const f = c.fields.find((x) => x.name === name);
    const target = collections.find((x) => x.name === f?.relationTo);
    const rel = target?.records.find((x) => x.id === r[name]);
    if (!target || !rel || check(target, "view", auth) !== "ok") continue;
    ex[name] = withExpand(project(target, rel), target, rel, sub, collections, auth);
  }
  if (Object.keys(ex).length) out.expand = ex;
  return out;
}

// --- router ---------------------------------------------------------------------------

function handle(collections: Collection[], req: MockRequest): { status: number; body: unknown; collections: Collection[] } {
  const url = new URL(req.url, "http://mock");
  const parts = url.pathname.split("/").filter(Boolean);

  if (url.pathname === "/api/health" && req.method === "GET") return { status: 200, body: { code: 200, message: "API sehat." }, collections };
  if (parts[0] !== "api" || parts[1] !== "collections" || !parts[2]) throw new HttpError(404, "Endpoint tidak ditemukan.");

  const c = collections.find((x) => x.name === parts[2] || x.id === parts[2]);
  if (!c) throw new HttpError(404, "Collection tidak ditemukan.");

  if (c.type === "auth" && parts.length === 4 && parts[3].startsWith("auth-")) {
    throw new HttpError(405, "Endpoint auth belum tersedia di data tiruan.");
  }
  if (parts[3] !== "records" || parts.length > 5) throw new HttpError(404, "Endpoint tidak ditemukan.");

  const id = parts[4];
  const replace = (records: CollectionRecord[]) => collections.map((x) => (x.id === c.id ? { ...x, records } : x));
  const gate = (op: RuleOperation) => {
    const r = check(c, op, req.auth);
    if (r === "unauthenticated") throw new HttpError(401, "Harus login untuk mengakses resource ini.");
    return r === "ok";
  };
  const findViewable = () => {
    const rec = c.records.find((r) => r.id === id);
    if (!rec || !gate("view")) throw new HttpError(404, "Record tidak ditemukan.");
    return rec;
  };

  if (!id) {
    if (req.method === "GET") {
      const q = url.searchParams;
      const page = intParam(q, "page", 1);
      const perPage = Math.min(intParam(q, "perPage", 30), MAX_PER_PAGE);
      let rows = gate("list") ? [...c.records] : [];
      const filter = q.get("filter");
      if (filter?.trim()) {
        try {
          const groups = parseFilter(c, filter);
          rows = rows.filter((r) => matches(r, groups));
        } catch (e) {
          throw new HttpError(400, `Filter tidak valid: ${(e as Error).message}.`, { filter });
        }
      }
      const sort = split(q.get("sort"));
      const names = new Set(visible(c).map((f) => f.name));
      for (const s of sort) {
        const name = s.replace(/^[-+]/, "");
        if (!names.has(name)) throw new HttpError(400, `Tidak bisa mengurutkan berdasarkan “${name}”.`, { sort: s });
      }
      const order = sort.length ? sort : ["-created_at"];
      rows.sort((a, b) => {
        for (const s of order) {
          const desc = s.startsWith("-");
          const name = s.replace(/^[-+]/, "");
          const d = compare(a[name] ?? null, (b[name] ?? null) as RecordValue);
          if (d !== 0) return desc ? -d : d;
        }
        return a.id.localeCompare(b.id);
      });
      const fields = split(q.get("fields"));
      for (const f of fields) if (!names.has(f)) throw new HttpError(400, `Field “${f}” tidak ada.`, { fields: f });
      const expand = parseExpand(c, collections, q.get("expand"));
      const total = rows.length;
      const items = rows
        .slice((page - 1) * perPage, page * perPage)
        .map((r) => withExpand(project(c, r, fields.length ? fields : undefined), c, r, expand, collections, req.auth));
      return { status: 200, body: { page, perPage, totalItems: total, totalPages: Math.max(1, Math.ceil(total / perPage)), items }, collections };
    }
    if (req.method === "POST") {
      if (!gate("create")) throw new HttpError(403, "Rule create menolak akses.");
      const rec = applyBody(c, req.body ?? {}, collections, null, req.auth);
      return { status: 200, body: project(c, rec), collections: replace([rec, ...c.records]) };
    }
    throw new HttpError(405, "Method tidak didukung.");
  }

  if (req.method === "GET") {
    const rec = findViewable();
    const expand = parseExpand(c, collections, url.searchParams.get("expand"));
    return { status: 200, body: withExpand(project(c, rec), c, rec, expand, collections, req.auth), collections };
  }
  if (req.method === "PATCH") {
    const rec = findViewable();
    if (!gate("update")) throw new HttpError(403, "Rule update menolak akses.");
    const next = applyBody(c, req.body ?? {}, collections, rec, req.auth);
    return { status: 200, body: project(c, next), collections: replace(c.records.map((r) => (r.id === id ? next : r))) };
  }
  if (req.method === "DELETE") {
    const rec = findViewable();
    if (!gate("delete")) throw new HttpError(403, "Rule delete menolak akses.");
    const refs = findReferences(collections, c, new Set([rec.id]));
    if (refs.length) {
      throw new HttpError(409, "Record masih dirujuk record lain.", Object.fromEntries(refs.map((r) => [`${r.collection}.${r.field}`, r.count])));
    }
    return { status: 204, body: null, collections: replace(c.records.filter((r) => r.id !== id)) };
  }
  throw new HttpError(405, "Method tidak didukung.");
}

/** Menjalankan request terhadap data tiruan, dengan jeda kecil supaya terasa seperti jaringan. */
export async function sendMock(collections: Collection[], req: MockRequest): Promise<MockResponse> {
  const started = performance.now();
  await new Promise((r) => setTimeout(r, 120 + Math.random() * 180));
  let result: { status: number; body: unknown; collections: Collection[] };
  try {
    result = handle(collections, req);
  } catch (e) {
    // Error tak terduga tidak pernah membocorkan detailnya (SQL, stack) ke klien: hanya 500 + request id.
    const err = e instanceof HttpError ? e : new HttpError(500, "Terjadi kesalahan internal.");
    result = { status: err.status, body: { code: err.status, message: err.message, data: err.data }, collections };
  }
  return {
    ...result,
    statusText: STATUS_TEXT[result.status] ?? "",
    requestId: `req_${Math.random().toString(16).slice(2, 8)}`,
    durationMs: Math.round(performance.now() - started),
  };
}
