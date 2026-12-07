// Menyalin hasil build (ui/dist) ke internal/webui/dist supaya ikut di-embed binary Go.
// dist/.gitkeep di folder tujuan dipertahankan (folder itu harus ada agar go build jalan).
import { cpSync, existsSync, readdirSync, rmSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const root = dirname(dirname(fileURLToPath(import.meta.url)));
const src = join(root, "dist");
const dst = join(root, "..", "internal", "webui", "dist");

if (!existsSync(join(src, "index.html"))) {
  console.error("ui/dist/index.html tidak ada; jalankan npm run build dulu.");
  process.exit(1);
}
for (const name of readdirSync(dst)) {
  if (name !== ".gitkeep") rmSync(join(dst, name), { recursive: true, force: true });
}
cpSync(src, dst, { recursive: true });
console.log("Admin UI disalin ke internal/webui/dist");
