// Anggaran ukuran admin UI: jumlah ukuran gzip semua berkas di ui/dist harus <= 1,5 MB.
//
//   node scripts/check-size.mjs                  # pakai anggaran bawaan
//   UI_BUDGET_BYTES=100000 node scripts/check-size.mjs   # uji gerbang dengan anggaran lain
//
// Mengeluarkan tabel per berkas, menulisnya ke $GITHUB_STEP_SUMMARY bila ada, dan keluar dengan
// kode 1 bila total melebihi anggaran.
import { appendFileSync, existsSync, readFileSync, readdirSync, statSync } from "node:fs";
import { dirname, join, relative } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";

const MB = 1024 * 1024;
const DEFAULT_BUDGET = 1.5 * MB;

const root = dirname(dirname(fileURLToPath(import.meta.url)));
const dist = join(root, "dist");

const envBudget = process.env.UI_BUDGET_BYTES;
const budget = envBudget ? Number(envBudget) : DEFAULT_BUDGET;
if (!Number.isFinite(budget) || budget <= 0) {
  console.error(`UI_BUDGET_BYTES tidak valid: ${envBudget}`);
  process.exit(2);
}
if (!existsSync(join(dist, "index.html"))) {
  console.error("ui/dist/index.html tidak ada; jalankan npm run build dulu.");
  process.exit(2);
}

function walk(dir) {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name);
    return statSync(p).isDirectory() ? walk(p) : [p];
  });
}

const rows = walk(dist)
  .map((p) => {
    const raw = readFileSync(p);
    return { file: relative(dist, p).split("\\").join("/"), raw: raw.length, gzip: gzipSync(raw, { level: 9 }).length };
  })
  .sort((a, b) => b.gzip - a.gzip);

const total = rows.reduce((n, r) => n + r.gzip, 0);
const totalRaw = rows.reduce((n, r) => n + r.raw, 0);
const ok = total <= budget;
const kb = (n) => (n / 1024).toFixed(1);
const mb = (n) => (n / MB).toFixed(2);

const lines = [
  `## Ukuran admin UI`,
  "",
  `| Berkas | Mentah (KB) | Gzip (KB) |`,
  `| --- | ---: | ---: |`,
  ...rows.map((r) => `| \`${r.file}\` | ${kb(r.raw)} | ${kb(r.gzip)} |`),
  `| **Total** | **${kb(totalRaw)}** | **${kb(total)}** |`,
  "",
  `${ok ? "✅" : "❌"} Gzip total ${mb(total)} MB dari anggaran ${mb(budget)} MB (${((total / budget) * 100).toFixed(1)}%).`,
  "",
];
const text = lines.join("\n");
console.log(text);
if (process.env.GITHUB_STEP_SUMMARY) appendFileSync(process.env.GITHUB_STEP_SUMMARY, text + "\n");

if (!ok) {
  console.error(`Admin UI melebihi anggaran: ${mb(total)} MB gzip > ${mb(budget)} MB. Kurangi dependensi atau pecah kode.`);
  process.exit(1);
}
