import type { OtpLog, OtpStatus, PaymentLog, PaymentStatus } from "@/data/pluginLogs";

export const LOG_RANGES = [
  { id: "24h", label: "24 jam", ms: 24 * 3600_000 },
  { id: "7d", label: "7 hari", ms: 7 * 24 * 3600_000 },
  { id: "all", label: "Semua", ms: Infinity },
] as const;
export type LogRangeId = (typeof LOG_RANGES)[number]["id"];

export function inRange<T extends { at: string }>(rows: T[], range: LogRangeId, now: Date): T[] {
  const ms = LOG_RANGES.find((r) => r.id === range)!.ms;
  return rows.filter((r) => now.getTime() - new Date(r.at).getTime() <= ms);
}

export const rupiah = new Intl.NumberFormat("id-ID", { style: "currency", currency: "IDR", maximumFractionDigits: 0 });

export interface PaymentSummary {
  total: number;
  paid: number;
  /** Jumlah rupiah dari transaksi berstatus paid (refund tidak dihitung). */
  paidAmount: number;
  /** Persentase paid dari transaksi yang sudah selesai (bukan pending); null bila belum ada. */
  successRate: number | null;
  failedOrExpired: number;
  /** Callback yang ditolak karena tanda tangan tidak cocok. */
  invalidCallbacks: number;
}

export function summarizePayments(rows: PaymentLog[]): PaymentSummary {
  const paid = rows.filter((r) => r.status === "paid");
  const settled = rows.filter((r) => r.status !== "pending");
  return {
    total: rows.length,
    paid: paid.length,
    paidAmount: paid.reduce((n, r) => n + r.amount, 0),
    successRate: settled.length ? Math.round((paid.length / settled.length) * 100) : null,
    failedOrExpired: rows.filter((r) => r.status === "failed" || r.status === "expired").length,
    invalidCallbacks: rows.filter((r) => r.callback === "invalid_signature").length,
  };
}

export interface OtpSummary {
  total: number;
  verified: number;
  /** Persentase verified dari kode yang sampai ke pengguna (tidak termasuk gagal kirim dan dibatasi); null bila belum ada. */
  verifyRate: number | null;
  failed: number;
  rateLimited: number;
  sendFailed: number;
}

export function summarizeOtp(rows: OtpLog[]): OtpSummary {
  const verified = rows.filter((r) => r.status === "verified").length;
  const delivered = rows.filter((r) => r.status !== "rate_limited" && r.status !== "send_failed").length;
  return {
    total: rows.length,
    verified,
    verifyRate: delivered ? Math.round((verified / delivered) * 100) : null,
    failed: rows.filter((r) => r.status === "failed").length,
    rateLimited: rows.filter((r) => r.status === "rate_limited").length,
    sendFailed: rows.filter((r) => r.status === "send_failed").length,
  };
}

export const PAYMENT_STATUS_LABEL: Record<PaymentStatus, string> = { pending: "Menunggu", paid: "Dibayar", expired: "Kedaluwarsa", failed: "Gagal", refunded: "Dikembalikan" };
export const OTP_STATUS_LABEL: Record<OtpStatus, string> = { verified: "Terverifikasi", expired: "Kedaluwarsa", failed: "Salah", rate_limited: "Dibatasi", send_failed: "Gagal kirim" };

/** Cari di nomor pesanan, id penyedia, request id, dan (untuk OTP) empat digit akhir nomor telepon. */
export function matchesQuery(values: (string | undefined)[], query: string): boolean {
  const q = query.trim().toLowerCase();
  return !q || values.some((v) => v?.toLowerCase().includes(q));
}
