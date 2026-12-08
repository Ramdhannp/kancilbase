// Contoh endpoint REST per collection, mengikuti PRD bagian 2.3.
import type { Collection, Field, RecordValue, RuleOperation } from "@/data/types";

export const BASE_URL = "http://localhost:8090";

export type HttpMethod = "GET" | "POST" | "PATCH" | "DELETE";

export interface Endpoint {
  id: string;
  method: HttpMethod;
  path: string;
  title: string;
  /** Operasi rule yang menjaga endpoint ini (tidak ada untuk endpoint auth). */
  op?: RuleOperation;
  description: string;
  curl: string;
  /** Contoh pemanggilan dengan fetch bawaan browser/Node. */
  fetch: string;
  /** Contoh dengan JS SDK `kancilbase` (rilis v0.5). */
  sdk: string;
  responseStatus: string;
  response: string | null;
  statuses: { code: number; text: string }[];
}

export type Access = { kind: "locked" | "public" | "login" | "conditional"; label: string };

export function ruleAccess(rule: string | null): Access {
  if (rule === null) return { kind: "locked", label: "Hanya superuser" };
  const r = rule.trim();
  if (r === "@public") return { kind: "public", label: "Publik" };
  if (/^@request\.auth\.id\s*!=\s*""$/.test(r)) return { kind: "login", label: "Harus login" };
  return { kind: "conditional", label: "Bersyarat" };
}

function sampleValue(f: Field): RecordValue {
  switch (f.type) {
    case "number":
      return 42;
    case "bool":
      return true;
    case "date":
      return "2026-12-01T09:00:00.000Z";
    case "json":
      return { kunci: "nilai" };
    case "relation":
      return "8c1f2d3e-4b5a-4c6d-9e7f-0a1b2c3d4e5f";
    case "select":
      return f.options?.[0] ?? null;
    case "file":
      return "dokumen_a1b2c3.png";
    default:
      return f.name === "email" ? "rani@contoh.id" : `contoh ${f.name}`;
  }
}

/** Record contoh tanpa field hidden — bentuk yang benar-benar dikirim API. */
export function sampleRecord(c: Collection): Record<string, RecordValue> {
  const first = c.records[0];
  const out: Record<string, RecordValue> = {};
  for (const f of c.fields) {
    if (f.hidden) continue;
    out[f.name] = first ? (first[f.name] ?? null) : f.name === "id" ? "3f9a7c2e-1d4b-4e8a-b6c5-7d2e9f0a1b3c" : sampleValue(f);
  }
  return out;
}

/** Body contoh untuk create: field yang bisa diisi, dengan nilai contoh. */
function sampleBody(c: Collection): Record<string, RecordValue> {
  const body: Record<string, RecordValue> = {};
  for (const f of c.fields) {
    if (f.system || f.hidden) continue;
    body[f.name] = sampleValue(f);
  }
  if (c.type === "auth") {
    body.email = "rani@contoh.id";
    body.password = "rahasia123";
    body.passwordConfirm = "rahasia123";
  }
  return body;
}

const json = (v: unknown) => JSON.stringify(v, null, 2);
/** Escape untuk dipakai di dalam '...' pada shell. */
const shellQuote = (s: string) => `'${s.replace(/'/g, `'\\''`)}'`;

function curl(method: HttpMethod, url: string, opts: { auth?: boolean; body?: unknown } = {}) {
  const lines = [method === "GET" ? `curl ${shellQuote(url)}` : `curl -X ${method} ${shellQuote(url)}`];
  if (opts.auth) lines.push(`  -H "Authorization: Bearer $TOKEN"`);
  if (opts.body !== undefined) {
    lines.push(`  -H "Content-Type: application/json"`);
    lines.push(`  -d ${shellQuote(JSON.stringify(opts.body))}`);
  }
  return lines.join(" \\\n");
}

function fetchSnippet(method: HttpMethod, url: string, opts: { auth?: boolean; body?: unknown } = {}) {
  const headers: string[] = [];
  if (opts.auth) headers.push("Authorization: `Bearer ${token}`");
  if (opts.body !== undefined) headers.push('"Content-Type": "application/json"');
  const init: string[] = [];
  if (method !== "GET") init.push(`  method: "${method}",`);
  if (headers.length) init.push(`  headers: { ${headers.join(", ")} },`);
  if (opts.body !== undefined) init.push(`  body: JSON.stringify(${JSON.stringify(opts.body, null, 2).replace(/\n/g, "\n  ")}),`);
  const call = init.length ? `await fetch("${url}", {\n${init.join("\n")}\n})` : `await fetch("${url}")`;
  return `const res = ${call}\nif (!res.ok) throw await res.json() // { code, message, data }${method === "DELETE" ? "" : "\nconst data = await res.json()"}`;
}

const SDK_INIT = `import KancilBase from "kancilbase"\n\nconst kb = new KancilBase("${BASE_URL}")\n`;

type SdkAuth = false | "superuser" | { collection: string };

