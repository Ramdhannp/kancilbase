import { api } from "@/lib/http";
import type { Plugin } from "@/data/plugins";

// Klien API plugin: GET/PATCH /api/admin/plugins, PATCH …/{name}/config, dan log pembayaran/OTP.

export async function fetchPlugins(signal?: AbortSignal): Promise<Plugin[]> {
  const res = await api.get<{ items: Plugin[] }>("/api/admin/plugins", { signal });
  return res.items;
}

export interface ToggleResult {
  plugin: Plugin;
  /** false = permintaan sudah sesuai keadaan tersimpan. */
  changed: boolean;
  impact: { routes: number; hooks: number; jobs: number };
}

/** Aktif/nonaktifkan plugin. Respons server berupa plugin lengkap + `changed` + `impact`. */
export async function setPluginEnabled(name: string, enabled: boolean): Promise<ToggleResult> {
  const res = await api.patch<Plugin & { changed: boolean; impact: ToggleResult["impact"] }>(`/api/admin/plugins/${encodeURIComponent(name)}`, { enabled });
  const { changed, impact, ...plugin } = res;
  return { plugin, changed, impact };
}

/** Simpan pengaturan NON-rahasia; null menghapus. Hanya kunci yang dikirim yang berubah. */
export async function savePluginConfig(name: string, config: Record<string, string | number | boolean | null>): Promise<{ plugin: Plugin; changed: string[] }> {
  return api.patch(`/api/admin/plugins/${encodeURIComponent(name)}/config`, { config });
}

export type PaymentStatus = "pending" | "paid" | "expired" | "failed" | "refunded";
export type OtpStatus = "sent" | "verified" | "expired" | "failed" | "rate_limited" | "send_failed";
export type OtpPurpose = "login" | "register" | "reset";

export interface PaymentLog {
  id: string;
  /** Nama plugin pembayaran (midtrans, xendit). */
  provider: string;
  orderId: string;
  /** Rupiah, bilangan bulat. */
  amount: number;
  currency: string;
  method: string;
  status: PaymentStatus;
  callbackCheck: string;
  /** Callback terakhir ditolak (tanda tangan tidak cocok); status tidak diubah olehnya. */
  rejected: boolean;
  providerRef: string | null;
  requestId: string | null;
  message: string | null;
  createdAt: string;
  updatedAt: string;
  paidAt: string | null;
}

export interface OtpLog {
  id: string;
  plugin: string;
  /** Adapter pengirim (fonnte, wablas, twilio). */
  provider: string;
  /** Sudah disamarkan server, mis. +62857****2681. */
  phoneMasked: string;
  purpose: OtpPurpose;
  status: OtpStatus;
  attempts: number;
  requestId: string | null;
  message: string | null;
  createdAt: string;
  expiresAt: string | null;
  finishedAt: string | null;
}

export interface LogPage<T, S> {
  page: number;
  perPage: number;
  /** Jumlah baris yang cocok dengan semua saringan (termasuk status). */
  totalItems: number;
  totalPages: number;
  items: T[];
  /** Jumlah per status dengan semua saringan KECUALI status. */
  summary: S;
}

export type PaymentSummary = { total: number; byStatus: Record<string, number>; rejectedCallbacks: number };
export type OtpSummary = { total: number; byStatus: Record<string, number> };

export interface LogFilter {
  provider?: string;
  status?: string;
  purpose?: string;
  /** Batas bawah waktu (ISO). */
  from?: string;
  q?: string;
  page: number;
  perPage: number;
}

export function fetchPaymentLogs(f: LogFilter, signal?: AbortSignal) {
  return api.get<LogPage<PaymentLog, PaymentSummary>>("/api/admin/plugins/logs/payments", { query: { ...f }, signal });
}

export function fetchOtpLogs(f: LogFilter, signal?: AbortSignal) {
  return api.get<LogPage<OtpLog, OtpSummary>>("/api/admin/plugins/logs/otp", { query: { ...f }, signal });
}
