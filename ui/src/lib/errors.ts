// Pesan error yang ramah dan penyamaran data sensitif untuk seluruh admin UI.

export interface FriendlyError {
  title: string;
  hint: string;
  tone: "danger" | "accent" | "info";
}

/** Penjelasan per status code; status 0 = request tidak sampai ke server. */
const BY_STATUS: Record<number, Omit<FriendlyError, "tone"> & { tone?: FriendlyError["tone"] }> = {
  0: { title: "Tidak bisa menghubungi server", hint: "Periksa koneksi internet atau pastikan server KancilBase sedang berjalan." },
  400: { title: "Data yang dikirim belum valid", hint: "Periksa isian yang ditandai, lalu kirim ulang.", tone: "accent" },
  401: { title: "Perlu login", hint: "Token tidak ada, tidak valid, atau sudah kedaluwarsa. Masuk lagi lalu ulangi." },
  403: { title: "Tidak diizinkan", hint: "Kamu bisa melihat data ini, tetapi rule operasi ini menolak akunmu." },
  404: { title: "Tidak ditemukan", hint: "Data tidak ada, atau akunmu tidak punya akses view ke data ini." },
  405: { title: "Method tidak didukung", hint: "Endpoint ini tidak menerima method tersebut." },
  409: { title: "Bentrok dengan data lain", hint: "Data sedang dipakai atau sudah berubah. Muat ulang lalu coba lagi.", tone: "accent" },
  413: { title: "Ukuran terlalu besar", hint: "Perkecil file atau body request." },
  429: { title: "Terlalu banyak request", hint: "Tunggu sebentar sebelum mencoba lagi.", tone: "accent" },
  500: { title: "Terjadi kesalahan di server", hint: "Bukan karena isianmu. Sertakan request id saat melapor ke admin server." },
  502: { title: "Server sedang tidak tersedia", hint: "Coba lagi dalam beberapa saat." },
  503: { title: "Server sedang tidak tersedia", hint: "Coba lagi dalam beberapa saat." },
};

export function friendlyError(status: number): FriendlyError {
  const m = BY_STATUS[status] ?? (status >= 500 ? BY_STATUS[500] : BY_STATUS[400]);
  return { title: m.title, hint: m.hint, tone: m.tone ?? "danger" };
}

/** Pesan yang terlihat seperti detail internal (SQL, stack trace, path file) tidak ditampilkan apa adanya. */
const INTERNAL_PATTERNS = [/SQLSTATE/i, /\bpq:|pgx|ERROR: .* \(SQLSTATE/i, /goroutine \d+/, /panic:/, /\.go:\d+/, /\bat \S+ \(.*:\d+:\d+\)/, /\/(home|usr|var|opt)\//, /\bselect\b.+\bfrom\b/i];

export function looksInternal(message: string): boolean {
  return INTERNAL_PATTERNS.some((re) => re.test(message));
}

/** Pesan aman untuk ditampilkan: detail internal diganti teks umum. */
export function safeMessage(status: number, message: string | undefined): string {
  if (!message || looksInternal(message)) return friendlyError(status).title + ".";
  return message;
}

/** Nama key yang nilainya selalu disamarkan, di level mana pun dalam objek. */
export const SENSITIVE_KEY = /pass(word)?|passwd|secret|token|api[_-]?key|authorization|refresh|otp|private[_-]?key|password_hash|session/i;
export const MASK = "••••••";

/**
 * Salinan objek dengan nilai sensitif disamarkan. Bentuk tetap sama (key tidak dihapus) supaya
 * klien yang membaca struktur respons tidak rusak.
 */
export function redactSecrets<T>(value: T, extraKeys: string[] = []): { value: T; count: number } {
  let count = 0;
  const extra = new Set(extraKeys);
  const walk = (v: unknown): unknown => {
    if (Array.isArray(v)) return v.map(walk);
    if (v && typeof v === "object") {
      return Object.fromEntries(
        Object.entries(v as Record<string, unknown>).map(([k, x]) => {
          if ((SENSITIVE_KEY.test(k) || extra.has(k)) && x !== null && x !== "" && typeof x !== "object") {
            count++;
            return [k, MASK];
          }
          return [k, walk(x)];
        }),
      );
    }
    return typeof v === "string" ? redactText(v, () => count++) : v;
  };
  return { value: walk(value) as T, count };
}

/** Samarkan token di dalam teks bebas (log, stack trace): Bearer token, JWT, key=nilai. */
export function redactText(text: string, onHit?: () => void): string {
  return text
    .replace(/(Bearer\s+)[A-Za-z0-9._~+/=-]{8,}/g, (_, p: string) => {
      onHit?.();
      return p + MASK;
    })
    .replace(/\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\b/g, () => {
      onHit?.();
      return MASK;
    })
    .replace(/\b(password|secret|token|api[_-]?key)(\s*[=:]\s*)([^\s,;&"']+)/gi, (_, k: string, sep: string) => {
      onHit?.();
      return k + sep + MASK;
    });
}
