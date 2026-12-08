// Pemuatan daftar migrasi (tiruan). Nanti: GET /api/admin/migrations (folder migrations/ dibanding tabel _migrations).

export type MigrationsLoad = { ok: true } | { ok: false; message: string; detail: string };

let loadedOnce = false;

/** Sudah pernah berhasil dimuat di sesi halaman ini: pindah menu tidak menampilkan kerangka lagi. */
export function migrationsLoaded() {
  return loadedOnce;
}

/** Demo galat: ?server=error (500) atau ?server=down (server tak terjangkau). */
export async function fetchMigrationsStatus(): Promise<MigrationsLoad> {
  await new Promise((r) => setTimeout(r, 450));
  const server = new URLSearchParams(window.location.search).get("server");
  if (server === "down") return { ok: false, message: "Server tidak terjangkau.", detail: "Daftar migrasi tidak bisa dimuat. Periksa koneksimu atau pastikan proses kancil serve masih berjalan, lalu coba lagi." };
  if (server === "error") return { ok: false, message: "Server gagal membaca daftar migrasi.", detail: "Biasanya folder migrations/ tidak terbaca atau tabel _migrations tidak bisa diakses. Periksa log server, lalu coba lagi." };
  loadedOnce = true;
  return { ok: true };
}
