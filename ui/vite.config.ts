/// <reference types="vitest/config" />
import { fileURLToPath, URL } from "node:url";
import { defineConfig, loadEnv } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

export default defineConfig(({ mode }) => {
  // `npm run dev` bekerja dengan `kancil dev` (port 8090); ganti lewat KANCIL_DEV_API.
  const target = loadEnv(mode, process.cwd(), "KANCIL_").KANCIL_DEV_API || "http://localhost:8090";
  return {
    plugins: [react(), tailwindcss()],
    resolve: {
      alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) },
    },
    // Admin UI disajikan oleh binary Go di bawah /_/ (go:embed).
    base: "/_/",
    server: { proxy: { "/api": { target, changeOrigin: false } } },
    test: { environment: "node", include: ["src/**/*.test.ts"] },
  };
});
