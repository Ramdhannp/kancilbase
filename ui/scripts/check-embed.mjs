// Memastikan internal/webui/dist (yang di-embed binary Go) sama persis dengan hasil build di
// ui/dist: himpunan berkas dan isinya (berkas .gitkeep diabaikan). Jalankan setelah
// "npm run build:embed". Keluar dengan kode 1 bila ada selisih.
import { createHash } from "node:crypto";
import { existsSync, readFileSync, readdirSync, statSync } from "node:fs";
import { dirname, join, relative } from "node:path";
import { fileURLToPath } from "node:url";

const root = dirname(dirname(fileURLToPath(import.meta.url)));
const built = join(root, "dist");
const embedded = join(root, "..", "internal", "webui", "dist");

for (const [name, dir] of [["ui/dist", built], ["internal/webui/dist", embedded]]) {
  if (!existsSync(join(dir, "index.html"))) {
    console.error(`${name}/index.html tidak ada; jalankan npm run build:embed dulu.`);
    process.exit(2);
  }
}

function hashes(dir) {
  const out = new Map();
  const walk = (d) => {
    for (const name of readdirSync(d)) {
      const p = join(d, name);
      if (statSync(p).isDirectory()) walk(p);
      else if (name !== ".gitkeep") out.set(relative(dir, p).split("\\").join("/"), createHash("sha256").update(readFileSync(p)).digest("hex"));
    }
  };
  walk(dir);
  return out;
}

const a = hashes(built);
const b = hashes(embedded);
const problems = [];
for (const [f, h] of a) {
  if (!b.has(f)) problems.push(`hilang di internal/webui/dist: ${f}`);
  else if (b.get(f) !== h) problems.push(`isi berbeda: ${f}`);
}
for (const f of b.keys()) if (!a.has(f)) problems.push(`berlebih di internal/webui/dist: ${f}`);

if (problems.length) {
  console.error("internal/webui/dist tidak sama dengan hasil build ui/dist:\n  " + problems.join("\n  "));
  console.error("Perbaiki dengan: cd ui && npm run build:embed");
  process.exit(1);
}
console.log(`internal/webui/dist identik dengan ui/dist (${a.size} berkas).`);