function sdkSnippet(lines: string, auth: SdkAuth = false) {
  const login =
    auth === "superuser"
      ? `// Rule kosong: hanya superuser yang boleh.\nawait kb.admins.authWithPassword(email, password)\n\n`
      : auth
        ? `// Login dulu; token disimpan & diperbarui otomatis oleh SDK.\nawait kb.collection("${auth.collection}").authWithPassword(email, password)\n\n`
        : "";
  return `${SDK_INIT}\n${login}${lines}`;
}

const UNAUTHORIZED = { code: 401, text: "Belum login, token tidak valid, atau kedaluwarsa" };

export function buildEndpoints(c: Collection): Endpoint[] {
  const base = `/api/collections/${c.name}/records`;
  const url = (p: string) => `${BASE_URL}${p}`;
  const needsAuth = (op: RuleOperation) => ruleAccess(c.rules[op]).kind !== "public";
  const record = sampleRecord(c);
  const body = sampleBody(c);
  const total = c.records.length;
  const firstEditable = c.fields.find((f) => !f.system && !f.hidden);
  const patchBody = firstEditable ? { [firstEditable.name]: sampleValue(firstEditable) } : {};
  // Login yang dibutuhkan contoh SDK: tidak ada (publik), superuser (rule kosong), atau akun aplikasi.
  const sdkAuth = (op: RuleOperation): SdkAuth =>
    c.rules[op] === null ? "superuser" : needsAuth(op) ? { collection: c.type === "auth" ? c.name : "users" } : false;

  const endpoints: Endpoint[] = [
    {
      id: "list",
      method: "GET",
      path: base,
      title: "List record",
      op: "list",
      description: "Daftar record dengan filter, sort, pagination, expand relasi, dan pilihan kolom. Baris yang tidak lolos rule tersaring diam-diam.",
      curl: curl("GET", url(`${base}?page=1&perPage=30&sort=-created_at`), { auth: needsAuth("list") }),
      fetch: fetchSnippet("GET", url(`${base}?page=1&perPage=30&sort=-created_at`), { auth: needsAuth("list") }),
      sdk: sdkSnippet(`const list = await kb.collection("${c.name}").getList(1, 30, { sort: "-created_at" })`, sdkAuth("list")),
      responseStatus: "200 OK",
      response: json({ page: 1, perPage: 30, totalItems: total, totalPages: Math.max(1, Math.ceil(total / 30)), items: [record] }),
      statuses: [{ code: 200, text: "Selalu 200; record yang tidak boleh dilihat tidak ikut" }, UNAUTHORIZED],
    },
    {
      id: "view",
      method: "GET",
      path: `${base}/{id}`,
      title: "Lihat record",
      op: "view",
      description: "Satu record berdasarkan id. Bila rule view tidak lolos, dibalas 404 supaya keberadaan record tidak bocor.",
      curl: curl("GET", url(`${base}/${record.id}`), { auth: needsAuth("view") }),
      fetch: fetchSnippet("GET", url(`${base}/${record.id}`), { auth: needsAuth("view") }),
      sdk: sdkSnippet(`const record = await kb.collection("${c.name}").getOne("${record.id}")`, sdkAuth("view")),
      responseStatus: "200 OK",
      response: json(record),
      statuses: [{ code: 200, text: "Record ditemukan" }, UNAUTHORIZED, { code: 404, text: "Tidak ada, atau tidak lolos rule view" }],
    },
    {
      id: "create",
      method: "POST",
      path: base,
      title: "Buat record",
      op: "create",
      description:
        c.type === "auth"
          ? "Mendaftarkan pengguna baru. Password disimpan sebagai hash argon2id dan tidak pernah dikirim balik."
          : "Membuat record baru. Bila rule create tidak lolos, transaksi di-rollback dan tidak ada baris tersimpan.",
      curl: curl("POST", url(base), { auth: needsAuth("create"), body }),
      fetch: fetchSnippet("POST", url(base), { auth: needsAuth("create"), body }),
      sdk: sdkSnippet(`const record = await kb.collection("${c.name}").create(${json(body)})`, c.type === "auth" && c.rules.create !== null ? false : sdkAuth("create")),
      responseStatus: "200 OK",
      response: json(record),
      statuses: [{ code: 200, text: "Record dibuat" }, { code: 400, text: "Validasi field gagal" }, UNAUTHORIZED, { code: 403, text: "Rule create menolak (rollback)" }],
    },
    {
      id: "update",
      method: "PATCH",
      path: `${base}/{id}`,
      title: "Ubah record",
      op: "update",
      description: "Mengubah sebagian field. Rule update dinilai terhadap data SEBELUM diubah; nilai baru divalidasi lewat @request.body.*.",
      curl: curl("PATCH", url(`${base}/${record.id}`), { auth: needsAuth("update"), body: patchBody }),
      fetch: fetchSnippet("PATCH", url(`${base}/${record.id}`), { auth: needsAuth("update"), body: patchBody }),
      sdk: sdkSnippet(`const record = await kb.collection("${c.name}").update("${record.id}", ${json(patchBody)})`, sdkAuth("update")),
      responseStatus: "200 OK",
      response: json({ ...record, ...patchBody }),
      statuses: [
        { code: 200, text: "Record diperbarui" },
        { code: 400, text: "Validasi field gagal" },
        UNAUTHORIZED,
        { code: 403, text: "Boleh dilihat, tapi rule update menolak" },
        { code: 404, text: "Tidak ada, atau tidak lolos rule view" },
      ],
    },
    {
      id: "delete",
      method: "DELETE",
      path: `${base}/{id}`,
      title: "Hapus record",
      op: "delete",
      description: "Menghapus record. Gagal bila record masih dirujuk record lain lewat relation.",
      curl: curl("DELETE", url(`${base}/${record.id}`), { auth: needsAuth("delete") }),
      fetch: fetchSnippet("DELETE", url(`${base}/${record.id}`), { auth: needsAuth("delete") }),
      sdk: sdkSnippet(`await kb.collection("${c.name}").delete("${record.id}")`, sdkAuth("delete")),
      responseStatus: "204 No Content",
      response: null,
      statuses: [
        { code: 204, text: "Record dihapus" },
        UNAUTHORIZED,
        { code: 403, text: "Boleh dilihat, tapi rule delete menolak" },
        { code: 404, text: "Tidak ada, atau tidak lolos rule view" },
        { code: 409, text: "Masih dirujuk record lain" },
      ],
    },
  ];

  if (c.type === "auth") {
    const authBase = `/api/collections/${c.name}`;
    endpoints.push(
      {
        id: "auth-with-password",
        method: "POST",
        path: `${authBase}/auth-with-password`,
        title: "Login email & password",
        description: "Mengembalikan access token (JWT, berumur pendek) dan refresh token. Dibatasi rate limit per instance.",
        curl: curl("POST", url(`${authBase}/auth-with-password`), { body: { identity: "rani@contoh.id", password: "rahasia123" } }),
        fetch: fetchSnippet("POST", url(`${authBase}/auth-with-password`), { body: { identity: "rani@contoh.id", password: "rahasia123" } }),
        sdk: sdkSnippet(`const { token, record } = await kb.collection("${c.name}").authWithPassword("rani@contoh.id", "rahasia123")`),
        responseStatus: "200 OK",
        response: json({ token: "eyJhbGciOiJIUzI1NiIs…", refreshToken: "rt_9f8e7d6c…", record }),
        statuses: [{ code: 200, text: "Login berhasil" }, { code: 400, text: "Email atau password salah" }, { code: 429, text: "Terlalu banyak percobaan" }],
      },
      {
        id: "auth-refresh",
        method: "POST",
        path: `${authBase}/auth-refresh`,
        title: "Perbarui token",
        description: "Menukar refresh token dengan access token baru. Refresh token lama dicabut.",
        curl: curl("POST", url(`${authBase}/auth-refresh`), { body: { refreshToken: "rt_9f8e7d6c…" } }),
        fetch: fetchSnippet("POST", url(`${authBase}/auth-refresh`), { body: { refreshToken: "rt_9f8e7d6c…" } }),
        sdk: sdkSnippet(`// SDK memperbarui token sendiri sebelum kedaluwarsa; panggil manual bila perlu.\nawait kb.collection("${c.name}").authRefresh()`),
        responseStatus: "200 OK",
        response: json({ token: "eyJhbGciOiJIUzI1NiIs…", refreshToken: "rt_1a2b3c4d…", record }),
        statuses: [{ code: 200, text: "Token baru" }, UNAUTHORIZED],
      },
      {
        id: "auth-logout",
        method: "POST",
        path: `${authBase}/auth-logout`,
        title: "Logout",
        description: "Mencabut sesi yang sedang dipakai.",
        curl: curl("POST", url(`${authBase}/auth-logout`), { auth: true }),
        fetch: fetchSnippet("POST", url(`${authBase}/auth-logout`), { auth: true }),
        sdk: sdkSnippet(`await kb.collection("${c.name}").logout()`),
        responseStatus: "204 No Content",
        response: null,
        statuses: [{ code: 204, text: "Sesi dicabut" }, UNAUTHORIZED],
      },
    );
  }

  return endpoints;
}

export const LIST_PARAMS: { name: string; example: string; text: string }[] = [
  { name: "page", example: "1", text: "Halaman, mulai dari 1" },
  { name: "perPage", example: "30", text: "Jumlah record per halaman" },
  { name: "filter", example: "(status='published' && created_at>='2026-01-01')", text: "Kondisi dengan sintaks rule" },
  { name: "sort", example: "-created_at,title", text: "Urutan; awalan - untuk menurun" },
  { name: "expand", example: "owner", text: "Ikut ambil record relasi" },
  { name: "fields", example: "id,title", text: "Pilih kolom yang dikirim" },
];
