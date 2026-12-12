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
