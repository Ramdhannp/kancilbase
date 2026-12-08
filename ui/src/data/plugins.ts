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

export type PluginSettingType = "text" | "secret" | "number" | "boolean" | "select" | "textarea";

export interface PluginSetting {
  key: string;
  label: string;
  required: boolean;
  /** text/number/boolean/select/textarea punya nilai yang dikirim ke UI; secret hanya status. */
  type: PluginSettingType;
  /** Nilai rahasia: UI hanya menampilkan sudah/belum terisi, tidak pernah isinya. */
  secret: boolean;
  filled: boolean;
  /** Nilai saat ini (tidak untuk secret). boolean disimpan sebagai "true"/"false". */
  value?: string;
  hint?: string;
  placeholder?: string;
  options?: { value: string; label: string }[];
  /** number: batas nilai. */
  min?: number;
  max?: number;
  /** text/textarea: panjang maksimal. */
  maxLength?: number;
  /** Format yang harus dipenuhi nilai (RegExp sebagai string) beserta pesan galat. */
  pattern?: { re: string; message: string };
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
      {
        key: "server_key", label: "Server key", required: true, type: "secret", secret: true, filled: true,
        hint: "Dari Dashboard Midtrans → Settings → Access Keys. Sandbox diawali SB-Mid-server-, production Mid-server-.",
        placeholder: "SB-Mid-server-…",
        pattern: { re: "^(SB-)?Mid-server-[A-Za-z0-9_-]+$", message: "Format server key Midtrans: SB-Mid-server-… (sandbox) atau Mid-server-… (production)." },
      },
      {
        key: "client_key", label: "Client key", required: true, type: "text", secret: false, filled: true, value: "SB-Mid-client-Xk29aPq1",
        hint: "Dipakai di sisi klien untuk Snap; tidak rahasia. Sandbox diawali SB-Mid-client-, production Mid-client-.",
        placeholder: "SB-Mid-client-…",
        pattern: { re: "^(SB-)?Mid-client-[A-Za-z0-9_-]+$", message: "Format client key Midtrans: SB-Mid-client-… (sandbox) atau Mid-client-… (production)." },
      },
      {
        key: "production", label: "Mode production", required: false, type: "boolean", secret: false, filled: true, value: "false",
        hint: "Mati = sandbox Midtrans (transaksi uji). Nyalakan hanya dengan kunci production.",
      },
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
      {
        key: "secret_key", label: "Secret key", required: true, type: "secret", secret: true, filled: false,
        hint: "Dari Dashboard Xendit → Settings → API Keys (izin tulis untuk invoice). Diawali xnd_development_ atau xnd_production_.",
        placeholder: "xnd_development_…",
        pattern: { re: "^xnd_(development|production)_[A-Za-z0-9]+$", message: "Format secret key Xendit: xnd_development_… atau xnd_production_…" },
      },
      {
        key: "callback_token", label: "Callback token", required: true, type: "secret", secret: true, filled: false,
        hint: "Token verifikasi callback dari Dashboard Xendit → Webhooks. Callback tanpa token yang cocok ditolak.",
        pattern: { re: "^.{8,}$", message: "Callback token minimal 8 karakter." },
      },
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
      { kind: "setting", label: "otp_ttl_minutes" },
      { kind: "setting", label: "template" },
    ],
    settings: [
      {
        key: "provider", label: "Provider", required: true, type: "select", secret: false, filled: true, value: "fonnte",
        hint: "Penyedia gateway WhatsApp; kunci API-nya mengikuti provider yang dipilih.",
        options: [
          { value: "fonnte", label: "Fonnte" },
          { value: "wablas", label: "Wablas" },
          { value: "twilio", label: "Twilio WhatsApp" },
        ],
      },
      { key: "api_key", label: "API key provider", required: true, type: "secret", secret: true, filled: false, hint: "Token API dari dashboard provider.", pattern: { re: "^\\S{8,}$", message: "API key minimal 8 karakter tanpa spasi." } },
      {
        key: "otp_ttl_minutes", label: "Masa berlaku OTP (menit)", required: false, type: "number", secret: false, filled: true, value: "5", min: 1, max: 10,
        hint: "Kode kedaluwarsa setelah waktu ini. 1 sampai 10 menit.",
      },
      {
        key: "template", label: "Templat pesan", required: false, type: "textarea", secret: false, filled: true, value: "Kode OTP Anda: {{code}}. Berlaku {{minutes}} menit. Jangan bagikan kode ini kepada siapa pun.",
        hint: "Wajib memuat {{code}}. {{minutes}} diisi masa berlaku. Maksimal 300 karakter.",
        maxLength: 300,
        pattern: { re: "\\{\\{code\\}\\}", message: "Templat harus memuat {{code}} agar kode OTP ikut terkirim." },
      },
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
    settings: [{ key: "webhook_url", label: "Webhook URL", required: true, type: "secret", secret: true, filled: true, hint: "URL Incoming Webhook Slack." }],
    error: { message: "Gagal dimuat: butuh KancilBase >= 0.6.0, versi ini 0.5.0. Plugin tidak aktif sampai versi cocok.", at: "2026-12-08T06:30:00Z" },
  },
];
