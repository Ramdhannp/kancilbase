// Memastikan bundle production tidak memuat sisa lapisan data tiruan.
//
//   node scripts/check-no-mock.mjs    # jalankan setelah npm run build
//
// Memindai semua berkas ui/dist (JS/CSS/HTML) mencari penanda khas data tiruan: kunci
// localStorage tiruan, pembangkit data palsu, penanda demo galat di URL, dan teks "data tiruan".
// Keluar dengan kode 1 bila ada yang ditemukan.
import { existsSync, readFileSync, readdirSync, statSync } from "node:fs";
import { dirname, join, relative } from "node:path";
import { fileURLToPath } from "node:url";

const root = dirname(dirname(fileURLToPath(import.meta.url)));
const dist = join(root, "dist");
if (!existsSync(join(dist, "index.html"))) {
  console.error("ui/dist/index.html tidak ada; jalankan npm run build dulu.");
  process.exit(2);
}

const MARKERS = ["kb_mock_", "data tiruan", "mockServer", "initialRuleLogs", "fakeUuid", "?server=down", "?server=error", "evalRule", "parseRule", "RuleSyntaxError"];

function* walk(dir) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) yield* walk(p);
    else if (/\.(js|css|html|map)$/.test(name)) yield p;
  }
}

const hits = [];
for (const file of walk(dist)) {
  const text = readFileSync(file, "utf8");
  for (const m of MARKERS) if (text.includes(m)) hits.push(`${relative(root, file)}: ${m}`);
}

if (hits.length > 0) {
  console.error("❌ Penanda data tiruan ditemukan di bundle:\n" + hits.map((h) => `  - ${h}`).join("\n"));
  process.exit(1);
}
console.log(`✅ Bundle bebas penanda data tiruan (${MARKERS.length} penanda diperiksa).`);
