import { expect, test, type APIRequestContext } from "@playwright/test";

// Alur utama admin UI terhadap server nyata (tanpa data tiruan): setup superuser, buat collection +
// field + rule, CRUD record, unggah berkas, event realtime, dan logout. Berurutan dalam satu database.

const EMAIL = "admin@contoh.id";
const PASSWORD = "pwd-Kancil-2026!";

// Gambar PNG 1×1 valid untuk unggahan.
const PNG = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==", "base64");

async function token(request: APIRequestContext): Promise<string> {
  const res = await request.post("/api/collections/_superusers/auth-with-password", { data: { identity: EMAIL, password: PASSWORD } });
  expect(res.ok()).toBeTruthy();
  return (await res.json()).token as string;
}

test.describe.configure({ mode: "serial" });

test("setup superuser pertama lalu masuk", async ({ page }) => {
  await page.goto("/_/");
  await expect(page.getByText("Belum ada superuser")).toBeVisible();
  await page.fill("#setup-email", EMAIL);
  await page.fill("#setup-password", PASSWORD);
  await page.fill("#setup-confirm", "beda-sekali-123");
  await page.getByRole("button", { name: "Buat superuser & masuk" }).click();
  await expect(page.getByText("Konfirmasi password tidak sama")).toBeVisible();
  await page.fill("#setup-confirm", PASSWORD);
  await page.getByRole("button", { name: "Buat superuser & masuk" }).click();
  await expect(page.locator("button[aria-haspopup=dialog]")).toBeVisible();
  // Beranda memakai ringkasan server: instance baru, belum ada peringatan.
  await expect(page.getByRole("heading", { name: "Beranda" })).toBeVisible();
});

test("buat collection, field, dan rule dari UI", async ({ page }) => {
  await login(page);
  await page.goto("/_/#/collections");
  await page.getByText("Collection baru").first().click();
  await page.fill('input[placeholder="mis. posts"]', "artikel");
  await expect(page.getByText("CREATE TABLE")).toBeVisible();
  await page.getByRole("button", { name: "Buat collection" }).click();
  await expect(page.locator("h1", { hasText: "artikel" })).toBeVisible();

  await page.getByRole("tab", { name: "Fields" }).click();
  await page.getByRole("button", { name: "Field baru" }).click();
  await page.fill('input[placeholder="mis. title"]', "judul");
  await expect(page.getByText("ADD COLUMN")).toBeVisible();
  await page.getByRole("button", { name: "Tambah field" }).click();
  await expect(page.locator("tr", { hasText: "judul" })).toBeVisible();

  // Rule: buka baca untuk publik, tulis tetap terkunci.
  await page.goto("/_/#/collections/artikel/rules");
  await page.reload();
  await page.getByText("Lengkap · per operasi").click();
  await page.locator("label", { hasText: "Publik" }).first().click();
  // Pemeriksaan rule berjalan di server; tombol aktif setelah hasilnya kembali.
  const save = page.getByRole("button", { name: "Simpan rule" });
  await expect(save).toBeEnabled();
  await save.click();
  // Dialog konfirmasi perubahan rule (alasan opsional di mode dev).
  await page.locator("dialog[open]").getByRole("button", { name: "Simpan", exact: true }).click();
  await expect(page.getByText(/rule artikel disimpan/)).toBeVisible();
});

test("CRUD record lewat UI", async ({ page, request }) => {
  await login(page);
  await page.goto("/_/#/collections/artikel/records");
  await page.reload();
  await page.getByRole("button", { name: /Record baru|Tambah record/ }).first().click();
  await page.locator("dialog[open] input[type=text]").first().fill("Halo KancilBase");
  await page.locator("dialog[open]").getByRole("button", { name: /Simpan|Buat/ }).click();
  await expect(page.getByText("Halo KancilBase")).toBeVisible();

  // Rule list publik: terbaca tanpa token.
  const pub = await request.get("/api/collections/artikel/records");
  expect(pub.ok()).toBeTruthy();
  expect((await pub.json()).totalItems).toBe(1);

  // Ubah lewat form.
  await page.getByText("Halo KancilBase").click();
  const input = page.locator("dialog[open] input[value='Halo KancilBase']");
  await input.fill("Judul diubah");
  await page.locator("dialog[open]").getByRole("button", { name: "Simpan" }).click();
  await expect(page.getByText("Judul diubah")).toBeVisible();

  // Hapus.
  await page.getByText("Judul diubah").click();
  await page.locator("dialog[open]").getByRole("button", { name: "Hapus" }).click();
  await page.locator("dialog[open]").getByRole("button", { name: /Hapus/ }).last().click();
  await expect(page.getByText("Judul diubah")).toHaveCount(0);
});

