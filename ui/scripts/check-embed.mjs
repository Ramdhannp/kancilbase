// Memastikan internal/webui/dist (yang di-embed binary Go, berkas .gz) sama persis dengan hasil
// build di ui/dist: himpunan berkas dan isi setelah dekompresi (berkas .gitkeep diabaikan).
// Jalankan setelah "npm run build:embed". Keluar dengan kode 1 bila ada selisih.
import { createHash } from "node:crypto";
import { existsSync, readFileSync, readdirSync, statSync } from "node:fs";
import { dirname, join, relative } from "node:path";
import { fileURLToPath } from "node:url";
import { gunzipSync } from "node:zlib";

const root = dirname(dirname(fileURLToPath(import.meta.url)));
const built = join(root, "dist");
const embedded = join(root, "..", "internal", "webui", "dist");

for (const [name, file] of [["ui/dist/index.html", join(built, "index.html")], ["internal/webui/dist/index.html.gz", join(embedded, "index.html.gz")]]) {
  if (!existsSync(file)) {
    console.error(`${name} tidak ada; jalankan npm run build:embed dulu.`);
    process.exit(2);
  }
}

const sha = (buf) => createHash("sha256").update(buf).digest("hex");

function hashes(dir, unzip) {
  const out = new Map();
  const walk = (d) => {
    for (const name of readdirSync(d)) {
      const p = join(d, name);
      if (statSync(p).isDirectory()) walk(p);
      else if (name !== ".gitkeep") {
        let rel = relative(dir, p).split("\\").join("/");
        let buf = readFileSync(p);
        if (unzip) {
          if (!rel.endsWith(".gz")) {
            out.set(rel, "bukan-gz");
            continue;
          }
          rel = rel.slice(0, -3);
          try {
            buf = gunzipSync(buf);
          } catch {
            out.set(rel, "gzip-rusak");
            continue;
          }
        }
        out.set(rel, sha(buf));
      }
    }
  };
  walk(dir);
  return out;
}

const a = hashes(built, false);
const b = hashes(embedded, true);
const problems = [];
for (const [f, h] of a) {
  if (!b.has(f)) problems.push(`hilang di internal/webui/dist: ${f}.gz`);
  else if (b.get(f) !== h) problems.push(`isi berbeda: ${f}`);
}
for (const f of b.keys()) if (!a.has(f)) problems.push(`berlebih di internal/webui/dist: ${f}`);

if (problems.length) {
  console.error("internal/webui/dist tidak sama dengan hasil build ui/dist:\n  " + problems.join("\n  "));
  console.error("Perbaiki dengan: cd ui && npm run build:embed");
  process.exit(1);
}
console.log(`internal/webui/dist identik dengan ui/dist (${a.size} berkas, tersimpan gzip).`);
