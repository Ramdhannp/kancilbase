import { spawn, type ChildProcess } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import type { TestProject } from "vitest/node";

export const ADMIN = { email: "admin@contoh.id", password: "Kancil-Integr-2026!" };
export const ORIGIN = "http://app.test";

declare module "vitest" {
  export interface ProvidedContext {
    baseUrl: string;
    adminToken: string;
  }
}

async function req(base: string, method: string, path: string, token: string | undefined, body?: unknown): Promise<unknown> {
  const res = await fetch(base + path, {
    method,
    headers: { "Content-Type": "application/json", ...(token ? { Authorization: `Bearer ${token}` } : {}) },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await res.text();
  if (!res.ok) throw new Error(`${method} ${path} → ${res.status} ${text}`);
  return text ? JSON.parse(text) : undefined;
}

export default async function setup(project: TestProject): Promise<() => Promise<void>> {
  const bin = process.env.KANCIL_BIN;
  const dsn = process.env.KANCIL_TEST_DATABASE_URL;
  if (!bin || !dsn) {
    // Di CI tidak boleh diam-diam dilewati; lokal hanya peringatan jelas.
    const msg = "Tes integrasi butuh KANCIL_BIN (binary kancil) dan KANCIL_TEST_DATABASE_URL (Postgres kosong).";
    if (process.env.CI) throw new Error(msg);
    throw new Error(`${msg} Lihat sdk/js/README.md bagian Pengembangan.`);
  }
  const port = Number(process.env.KANCIL_IT_PORT ?? 8199);
  const base = `http://127.0.0.1:${port}`;
  const dir = mkdtempSync(join(tmpdir(), "kancil-sdk-it-"));
  const logFile = join(dir, "server.log");
  const out = await import("node:fs").then((fs) => fs.openSync(logFile, "a"));

  const proc: ChildProcess = spawn(resolve(bin), ["serve", "--http", `127.0.0.1:${port}`, "--migrations-dir", join(dir, "migrations"), "--storage-dir", join(dir, "storage"), "--cors-origins", ORIGIN], {
    cwd: dir,
    env: { PATH: process.env.PATH ?? "", DATABASE_URL: dsn, KANCIL_ENV: "dev" },
    stdio: ["ignore", out, out],
  });
  let exited: number | null = null;
  proc.on("exit", (c) => (exited = c ?? -1));
  const dump = () => { try { return readFileSync(logFile, "utf8").slice(-4000); } catch { return ""; } };

  for (let i = 0; ; i++) {
    if (exited !== null) throw new Error(`kancil berhenti (kode ${exited}) sebelum siap:\n${dump()}`);
    try {
      if ((await fetch(`${base}/api/health`)).ok) break;
    } catch {
      // belum siap
    }
    if (i > 120) throw new Error(`kancil tidak siap dalam 30 dtk:\n${dump()}`);
    await new Promise((r) => setTimeout(r, 250));
  }

  // Data awal lewat API admin: superuser, posts (field biasa, relasi, berkas tunggal & banyak), notes (butuh login), pendaftaran terbuka.
  const setupRes = (await req(base, "POST", "/api/admin/setup", undefined, { ...ADMIN, confirm: ADMIN.password })) as { token: string };
  const t = setupRes.token;
  await req(base, "POST", "/api/admin/collections", t, { name: "posts" });
  for (const f of [
    { name: "title", type: "text", required: true },
    { name: "views", type: "number" },
    { name: "status", type: "select", options: ["draft", "published"] },
    { name: "owner", type: "relation", relationTo: "users" },
    { name: "cover", type: "file", maxSizeMB: 1, mimeTypes: ["image/*"] },
    { name: "fotos", type: "file", maxFiles: 3, mimeTypes: ["image/*"] },
    { name: "banner", type: "file", public: true, mimeTypes: ["image/*"] },
  ]) await req(base, "POST", "/api/admin/collections/posts/fields", t, f);
  await req(base, "PATCH", "/api/admin/collections/posts/rules", t, {
    rules: { list: "@public", view: "@public", create: '@request.auth.id != ""', update: "owner = @request.auth.id", delete: "owner = @request.auth.id" },
  });
  await req(base, "PATCH", "/api/admin/collections/users/rules", t, { rules: { create: "@public", view: '@request.auth.id != ""' } });
  await req(base, "POST", "/api/admin/collections", t, { name: "notes" });
  await req(base, "POST", "/api/admin/collections/notes/fields", t, { name: "body", type: "text" });
  await req(base, "PATCH", "/api/admin/collections/notes/rules", t, { rules: { list: '@request.auth.id != ""', view: '@request.auth.id != ""' } });

  project.provide("baseUrl", base);
  project.provide("adminToken", t);

  return async () => {
    proc.kill("SIGTERM");
    await new Promise<void>((r) => { proc.on("exit", () => r()); setTimeout(() => { proc.kill("SIGKILL"); r(); }, 5000); });
    if (process.env.KANCIL_IT_KEEP_LOG) console.log(dump());
    rmSync(dir, { recursive: true, force: true });
  };
}
