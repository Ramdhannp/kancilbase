// Merekam GIF demo README: terminal (quickstart) → aplikasi berjalan → realtime antartab.
//   Bagian terminal = cuplikan keluaran nyata `kancil dev` dan `vite` yang dirender ulang sebagai
//   halaman HTML (Playwright tidak bisa merekam terminal sungguhan). Bagian peramban = aplikasi asli.
// Butuh kancil + Vite berjalan seperti README, ffmpeg di PATH, dan peramban Playwright.
//   APP_URL=http://127.0.0.1:5173 OUT=../../docs/assets/notes-demo.gif node e2e/record-demo.mjs
import { chromium } from "playwright";
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";

const APP = process.env.APP_URL ?? "http://127.0.0.1:5173";
const OUT = resolve(process.env.OUT ?? "notes-demo.gif");
const W = 800, H = 540;
const run = Date.now().toString(36);
const dir = mkdtempSync(join(tmpdir(), "kb-demo-"));
const frames = []; // { file, ms }
let n = 0;

const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH || undefined });
const ctx = await browser.newContext({ viewport: { width: W, height: H }, deviceScaleFactor: 1 });
const page = await ctx.newPage();
page.on("dialog", (d) => d.accept());

async function shot(ms) {
  const file = join(dir, `f${String(n++).padStart(3, "0")}.png`);
  await page.screenshot({ path: file });
  frames.push({ file, ms });
}
const esc = (s) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;");

// ---- terminal ----
const KANCIL_OUT = [
  "✓ migrasi 1797045680_create_notes.sql",
  "✓ migrasi 1797045681_notes_fields.sql",
  "✓ migrasi 1797045682_notes_fields.sql",
  "✓ migrasi 1797045683_notes_fields.sql",
  "✓ migrasi 1797045684_notes_fields.sql",
  "✓ migrasi 1797045685_notes_rules.sql",
  "✓ migrasi 1797045686_users_rules.sql",
  "",
  "KancilBase (build dev) berjalan (mode dev)",
  "  REST API   http://localhost:8090/api/",
  "  Migrasi    ./migrations (semua sudah dijalankan)",
];
const VITE_OUT = ["  VITE ready in 126 ms", "", "  ➜  Local:   http://localhost:5173/"];
async function terminal(blocks) {
  const html = `<body style="margin:0;background:#0d1117;color:#e6edf3;font:15px/1.5 ui-monospace,Menlo,monospace">
  <div style="padding:10px 16px;background:#161b22;color:#8b949e;font-size:13px">terminal</div>
  <pre style="margin:0;padding:16px;white-space:pre-wrap">${blocks.map((b) => (b.cmd ? `<span style="color:#7ee787">$</span> ${esc(b.cmd)}` : `<span style="color:#8b949e">${esc(b.out)}</span>`)).join("\n")}</pre></body>`;
  await page.setContent(html);
}
const cmd1 = "kancil dev --migrations-dir examples/notes/migrations";
const cmd2 = "cd examples/notes && npm run dev";
for (const k of [8, 22, cmd1.length]) { await terminal([{ cmd: cmd1.slice(0, k) }]); await shot(k === cmd1.length ? 500 : 250); }
await terminal([{ cmd: cmd1 }, { out: KANCIL_OUT.join("\n") }]); await shot(2200);
for (const k of [6, cmd2.length]) { await terminal([{ cmd: cmd1 }, { out: KANCIL_OUT.slice(-4).join("\n") }, { cmd: cmd2.slice(0, k) }]); await shot(k === cmd2.length ? 500 : 250); }
await terminal([{ cmd: cmd1 }, { out: KANCIL_OUT.slice(-4).join("\n") }, { cmd: cmd2 }, { out: VITE_OUT.join("\n") }]); await shot(1800);

// ---- aplikasi ----
const caption = (text) => page.evaluate((t) => {
  let el = document.getElementById("demo-caption");
  if (!el) { el = document.createElement("div"); el.id = "demo-caption"; el.style.cssText = "position:fixed;left:0;right:0;bottom:0;padding:10px 16px;background:#2f6fed;color:#fff;font:600 15px system-ui,sans-serif;text-align:center"; document.body.append(el); }
  el.textContent = t;
}, text);
await page.goto(APP);
await page.fill("input[name=email]", `ani-${run}@contoh.id`);
await caption("Daftar & masuk lewat SDK kancilbase"); await shot(1500);
await page.click("button[data-mode=signup]");
await page.waitForSelector("#new");
await page.waitForFunction(() => document.getElementById("rt")?.textContent?.includes("tersambung"));
await caption("Catatan hanya milik pengguna yang login (rule owner = @request.auth.id)"); await shot(1500);

const title = "Belanja akhir pekan";
for (const k of [6, 13, title.length]) { await page.fill("#new input[name=title]", title.slice(0, k)); await caption("Buat catatan"); await shot(k === title.length ? 400 : 220); }
await page.fill("#new textarea", "Susu, telur, kopi");
await page.click("#new button[type=submit]");
await page.waitForSelector("li[data-id]:has-text('Belanja')");
await caption("Muncul lewat event realtime"); await shot(1400);

await page.fill("#new input[name=title]", "Foto liburan");
await page.setInputFiles("#new input[type=file]", join(dirname(new URL(import.meta.url).pathname), "demo-photo.png"));
await caption("Lampiran berkas: unggah → dipasang ke catatan"); await shot(900);
await page.click("#new button[type=submit]");
await page.waitForFunction(() => { const i = document.querySelector(".attachment img"); return i && i.complete && i.naturalWidth > 1; });
await page.waitForTimeout(200);
await caption("Berkas privat dibuka lewat URL bertanda tangan"); await shot(1800);

// Tab kedua (sesi sama): catatan baru muncul di tab ini tanpa memuat ulang.
const other = await ctx.newPage();
await other.goto(APP);
await other.waitForSelector("#new");
await other.fill("#new input[name=title]", "Dari tab lain");
await other.click("#new button[type=submit]");
await page.bringToFront();
await page.waitForSelector("li[data-id]:has-text('Dari tab lain')");
await caption("Realtime: catatan dari tab lain langsung tampil"); await shot(2400);
await other.close();

await browser.close();

// ---- GIF (palet per-video supaya warnanya bersih dan ukurannya kecil) ----
const list = frames.map((f) => `file '${f.file}'\nduration ${f.ms / 1000}`).join("\n") + `\nfile '${frames.at(-1).file}'\n`;
writeFileSync(join(dir, "frames.txt"), list);
mkdirSync(dirname(OUT), { recursive: true });
execFileSync("ffmpeg", ["-y", "-loglevel", "error", "-f", "concat", "-safe", "0", "-i", join(dir, "frames.txt"),
  "-vf", "fps=10,scale=720:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=96[p];[b][p]paletteuse=dither=bayer:bayer_scale=4", "-loop", "0", OUT]);
rmSync(dir, { recursive: true, force: true });
console.log("GIF:", OUT);
