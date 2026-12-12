import { defineConfig } from "@playwright/test";

// Uji quickstart terhadap server yang SUDAH berjalan (`kancil dev`, dijalankan scripts/quickstart-smoke.sh;
// skrip itu yang memegang siklus hidup server, jadi tidak ada webServer di sini). Variabel lingkungan:
//   QUICKSTART_URL      alamat server (bawaan http://127.0.0.1:8090)
//   QUICKSTART_TIMINGS  path JSON tempat waktu tiap langkah ditulis
//   E2E_CHROMIUM        path Chromium bila bukan bawaan Playwright
export default defineConfig({
  testDir: "./e2e-quickstart",
  fullyParallel: false,
  workers: 1,
  retries: 0,
  timeout: 120_000,
  reporter: [["list"]],
  use: {
    baseURL: process.env.QUICKSTART_URL ?? "http://127.0.0.1:8090",
    trace: "off",
    screenshot: "only-on-failure",
    launchOptions: { executablePath: process.env.E2E_CHROMIUM || undefined },
  },
  outputDir: "test-results/quickstart",
});
