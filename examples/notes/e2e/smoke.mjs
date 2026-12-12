// Uji asap alur aplikasi di peramban sungguhan: daftar, catatan, lampiran, realtime antartab,
// isolasi antarpengguna (rule owner = @request.auth.id), dan keluar.
// Butuh kancil (dengan migrations/ contoh sudah dijalankan) dan dev server Vite berjalan.
//   APP_URL=http://127.0.0.1:5173 node e2e/smoke.mjs
import { chromium } from "playwright";
import { deepStrictEqual, ok } from "node:assert/strict";

const APP = process.env.APP_URL ?? "http://127.0.0.1:5173";
const run = Date.now().toString(36);
// PNG 1×1 valid.
const PNG = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==", "base64");

const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH || undefined });
const step = (s) => console.log(`✓ ${s}`);
try {
  const ctx = await browser.newContext();
  const a = await ctx.newPage();
  a.on("pageerror", (e) => { throw e; });
  a.on("dialog", (d) => d.accept());

  await a.goto(APP);
  await a.fill("input[name=email]", `ani-${run}@contoh.id`);
  await a.click("button[data-mode=signup]");
  await a.waitForSelector("#new");
  await a.waitForFunction(() => document.getElementById("rt")?.textContent?.includes("tersambung"));
  step("daftar + masuk + realtime tersambung");

  await a.fill("#new input[name=title]", "Belanja");
  await a.fill("#new textarea", "Susu, telur");
  await a.click("#new button[type=submit]");
  await a.waitForSelector("li[data-id]:has-text('Belanja')");
  step("buat catatan (muncul lewat event realtime)");

  await a.fill("#new input[name=title]", "Foto");
  await a.setInputFiles("#new input[type=file]", { name: "titik.png", mimeType: "image/png", buffer: PNG });
  await a.click("#new button[type=submit]");
  await a.waitForSelector(".attachment img");
  await a.waitForFunction(() => { const i = document.querySelector(".attachment img"); return i && i.complete && i.naturalWidth === 1; });
  step("lampiran: unggah → dipasang → gambar termuat lewat URL bertanda tangan");

  // Tab kedua (sesi sama lewat localStorage): perubahan di sini harus sampai ke tab pertama.
  const b = await ctx.newPage();
  b.on("dialog", (d) => d.accept());
  await b.goto(APP);
  await b.waitForSelector("#new");
  await b.fill("#new input[name=title]", "Dari tab dua");
  await b.click("#new button[type=submit]");
  await a.waitForSelector("li[data-id]:has-text('Dari tab dua')", { timeout: 5000 });
  step("realtime: create dari tab lain");

  await a.click("li:has-text('Belanja') [data-act=edit]");
  await a.fill("form.edit input[name=title]", "Belanja bulanan");
  await a.click("form.edit button[type=submit]");
  await a.waitForSelector("li[data-id]:has-text('Belanja bulanan')");
  await b.waitForSelector("li[data-id]:has-text('Belanja bulanan')", { timeout: 5000 });
  step("ubah catatan + realtime update ke tab lain");

  await a.click("li:has-text('Dari tab dua') [data-act=delete]");
  await b.waitForSelector("li[data-id]:has-text('Dari tab dua')", { state: "detached", timeout: 5000 });
  step("hapus catatan + realtime delete ke tab lain");

  // Pengguna lain (konteks bersih) tidak boleh melihat catatan Ani.
  const other = await (await browser.newContext()).newPage();
  await other.goto(APP);
  await other.fill("input[name=email]", `budi-${run}@contoh.id`);
  await other.click("button[data-mode=signup]");
  await other.waitForSelector("#new");
  deepStrictEqual(await other.locator("ul.notes > li[data-id]").count(), 0);
  step("rule owner: pengguna lain melihat 0 catatan");

  await a.click("#logout");
  await a.waitForSelector("#auth");
  ok(await a.evaluate(() => localStorage.getItem("kancilbase_auth") === null), "sesi harus terhapus dari localStorage");
  step("keluar kembali ke layar masuk");
} finally {
  await browser.close();
}
