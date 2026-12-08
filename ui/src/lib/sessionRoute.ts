// Pengalihan setelah masuk: halaman admin yang dituju sebelum login diingat (per tab), lalu dibuka
// setelah login berhasil. Hanya hash internal dari daftar halaman yang dikenal; nilai lain diabaikan
// supaya tidak bisa dipakai sebagai open redirect.

const KEY = "kb_return_to";

const LABELS: [prefix: string, label: string][] = [
  ["#/collections", "Collections"],
  ["#/rules", "Aturan Akses"],
  ["#/api-explorer", "API Explorer"],
  ["#/migrations", "Migrasi"],
  ["#/hooks", "JS Hooks"],
  ["#/realtime", "Realtime"],
  ["#/files", "Berkas & Media"],
  ["#/quickstart", "Mulai cepat"],
  ["#/admins", "Akses Admin"],
];

/** Hash yang boleh disimpan sebagai tujuan: halaman admin yang dikenal, tanpa karakter aneh. */
export function returnableHash(hash: string): string | null {
  if (hash.length > 300 || !/^#\/[\w\-./%?=&]*$/.test(hash)) return null;
  const known = LABELS.some(([prefix]) => hash === prefix || hash.startsWith(prefix + "/") || hash.startsWith(prefix + "?"));
  return known ? hash : null;
}

export function rememberReturnTo(hash: string) {
  const to = returnableHash(hash);
  try {
    if (to) sessionStorage.setItem(KEY, to);
  } catch {
    // penyimpanan diblokir: setelah login kembali ke Beranda
  }
}

/** Tujuan tersimpan (divalidasi ulang saat dibaca), tanpa menghapusnya. */
export function peekReturnTo(): string | null {
  try {
    const raw = sessionStorage.getItem(KEY);
    return raw ? returnableHash(raw) : null;
  } catch {
    return null;
  }
}

export function takeReturnTo(): string | null {
  const to = peekReturnTo();
  try {
    sessionStorage.removeItem(KEY);
  } catch {
    // diabaikan
  }
  return to;
}

export function returnLabel(hash: string | null): string | null {
  if (!hash) return null;
  return LABELS.find(([prefix]) => hash === prefix || hash.startsWith(prefix + "/") || hash.startsWith(prefix + "?"))?.[1] ?? null;
}

/** Halaman publik (tanpa sesi): masuk dan halaman akun. */
export function isPublicHash(hash: string): boolean {
  return hash === "" || hash === "#" || hash === "#/" || hash === "#/login" || hash.startsWith("#/auth/");
}
