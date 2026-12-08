import { PENDING_QUOTA as PENDING_LIMIT, type UploadTarget } from "@/data/files";
import { formatSize } from "@/lib/files";

/** Batas nama berkas yang diterima server. */
export const MAX_NAME_LENGTH = 255;

export interface Candidate {
  name: string;
  size: number;
  type: string;
}

export interface Validation {
  /** Pesan masalah pada berkas ini; kosong = lolos. */
  problem?: string;
}

export function mimeAllowed(allowed: string[], mime: string): boolean {
  if (allowed.length === 0) return true;
  return allowed.some((m) => (m.endsWith("/*") ? mime.startsWith(m.slice(0, -1)) : m === mime));
}

/**
 * Memeriksa pilihan berkas terhadap pengaturan field. Hasilnya sejajar dengan `files`.
 * `alreadyPending` = berkas pending milik pengguna ini, dihitung ke kuota. Berkas yang lolos
 * diperiksa berurutan, jadi berkas yang melewati batas jumlah/kuota yang ditandai.
 * Server tetap memeriksa ulang (MIME dari magic bytes, bukan dari browser).
 */
export function validateSelection(files: Candidate[], target: UploadTarget, alreadyPending: number, pendingQuota = PENDING_LIMIT): Validation[] {
  const max = target.maxSizeMB * 1_000_000;
  const seen = new Set<string>();
  let accepted = 0;
  return files.map((f) => {
    const key = `${f.name}\0${f.size}`;
    let problem: string | undefined;
    if (f.name.length === 0 || f.name.length > MAX_NAME_LENGTH) problem = `Nama berkas harus 1–${MAX_NAME_LENGTH} karakter.`;
    else if (/[\\/\0]/.test(f.name)) problem = "Nama berkas tidak boleh memuat garis miring.";
    else if (f.size === 0) problem = "Berkas kosong (0 byte).";
    else if (f.size > max) problem = `Ukuran ${formatSize(f.size)} melebihi batas ${target.maxSizeMB} MB.`;
    else if (!mimeAllowed(target.mimeTypes, f.type)) problem = f.type ? `Tipe ${f.type} tidak diizinkan (hanya ${target.mimeTypes.join(", ")}).` : `Tipe berkas tidak dikenali (hanya ${target.mimeTypes.join(", ")}).`;
    else if (seen.has(key)) problem = "Berkas yang sama sudah dipilih.";
    else if (accepted >= target.maxFiles) problem = target.maxFiles === 1 ? "Field ini hanya menerima satu berkas." : `Field ini menerima maksimal ${target.maxFiles} berkas.`;
    else if (alreadyPending + accepted >= pendingQuota) problem = `Kuota berkas belum dipasang (${pendingQuota}) tercapai. Pasang atau hapus berkas lama dulu.`;
    seen.add(key);
    if (!problem) accepted++;
    return { problem };
  });
}
