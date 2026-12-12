import { mkdirSync, writeFileSync } from "node:fs";
import { dirname } from "node:path";
import { expect, test } from "@playwright/test";

// Langkah quickstart (site/guide/quickstart.md, langkah 1–4) lewat admin UI tertanam, terhadap
// `kancil dev` sungguhan di database kosong. Dijalankan scripts/quickstart-smoke.sh; urutan, nama
// collection/field, dan nilai di sini HARUS sama dengan halaman quickstart (EN dan ID).
//
// Waktu tiap langkah ditulis ke QUICKSTART_TIMINGS (JSON) untuk dilaporkan skrip.

const EMAIL = "admin@example.com";
const PASSWORD = "choose-a-strong-password";
const TITLE = "Hello KancilBase";

const timings: { step: string; ms: number }[] = [];

async function timed<T>(name: string, fn: () => Promise<T>): Promise<T> {
  const t0 = Date.now();
  try {
    return await test.step(name, fn);
  } finally {
    timings.push({ step: name, ms: Date.now() - t0 });
  }
}

test.afterAll(() => {
  const out = process.env.QUICKSTART_TIMINGS;
  if (!out) return;
  mkdirSync(dirname(out), { recursive: true });
  writeFileSync(out, JSON.stringify(timings, null, 2));
});

test("quickstart: setup → collection → rule → record di admin UI", async ({ page, request }) => {
  await timed("1. Buat superuser pertama (halaman setup)", async () => {
    await page.goto("/");
    // GET / diarahkan ke admin UI.
    await expect(page).toHaveURL(/\/_\/?(#.*)?$/);
    await expect(page.getByText("Belum ada superuser")).toBeVisible();
    await page.fill("#setup-email", EMAIL);
    await page.fill("#setup-password", PASSWORD);
    await page.fill("#setup-confirm", PASSWORD);
    await page.getByRole("button", { name: "Buat superuser & masuk" }).click();
    await expect(page.getByRole("heading", { name: "Beranda" })).toBeVisible();
    // Setup hanya berlaku sekali: endpoint menjawab 403 setelah superuser ada.
    const again = await request.post("/api/admin/setup", { data: { email: "lain@example.com", password: PASSWORD } });
    expect(again.status()).toBe(403);
  });

  await timed("2. Buat collection posts dan field title", async () => {
    await page.goto("/_/#/collections");
    await page.getByText("Collection baru").first().click();
    await page.fill('input[placeholder="mis. posts"]', "posts");
    await page.getByRole("button", { name: "Buat collection" }).click();
    await expect(page.locator("h1", { hasText: "posts" })).toBeVisible();

    await page.getByRole("tab", { name: "Fields" }).click();
    await page.getByRole("button", { name: "Field baru" }).click();
    await page.fill('input[placeholder="mis. title"]', "title");
    // Tipe bawaan: text. Centang "Wajib diisi".
    await page.getByLabel("Wajib diisi").check();
    await page.getByRole("button", { name: "Tambah field" }).click();
    await expect(page.locator("tr", { hasText: "title" })).toBeVisible();
  });

  await timed("3. Buka akses baca dengan rule (list + view = publik)", async () => {
    await page.goto("/_/#/collections/posts/rules");
    await page.reload();
    // Tampilan "Ringkas": satu isian Baca dipakai untuk list sekaligus view.
    const read = page.locator("form[aria-label='Rule akses'] > div").first();
    await read.getByRole("button", { name: "Publik" }).click();
    const save = page.getByRole("button", { name: "Simpan rule" });
    await expect(save).toBeEnabled();
    await save.click();
    await page.locator("dialog[open]").getByRole("button", { name: "Simpan", exact: true }).click();
    await expect(page.getByText(/rule posts disimpan/)).toBeVisible();
  });

  await timed("4. Buat record dan baca sebagai anonim", async () => {
    await page.goto("/_/#/collections/posts/records");
    await page.reload();
    await page.getByRole("button", { name: "Record baru" }).first().click();
    await page.locator("dialog[open] input[type=text]").first().fill(TITLE);
    await page.locator("dialog[open]").getByRole("button", { name: "Buat record" }).click();
    await expect(page.getByText(TITLE)).toBeVisible();

    // Anonim (tanpa token) boleh membaca: rule list/view publik.
    const list = await request.get("/api/collections/posts/records");
    expect(list.status()).toBe(200);
    const body = await list.json();
    expect(body.totalItems).toBe(1);
    expect(body.items[0].title).toBe(TITLE);

    // Anonim mencoba menulis: ditolak rule (create tetap khusus superuser).
    const denied = await request.post("/api/collections/posts/records", { data: { title: "x" } });
    expect(denied.status()).toBe(403);
  });
});
