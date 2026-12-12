// Menyalin hasil build (ui/dist) ke internal/webui/dist supaya ikut di-embed binary Go.
// Setiap berkas disimpan terkompresi gzip sebagai <nama>.gz (binary lebih kecil ±0,7 MB; server
// menyajikannya dengan Content-Encoding: gzip, lihat internal/webui). dist/.gitkeep di folder
// tujuan dipertahankan (folder itu harus ada agar go build jalan).
//
//   node scripts/embed.mjs                 # tujuan bawaan: ../internal/webui/dist
//   node scripts/embed.mjs <folder-tujuan> # dipakai Dockerfile
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";

const root = dirname(dirname(fileURLToPath(import.meta.url)));
const src = join(root, "dist");
const dst = process.argv[2] ? resolve(process.argv[2]) : join(root, "..", "internal", "webui", "dist");

if (!existsSync(join(src, "index.html"))) {
  console.error("ui/dist/index.html tidak ada; jalankan npm run build dulu.");
  process.exit(1);
}
mkdirSync(dst, { recursive: true });
for (const name of readdirSync(dst)) {
  if (name !== ".gitkeep") rmSync(join(dst, name), { recursive: true, force: true });
}

function walk(dir) {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name);
    return statSync(p).isDirectory() ? walk(p) : [p];
  });
}

let count = 0;
for (const file of walk(src)) {
  const out = join(dst, relative(src, file) + ".gz");
  mkdirSync(dirname(out), { recursive: true });
  // mtime tidak ikut ditulis (header gzip Node memakai 0): hasil sama untuk masukan yang sama.
  writeFileSync(out, gzipSync(readFileSync(file), { level: 9 }));
  count++;
}
console.log(`Admin UI disalin ke ${relative(process.cwd(), dst) || dst} (${count} berkas, gzip)`);
