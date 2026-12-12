import { defineConfig } from "vitest/config";

// Tes integrasi terhadap server `kancil` sungguhan + Postgres. Variabel lingkungan:
//   KANCIL_BIN                 path binary `kancil` (wajib)
//   KANCIL_TEST_DATABASE_URL   DSN Postgres KOSONG yang boleh diisi tes (wajib)
//   KANCIL_IT_PORT             port server (bawaan 8199)
// Dijalankan terhadap hasil build (`dist/`), yaitu paket yang akan dipublikasikan.
export default defineConfig({
  test: {
    include: ["integration/**/*.test.ts"],
    globalSetup: ["integration/global-setup.ts"],
    environment: "node",
    fileParallelism: false, // satu server, satu database
    testTimeout: 30_000,
    hookTimeout: 60_000,
  },
});
