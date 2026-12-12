import type { OtpPurpose, OtpStatus, PaymentStatus } from "@/lib/pluginsApi";

export const LOG_RANGES = [
  { id: "24h", label: "24 jam", ms: 24 * 3600_000 },
  { id: "7d", label: "7 hari", ms: 7 * 24 * 3600_000 },
  { id: "all", label: "Semua", ms: Infinity },
] as const;
export type LogRangeId = (typeof LOG_RANGES)[number]["id"];

/** Batas bawah waktu (ISO) untuk parameter `from`; undefined = tanpa batas. */
export function rangeFrom(range: LogRangeId, now: number = Date.now()): string | undefined {
  const ms = LOG_RANGES.find((r) => r.id === range)!.ms;
  return Number.isFinite(ms) ? new Date(now - ms).toISOString() : undefined;
}

export const rupiah = new Intl.NumberFormat("id-ID", { style: "currency", currency: "IDR", maximumFractionDigits: 0 });

export const PAYMENT_STATUS_LABEL: Record<PaymentStatus, string> = { pending: "Menunggu", paid: "Dibayar", expired: "Kedaluwarsa", failed: "Gagal", refunded: "Dikembalikan" };
export const OTP_STATUS_LABEL: Record<OtpStatus, string> = { sent: "Terkirim", verified: "Terverifikasi", expired: "Kedaluwarsa", failed: "Salah", rate_limited: "Dibatasi", send_failed: "Gagal kirim" };
export const OTP_PURPOSE_LABEL: Record<OtpPurpose, string> = { login: "Login", register: "Daftar", reset: "Reset password" };

const n = (m: Record<string, number>, k: string) => m[k] ?? 0;

/** Persentase paid dari transaksi yang sudah selesai (bukan pending); null bila belum ada. */
export function paymentSuccessRate(byStatus: Record<string, number>): number | null {
  const settled = Object.entries(byStatus).reduce((t, [k, v]) => (k === "pending" ? t : t + v), 0);
  return settled ? Math.round((n(byStatus, "paid") / settled) * 100) : null;
}

/** Persentase verified dari kode yang sampai ke pengguna (tanpa gagal kirim dan dibatasi); null bila belum ada. */
export function otpVerifyRate(byStatus: Record<string, number>): number | null {
  const delivered = Object.entries(byStatus).reduce((t, [k, v]) => (k === "rate_limited" || k === "send_failed" ? t : t + v), 0);
  return delivered ? Math.round((n(byStatus, "verified") / delivered) * 100) : null;
}

export const count = n;
