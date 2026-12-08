// Data tiruan halaman Plugin. Nanti diganti GET /api/admin/plugins (isi tabel _plugins ditambah
// kontribusi yang didaftarkan plugin saat dimuat) dan PATCH /api/admin/plugins/{name} untuk
// mengaktifkan/menonaktifkan. Kredensial tidak pernah dikirim ke UI: hanya status terisi/belum.

export type PluginContributionKind = "route" | "hook" | "setting";

export interface PluginContribution {
  kind: PluginContributionKind;
  /** Mis. `POST /api/plugins/midtrans/checkout`, `onRecordAfterCreate("orders")`, `server_key`. */
  label: string;
  description?: string;
}

export interface PluginSetting {
  key: string;
  label: string;
  required: boolean;
  /** Nilai rahasia: UI hanya menampilkan sudah/belum terisi, tidak pernah isinya. */
  secret: boolean;
  filled: boolean;
}

export interface Plugin {
  /** Nama unik (kolom `_plugins.name`), dipakai di URL: /api/plugins/<name>/… */
  name: string;
  title: string;
  version: string;
  description: string;
  author: string;
  /** Plugin resmi KancilBase (bukan komunitas). */
  official: boolean;
  /** Kolom `_plugins.enabled`. */
  enabled: boolean;
  installedAt: string;
  contributions: PluginContribution[];
  settings: PluginSetting[];
  /** Plugin gagal dimuat/dijalankan (mis. versi inti tidak cocok); plugin lain tetap berjalan. */
  error?: { message: string; at: string };
}

export const initialPlugins: Plugin[] = [
  {
    name: "midtrans",
    title: "Midtrans",
    version: "0.5.0",
    description: "Pembayaran lewat Midtrans Snap: buat transaksi, terima notifikasi pembayaran, simpan hasilnya sebagai record.",
    author: "KancilBase",
    official: true,
    enabled: true,
    installedAt: "2026-11-20T08:12:00Z",
    contributions: [
      { kind: "route", label: "POST /api/plugins/midtrans/checkout", description: "Membuat transaksi Snap; butuh login." },
      { kind: "route", label: "POST /api/plugins/midtrans/callback", description: "Notifikasi pembayaran; tanda tangan diverifikasi." },
      { kind: "hook", label: 'onRecordAfterCreate("orders")', description: "Membuat transaksi saat pesanan baru dibuat." },
      { kind: "setting", label: "server_key" },
      { kind: "setting", label: "client_key" },
      { kind: "setting", label: "production" },
    ],
    settings: [
      { key: "server_key", label: "Server key", required: true, secret: true, filled: true },
      { key: "client_key", label: "Client key", required: true, secret: false, filled: true },
      { key: "production", label: "Mode production", required: false, secret: false, filled: true },
    ],
  },
  {
    name: "xendit",
    title: "Xendit",
    version: "0.5.0",
    description: "Pembayaran lewat Xendit: invoice, virtual account, dan e-wallet dengan verifikasi callback token.",
    author: "KancilBase",
    official: true,
    enabled: false,
    installedAt: "2026-11-20T08:12:00Z",
    contributions: [
      { kind: "route", label: "POST /api/plugins/xendit/invoice", description: "Membuat invoice; butuh login." },
      { kind: "route", label: "POST /api/plugins/xendit/callback", description: "Callback pembayaran; token diverifikasi." },
      { kind: "setting", label: "secret_key" },
      { kind: "setting", label: "callback_token" },
    ],
    settings: [
      { key: "secret_key", label: "Secret key", required: true, secret: true, filled: false },
      { key: "callback_token", label: "Callback token", required: true, secret: true, filled: false },
    ],
  },
  {
    name: "otp-whatsapp",
    title: "OTP WhatsApp",
    version: "0.5.0",
    description: "Kirim dan verifikasi kode OTP lewat WhatsApp dengan adapter provider yang bisa diganti.",
    author: "KancilBase",
    official: true,
    enabled: true,
    installedAt: "2026-11-22T03:40:00Z",
    contributions: [
      { kind: "route", label: "POST /api/plugins/otp-whatsapp/send", description: "Mengirim OTP; dibatasi per nomor." },
      { kind: "route", label: "POST /api/plugins/otp-whatsapp/verify", description: "Memverifikasi OTP." },
      { kind: "setting", label: "provider" },
      { kind: "setting", label: "api_key" },
      { kind: "setting", label: "template" },
    ],
    settings: [
      { key: "provider", label: "Provider", required: true, secret: false, filled: true },
      { key: "api_key", label: "API key provider", required: true, secret: true, filled: false },
      { key: "template", label: "Templat pesan", required: false, secret: false, filled: true },
    ],
  },
  {
    name: "slack-notify",
    title: "Slack Notify",
    version: "0.2.1",
    description: "Kirim notifikasi ke kanal Slack saat record dibuat (plugin komunitas).",
    author: "komunitas",
    official: false,
    enabled: true,
    installedAt: "2026-12-01T10:05:00Z",
    contributions: [
      { kind: "hook", label: 'onRecordAfterCreate("*")', description: "Mengirim pesan ke webhook Slack." },
      { kind: "setting", label: "webhook_url" },
    ],
    settings: [{ key: "webhook_url", label: "Webhook URL", required: true, secret: true, filled: true }],
    error: { message: "Gagal dimuat: butuh KancilBase >= 0.6.0, versi ini 0.5.0. Plugin tidak aktif sampai versi cocok.", at: "2026-12-08T06:30:00Z" },
  },
];
