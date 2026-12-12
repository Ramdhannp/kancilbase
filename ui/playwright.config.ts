import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { defineConfig } from "@playwright/test";

// E2E terhadap binary kancil nyata + Postgres. Variabel lingkungan:
//   E2E_BIN           path binary `kancil` (bawaan: ../kancil)
//   E2E_DATABASE_URL  DSN Postgres KOSONG yang boleh diisi tes (wajib)
//   E2E_PORT          port server (bawaan 8099)
const port = Number(process.env.E2E_PORT ?? 8099);
const bin = resolve(process.cwd(), process.env.E2E_BIN ?? "../kancil");
const dsn = process.env.E2E_DATABASE_URL ?? "";
const dir = mkdtempSync(join(tmpdir(), "kancil-e2e-"));

export default defineConfig({
  testDir: "./e2e",
  // Satu alur berurutan di atas satu database: tidak paralel.
  fullyParallel: false,
  workers: 1,
  retries: 0,
  timeout: 60_000,
  reporter: [["list"]],
  use: { baseURL: `http://127.0.0.1:${port}`, trace: "off", screenshot: "only-on-failure", launchOptions: { executablePath: process.env.E2E_CHROMIUM || undefined } },
  webServer: {
    command: `${bin} serve --http 127.0.0.1:${port} --migrations-dir ${join(dir, "migrations")}`,
    url: `http://127.0.0.1:${port}/api/health`,
    reuseExistingServer: false,
    timeout: 60_000,
    env: { DATABASE_URL: dsn, KANCIL_ENV: "dev", PATH: process.env.PATH ?? "" },
    cwd: dir,
  },
});