test("unggah berkas lewat halaman Berkas & Media", async ({ page, request }) => {
  const t = await token(request);
  const res = await request.post("/api/admin/collections/artikel/fields", {
    headers: { Authorization: `Bearer ${t}` },
    data: { name: "gambar", type: "file", maxSizeMB: 1, mimeTypes: ["image/*"], maxFiles: 1, public: false },
  });
  expect(res.ok()).toBeTruthy();

  await login(page);
  await page.goto("/_/#/files");
  await page.reload();
  await page.getByRole("button", { name: "Unggah berkas" }).click();
  await page.selectOption("#upload-target", "artikel.gambar");
  await page.setInputFiles("dialog[open] input[type=file]", { name: "titik.png", mimeType: "image/png", buffer: PNG });
  await page.getByRole("button", { name: /Unggah 1 berkas/ }).click();
  await expect(page.getByRole("button", { name: "Selesai" })).toBeVisible();
  await page.getByRole("button", { name: "Selesai" }).click();
  await expect(page.getByText("titik.png")).toBeVisible();
  await expect(page.getByText("Belum dipasang").first()).toBeVisible();
});

test("realtime menerima event dari klien lain", async ({ page, request }) => {
  await login(page);
  await page.goto("/_/#/realtime");
  await page.reload();
  await page.locator("select").first().selectOption("artikel");
  await page.getByRole("button", { name: "Tambah" }).click();
  await page.getByRole("button", { name: "Hubungkan" }).click();
  await expect(page.getByText("SSE tersambung")).toBeVisible();

  const t = await token(request);
  const created = await request.post("/api/collections/artikel/records", { headers: { Authorization: `Bearer ${t}` }, data: { judul: "Dari klien lain" } });
  expect(created.ok()).toBeTruthy();
  await expect(page.getByText(/create artikel|Dari klien lain/).first()).toBeVisible({ timeout: 15_000 });
});

test("Settings: tab Storage dan Mode skema memakai pengaturan server", async ({ page }) => {
  await login(page);
  await page.goto("/_/#/settings/storage");
  await page.reload();
  await expect(page.getByText("Driver untuk unggahan baru")).toBeVisible();
  await page.goto("/_/#/settings/schema");
  await expect(page.getByText(/Mode skema|Perubahan skema/).first()).toBeVisible();
  await page.goto("/_/#/settings/logs");
  await expect(page.getByText("Retensi log")).toBeVisible();
});

test("logout mengeluarkan sesi", async ({ page }) => {
  await login(page);
  await page.locator("button[aria-haspopup=dialog]").click();
  await page.getByText("Keluar", { exact: true }).click();
  await expect(page.getByText("Masuk ke KancilBase")).toBeVisible();
  // Sesi di sisi klien sudah hilang: memuat ulang tetap di halaman masuk.
  await page.reload();
  await expect(page.locator("#login-email")).toBeVisible();
});

async function login(page: import("@playwright/test").Page) {
  await page.goto("/_/");
  await page.locator("#login-email, button[aria-haspopup=dialog]").first().waitFor();
  if (await page.locator("#login-email").isVisible()) {
    await page.fill("#login-email", EMAIL);
    await page.fill("#login-password", PASSWORD);
    await page.getByRole("button", { name: /Masuk/ }).click();
  }
  await expect(page.locator("button[aria-haspopup=dialog]")).toBeVisible();
}
