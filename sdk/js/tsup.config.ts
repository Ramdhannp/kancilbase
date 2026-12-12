import { defineConfig } from "tsup";

// ESM + CJS + d.ts. Tanpa dependensi runtime; target ES2020 supaya jalan di Node 18+ dan peramban modern.
export default defineConfig({
  entry: ["src/index.ts"],
  format: ["esm", "cjs"],
  dts: true,
  target: "es2020",
  platform: "neutral",
  sourcemap: true,
  clean: true,
  minify: true,
  treeshake: true,
  outExtension: ({ format }) => ({ js: format === "cjs" ? ".cjs" : ".js" }),
});
