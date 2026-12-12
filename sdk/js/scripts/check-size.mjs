// Anggaran ukuran bundle: ESM minified + gzip harus < 15 KB (PRD V05-02). `node scripts/check-size.mjs [batasKB]`
import { readFileSync } from "node:fs";
import { gzipSync } from "node:zlib";
import { fileURLToPath } from "node:url";

const limitKB = Number(process.argv[2] ?? 15);
let failed = false;
for (const f of ["dist/index.js", "dist/index.cjs"]) {
  const buf = readFileSync(fileURLToPath(new URL(`../${f}`, import.meta.url)));
  const gz = gzipSync(buf, { level: 9 }).length;
  const ok = gz < limitKB * 1024;
  console.log(`${ok ? "ok  " : "GAGAL"} ${f}: ${(buf.length / 1024).toFixed(2)} KB mentah, ${(gz / 1024).toFixed(2)} KB gzip (batas ${limitKB} KB)`);
  if (!ok) failed = true;
}
process.exit(failed ? 1 : 0);
