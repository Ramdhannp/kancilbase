import type { StoredFile } from "@/data/files";

/** Pilihan umur URL bertanda tangan (PRD: berumur pendek, mengikuti rule view). */
export const LINK_TTLS = [
  { seconds: 300, label: "5 menit" },
  { seconds: 3600, label: "1 jam" },
  { seconds: 86400, label: "24 jam" },
] as const;

export type PreviewKind = "image" | "video" | "pdf" | "download-only" | "none";

/**
 * Cara menampilkan berkas di panel. SVG dan HTML tidak pernah ditampilkan inline karena bisa memuat
 * skrip: server memaksanya diunduh (Content-Disposition: attachment).
 */
export function previewKind(mime: string): PreviewKind {
  if (mime === "image/svg+xml" || mime === "text/html" || mime === "application/xhtml+xml") return "download-only";
  if (/^image\/(png|jpeg|webp|gif|avif)$/.test(mime)) return "image";
  if (mime.startsWith("video/")) return "video";
  if (mime === "application/pdf") return "pdf";
  return "none";
}

/** Tautan tetap untuk berkas `public` (tanpa token). */
export const publicUrl = (f: StoredFile) => `/api/files/${f.id}`;

/** Hash string kecil (FNV-1a) untuk token tiruan; bukan kriptografi. */
function hash(s: string): string {
  let h = 0x811c9dc5;
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 0x01000193) >>> 0;
  }
  return h.toString(36);
}

export interface SignedLink {
  url: string;
  /** ms epoch. */
  expiresAt: number;
}

export function signedLink(f: StoredFile, ttlSeconds: number, nowMs: number): SignedLink {
  const exp = Math.floor(nowMs / 1000) + ttlSeconds;
  const sig = hash(`${f.id}.${exp}.${f.name}`) + hash(`${exp}.${f.id}`);
  return { url: `/api/files/${f.id}?exp=${exp}&sig=${sig}`, expiresAt: exp * 1000 };
}

/** "4 mnt 05 dtk", "59 dtk", "1 j 02 mnt". */
export function formatRemaining(ms: number): string {
  const s = Math.max(0, Math.ceil(ms / 1000));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = s % 60;
  if (h > 0) return `${h} j ${String(m).padStart(2, "0")} mnt`;
  if (m > 0) return `${m} mnt ${String(sec).padStart(2, "0")} dtk`;
  return `${sec} dtk`;
}

/** Gambar penampung untuk pratinjau tiruan (tidak ada berkas sungguhan di mock). */
export function placeholderImage(name: string): string {
  const ext = (name.split(".").pop() ?? "").toUpperCase().slice(0, 5);
  const hue = [...name].reduce((a, c) => (a * 31 + c.charCodeAt(0)) % 360, 7);
  const esc = (t: string) => t.replace(/[&<>"]/g, "");
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 320 200"><defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="hsl(${hue} 55% 78%)"/><stop offset="1" stop-color="hsl(${(hue + 50) % 360} 60% 62%)"/></linearGradient></defs><rect width="320" height="200" fill="url(#g)"/><text x="160" y="108" font-family="sans-serif" font-size="34" font-weight="700" text-anchor="middle" fill="rgba(255,255,255,.9)">${esc(ext)}</text></svg>`;
  return `data:image/svg+xml;utf8,${encodeURIComponent(svg)}`;
}
