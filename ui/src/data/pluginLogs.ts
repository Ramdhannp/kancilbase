// Data tiruan log plugin Indonesia. Nanti diganti GET /api/admin/plugins/logs/payments dan
// /api/admin/plugins/logs/otp (dari _logs, disaring per plugin). Server menyamarkan nomor telepon
// sebelum mengirim; kode OTP, kunci API, dan tanda tangan mentah tidak pernah ikut dikirim.

/** Rujukan waktu data tiruan (stabil agar rentang waktu sama di setiap pembukaan halaman). */
export const PLUGIN_LOG_NOW = "2026-12-08T06:00:00Z";

export type PaymentPlugin = "midtrans" | "xendit";
export type PaymentStatus = "pending" | "paid" | "expired" | "failed" | "refunded";
/** Hasil verifikasi callback: none = belum ada callback untuk transaksi ini. */
export type CallbackCheck = "verified" | "invalid_signature" | "none";

export interface PaymentLog {
  id: string;
  at: string;
  plugin: PaymentPlugin;
  /** Nomor pesanan di aplikasi (record collection orders). */
  orderId: string;
  /** Rupiah, bilangan bulat. */
  amount: number;
  method: string;
  status: PaymentStatus;
  callback: CallbackCheck;
  /** Id transaksi di sisi penyedia. */
  providerRef: string;
  requestId: string;
  message?: string;
}

export type OtpProvider = "fonnte" | "wablas" | "twilio";
export type OtpStatus = "verified" | "expired" | "failed" | "rate_limited" | "send_failed";
export type OtpPurpose = "login" | "daftar" | "reset";

export interface OtpLog {
  id: string;
  at: string;
  provider: OtpProvider;
  /** Sudah disamarkan server, mis. +62812****3456. */
  phone: string;
  purpose: OtpPurpose;
  status: OtpStatus;
  /** Jumlah percobaan verifikasi untuk kode ini. */
  attempts: number;
  requestId: string;
  message?: string;
}

function rng(seed: number) {
  let a = seed;
  return () => {
    a |= 0;
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

const NOW = new Date(PLUGIN_LOG_NOW).getTime();
const pick = <T,>(r: () => number, items: readonly T[]): T => items[Math.floor(r() * items.length)];
const hex = (r: () => number, n: number) => Array.from({ length: n }, () => Math.floor(r() * 16).toString(16)).join("");

function buildPayments(): PaymentLog[] {
  const r = rng(20261208);
  const methods = ["QRIS", "VA BCA", "VA Mandiri", "GoPay", "OVO", "Kartu kredit"] as const;
  const amounts = [25000, 49000, 75000, 120000, 189000, 350000, 899000, 1250000] as const;
  const out: PaymentLog[] = [];
  for (let i = 0; i < 42; i++) {
    const minutesAgo = Math.round(i * 95 + r() * 60);
    const plugin: PaymentPlugin = r() < 0.65 ? "midtrans" : "xendit";
    const roll = r();
    const status: PaymentStatus = roll < 0.6 ? "paid" : roll < 0.74 ? "pending" : roll < 0.86 ? "expired" : roll < 0.94 ? "failed" : "refunded";
    const callback: CallbackCheck = status === "pending" ? "none" : "verified";
    let message: string | undefined;
    if (status === "failed") message = pick(r, ["Kartu ditolak oleh bank penerbit.", "Saldo e-wallet tidak cukup.", "Pembayaran dibatalkan pelanggan."]);
    if (status === "expired") message = "Batas waktu pembayaran habis tanpa pembayaran.";
    if (status === "refunded") message = "Dikembalikan penuh dari dashboard penyedia.";
    out.push({
      id: `pay_${i + 1}`,
      at: new Date(NOW - minutesAgo * 60_000).toISOString(),
      plugin,
      orderId: `INV-${20261100 + 120 - i}`,
      amount: pick(r, amounts),
      method: pick(r, methods),
      status,
      callback,
      providerRef: plugin === "midtrans" ? `${hex(r, 8)}-${hex(r, 4)}-${hex(r, 4)}` : `inv_${hex(r, 12)}`,
      requestId: `req_${hex(r, 10)}`,
      message,
    });
  }
  // Callback palsu/salah tanda tangan: ditolak, status transaksi tidak berubah.
  for (const [idx, ago] of [[3, 140], [17, 1900]] as const) {
    const p = out[idx];
    p.status = "pending";
    p.callback = "invalid_signature";
    p.message = "Tanda tangan callback tidak cocok; callback ditolak dan status transaksi tidak diubah.";
    p.at = new Date(NOW - ago * 60_000).toISOString();
  }
  return out.sort((a, b) => (a.at < b.at ? 1 : -1));
}

function buildOtp(): OtpLog[] {
  const r = rng(61208);
  const out: OtpLog[] = [];
  for (let i = 0; i < 48; i++) {
    const minutesAgo = Math.round(i * 40 + r() * 30);
    const roll = r();
    const status: OtpStatus = roll < 0.68 ? "verified" : roll < 0.78 ? "expired" : roll < 0.87 ? "failed" : roll < 0.94 ? "rate_limited" : "send_failed";
    const attempts = status === "verified" ? 1 + Math.floor(r() * 2) : status === "failed" ? 3 : status === "expired" ? 0 : 0;
    const message =
      status === "failed"
        ? "Kode salah 3 kali; kode dibatalkan."
        : status === "expired"
          ? "Kode tidak dimasukkan sampai batas waktu."
          : status === "rate_limited"
            ? "Dibatasi: maksimal 3 permintaan per nomor dalam 10 menit."
            : status === "send_failed"
              ? "Provider menolak: nomor tidak terdaftar di WhatsApp."
              : undefined;
    out.push({
      id: `otp_${i + 1}`,
      at: new Date(NOW - minutesAgo * 60_000).toISOString(),
      provider: r() < 0.7 ? "fonnte" : r() < 0.6 ? "wablas" : "twilio",
      phone: `+62${pick(r, ["812", "813", "821", "857", "878", "896"])}****${Math.floor(1000 + r() * 8999)}`,
      purpose: pick(r, ["login", "login", "daftar", "reset"] as const),
      status,
      attempts,
      requestId: `req_${hex(r, 10)}`,
      message,
    });
  }
  return out.sort((a, b) => (a.at < b.at ? 1 : -1));
}

export const paymentLogs: PaymentLog[] = buildPayments();
export const otpLogs: OtpLog[] = buildOtp();
