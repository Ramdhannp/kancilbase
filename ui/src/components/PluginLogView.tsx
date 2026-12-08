import { Fragment, useMemo, useState } from "react";
import { AlertTriangle, CheckCircle2, ChevronDown, ChevronRight, CircleSlash, Clock, MessageSquareText, RotateCcw, Search, ShieldAlert, Undo2, Wallet, XCircle, type LucideIcon } from "lucide-react";
import type { CallbackCheck, OtpLog, OtpProvider, OtpPurpose, OtpStatus, PaymentLog, PaymentPlugin, PaymentStatus } from "@/data/pluginLogs";
import { LOG_RANGES, OTP_STATUS_LABEL, PAYMENT_STATUS_LABEL, inRange, matchesQuery, rupiah, summarizeOtp, summarizePayments, type LogRangeId } from "@/lib/pluginLogs";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";

const fmt = new Intl.DateTimeFormat("id-ID", { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", second: "2-digit", timeZone: "UTC" });
const PAGE = 20;

type Tone = "primary" | "neutral" | "accent" | "danger" | "info";

const PAYMENT_META: Record<PaymentStatus, { icon: LucideIcon; tone: Tone }> = {
  paid: { icon: CheckCircle2, tone: "primary" },
  pending: { icon: Clock, tone: "info" },
  expired: { icon: CircleSlash, tone: "neutral" },
  failed: { icon: XCircle, tone: "danger" },
  refunded: { icon: Undo2, tone: "accent" },
};
const OTP_META: Record<OtpStatus, { icon: LucideIcon; tone: Tone }> = {
  verified: { icon: CheckCircle2, tone: "primary" },
  expired: { icon: CircleSlash, tone: "neutral" },
  failed: { icon: XCircle, tone: "danger" },
  rate_limited: { icon: ShieldAlert, tone: "accent" },
  send_failed: { icon: AlertTriangle, tone: "danger" },
};
const CALLBACK_LABEL: Record<CallbackCheck, string> = { verified: "Tanda tangan cocok", invalid_signature: "Tanda tangan tidak cocok", none: "Belum ada callback" };
const PLUGIN_LABEL: Record<PaymentPlugin, string> = { midtrans: "Midtrans", xendit: "Xendit" };
const PROVIDER_LABEL: Record<OtpProvider, string> = { fonnte: "Fonnte", wablas: "Wablas", twilio: "Twilio" };
const PURPOSE_LABEL: Record<OtpPurpose, string> = { login: "Login", daftar: "Daftar", reset: "Reset password" };

function Stat({ label, value, sub, tone }: { label: string; value: string | number; sub?: string; tone?: string }) {
  return (
    <div className="rounded-lg border border-border bg-surface px-4 py-3">
      <p className="text-xs text-fg-muted">{label}</p>
      <p className={cn("font-mono text-2xl font-semibold", tone)}>
        {value}
        {sub && <span className="ml-1.5 font-sans text-sm font-normal text-fg-muted">{sub}</span>}
      </p>
    </div>
  );
}

function Chips<T extends string>({ label, value, options, onChange }: { label: string; value: T; options: { id: T; label: string }[]; onChange: (v: T) => void }) {
  return (
    <div className="flex flex-wrap gap-1" role="group" aria-label={label}>
      {options.map((o) => (
        <button key={o.id} type="button" aria-pressed={value === o.id} onClick={() => onChange(o.id)} className={cn("rounded-md px-2 py-1 text-xs", value === o.id ? "bg-sidebar text-white" : "text-fg-muted hover:bg-surface-muted hover:text-fg")}>
          {o.label}
        </button>
      ))}
    </div>
  );
}

interface PluginLogViewProps {
  payments: PaymentLog[];
  otps: OtpLog[];
  now: Date;
}

type LogKind = "payments" | "otp";

/** Log transaksi pembayaran (Midtrans/Xendit) dan kode OTP WhatsApp. Hanya data yang aman dilihat admin: nomor tersamarkan, tanpa kode OTP, kunci, atau tanda tangan. */
export function PluginLogView({ payments, otps, now }: PluginLogViewProps) {
  const [kind, setKind] = useState<LogKind>("payments");
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <div className="inline-flex rounded-lg border border-border bg-surface p-0.5" role="group" aria-label="Jenis log">
          {([
            { id: "payments", label: "Pembayaran", icon: Wallet, n: payments.length },
            { id: "otp", label: "OTP WhatsApp", icon: MessageSquareText, n: otps.length },
          ] as const).map((k) => (
            <button
              key={k.id}
              type="button"
              aria-pressed={kind === k.id}
              onClick={() => setKind(k.id)}
              className={cn("inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-[13px] font-medium", kind === k.id ? "bg-sidebar text-white" : "text-fg-muted hover:text-fg")}
            >
              <k.icon className="size-3.5" aria-hidden="true" />
              {k.label}
              <span className="font-mono text-[11px] opacity-70">{k.n}</span>
            </button>
          ))}
        </div>
        <p className="max-w-xl text-xs text-fg-muted">Nomor telepon tersamarkan dan kode OTP, kunci API, serta tanda tangan mentah tidak pernah disimpan di log atau dikirim ke halaman ini.</p>
      </div>
      {kind === "payments" ? <PaymentLogTable rows={payments} now={now} /> : <OtpLogTable rows={otps} now={now} />}
    </div>
  );
}

function Empty({ total, anyFilter, onReset, noun }: { total: number; anyFilter: boolean; onReset: () => void; noun: string }) {
  return (
    <div className="px-4 py-8 text-center text-xs text-fg-muted">
      <p>{total === 0 ? `Belum ada ${noun} di rentang waktu ini.` : `Tidak ada ${noun} yang cocok dengan saringan.`}</p>
      {anyFilter && (
        <Button size="sm" className="mt-2" onClick={onReset}>
          <RotateCcw aria-hidden="true" />
          Hapus saringan
        </Button>
      )}
    </div>
  );
}

function RangeChips({ value, onChange }: { value: LogRangeId; onChange: (v: LogRangeId) => void }) {
  return <Chips label="Rentang waktu" value={value} options={LOG_RANGES.map((r) => ({ id: r.id, label: r.label }))} onChange={onChange} />;
}

const th = "py-2 pr-3 font-medium";

function PaymentLogTable({ rows, now }: { rows: PaymentLog[]; now: Date }) {
  const [range, setRange] = useState<LogRangeId>("7d");
  const [status, setStatus] = useState<PaymentStatus | "all" | "callback">("all");
  const [plugin, setPlugin] = useState<PaymentPlugin | "all">("all");
  const [query, setQuery] = useState("");
  const [limit, setLimit] = useState(PAGE);
  const [open, setOpen] = useState<string | null>(null);

  const ranged = useMemo(() => inRange(rows, range, now), [rows, range, now]);
  const summary = summarizePayments(ranged);
  const filtered = ranged.filter(
    (r) =>
      (status === "all" || (status === "callback" ? r.callback === "invalid_signature" : r.status === status)) &&
      (plugin === "all" || r.plugin === plugin) &&
      matchesQuery([r.orderId, r.providerRef, r.requestId], query),
  );
  const shown = filtered.slice(0, limit);
  const anyFilter = status !== "all" || plugin !== "all" || query.trim() !== "";
  const reset = () => {
    setStatus("all");
    setPlugin("all");
    setQuery("");
    setLimit(PAGE);
  };

  return (
    <>
      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <Stat label="Transaksi" value={summary.total} />
        <Stat label="Dibayar" value={summary.paid} sub={summary.paid ? rupiah.format(summary.paidAmount) : undefined} tone="text-primary" />
        <Stat label="Gagal atau kedaluwarsa" value={summary.failedOrExpired} sub={summary.successRate === null ? undefined : `sukses ${summary.successRate}%`} tone={summary.failedOrExpired ? "text-accent" : undefined} />
        <Stat label="Callback ditolak" value={summary.invalidCallbacks} tone={summary.invalidCallbacks ? "text-danger" : undefined} />
      </div>

      {summary.invalidCallbacks > 0 && (
        <div className="flex gap-2 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="alert">
          <ShieldAlert className="mt-px size-3.5 shrink-0" aria-hidden="true" />
          <p>
            <span className="font-semibold">{summary.invalidCallbacks} callback pembayaran ditolak karena tanda tangan tidak cocok.</span> Status transaksinya tidak diubah. Bila berulang dari satu sumber, ada pihak yang mencoba memalsukan callback.{" "}
            <button type="button" onClick={() => setStatus("callback")} className="underline underline-offset-2">
              Tampilkan
            </button>
          </p>
        </div>
      )}

      <section aria-labelledby="pay-log-title" className="rounded-lg border border-border bg-surface">
        <div className="space-y-2 border-b border-border px-4 py-2.5">
          <div className="flex flex-wrap items-center gap-2">
            <h2 id="pay-log-title" className="text-sm font-semibold">
              Transaksi pembayaran
            </h2>
            <span className="font-mono text-xs text-fg-muted">{filtered.length}</span>
            <div className="ml-auto">
              <RangeChips value={range} onChange={setRange} />
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Chips
              label="Saring status"
              value={status}
              onChange={setStatus}
              options={[
                { id: "all", label: "Semua status" },
                ...(Object.keys(PAYMENT_STATUS_LABEL) as PaymentStatus[]).map((s) => ({ id: s, label: PAYMENT_STATUS_LABEL[s] })),
                { id: "callback", label: "Callback ditolak" },
              ]}
            />
            <select value={plugin} onChange={(e) => setPlugin(e.target.value as PaymentPlugin | "all")} aria-label="Saring plugin" className="h-8 rounded-md border border-border bg-surface px-2 text-xs">
              <option value="all">Semua plugin</option>
              {(Object.keys(PLUGIN_LABEL) as PaymentPlugin[]).map((p) => (
                <option key={p} value={p}>
                  {PLUGIN_LABEL[p]}
                </option>
              ))}
            </select>
            <div className="relative w-full sm:ml-auto sm:w-60">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
              <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Cari nomor pesanan, id, request…" className="pl-8" aria-label="Cari transaksi" />
            </div>
          </div>
        </div>
        {shown.length === 0 ? (
          <Empty total={ranged.length} anyFilter={anyFilter} onReset={reset} noun="transaksi" />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[46rem] text-xs">
              <thead>
                <tr className="border-b border-border text-left text-fg-muted">
                  <th scope="col" className="w-8 py-2 pl-4" aria-label="Detail" />
                  <th scope="col" className={th}>Waktu (UTC)</th>
                  <th scope="col" className={th}>Pesanan</th>
                  <th scope="col" className={th}>Plugin</th>
                  <th scope="col" className={th}>Metode</th>
                  <th scope="col" className={cn(th, "text-right")}>Jumlah</th>
                  <th scope="col" className="py-2 pr-4 font-medium">Status</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {shown.map((r) => {
                  const expanded = open === r.id;
                  const m = PAYMENT_META[r.status];
                  return (
                    <Fragment key={r.id}>
                      <tr className={cn("align-top", r.callback === "invalid_signature" && "bg-danger-soft/25")}>
                        <td className="py-2 pl-4">
                          <button type="button" onClick={() => setOpen(expanded ? null : r.id)} aria-expanded={expanded} aria-label={`Detail transaksi ${r.orderId}`} className="rounded p-0.5 text-fg-muted hover:bg-surface-muted hover:text-fg">
                            {expanded ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
                          </button>
                        </td>
                        <td className="py-2 pr-3 font-mono whitespace-nowrap text-fg-muted">{fmt.format(new Date(r.at))}</td>
                        <td className="py-2 pr-3 font-mono">{r.orderId}</td>
                        <td className="py-2 pr-3">{PLUGIN_LABEL[r.plugin]}</td>
                        <td className="py-2 pr-3">{r.method}</td>
                        <td className="py-2 pr-3 text-right font-mono whitespace-nowrap">{rupiah.format(r.amount)}</td>
                        <td className="py-2 pr-4">
                          <span className="flex flex-wrap items-center gap-1">
                            <Badge tone={m.tone}>
                              <m.icon className="size-3" aria-hidden="true" />
                              {PAYMENT_STATUS_LABEL[r.status]}
                            </Badge>
                            {r.callback === "invalid_signature" && (
                              <Badge tone="danger">
                                <ShieldAlert className="size-3" aria-hidden="true" />
                                Callback ditolak
                              </Badge>
                            )}
                          </span>
                        </td>
                      </tr>
                      {expanded && (
                        <tr>
                          <td />
                          <td colSpan={6} className="space-y-2 pr-4 pb-3">
                            <dl className="grid grid-cols-[8rem_1fr] gap-x-3 gap-y-1">
                              <dt className="text-fg-muted">Id penyedia</dt>
                              <dd className="font-mono break-all">{r.providerRef}</dd>
                              <dt className="text-fg-muted">Verifikasi callback</dt>
                              <dd className={cn(r.callback === "invalid_signature" && "text-danger")}>{CALLBACK_LABEL[r.callback]}</dd>
                              <dt className="text-fg-muted">Request id</dt>
                              <dd className="font-mono">{r.requestId}</dd>
                            </dl>
                            {r.message && <p className={cn("rounded-md border px-3 py-2", r.callback === "invalid_signature" ? "border-danger/30 bg-danger-soft text-danger" : "border-border bg-surface-muted text-fg-muted")}>{r.message}</p>}
                          </td>
                        </tr>
                      )}
                    </Fragment>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        {filtered.length > shown.length && (
          <div className="border-t border-border px-4 py-2.5 text-center">
            <Button size="sm" onClick={() => setLimit((n) => n + PAGE)}>
              Muat {Math.min(PAGE, filtered.length - shown.length)} lagi
            </Button>
          </div>
        )}
      </section>
    </>
  );
}

function OtpLogTable({ rows, now }: { rows: OtpLog[]; now: Date }) {
  const [range, setRange] = useState<LogRangeId>("7d");
  const [status, setStatus] = useState<OtpStatus | "all">("all");
  const [provider, setProvider] = useState<OtpProvider | "all">("all");
  const [purpose, setPurpose] = useState<OtpPurpose | "all">("all");
  const [query, setQuery] = useState("");
  const [limit, setLimit] = useState(PAGE);
  const [open, setOpen] = useState<string | null>(null);

  const ranged = useMemo(() => inRange(rows, range, now), [rows, range, now]);
  const summary = summarizeOtp(ranged);
  const filtered = ranged.filter(
    (r) => (status === "all" || r.status === status) && (provider === "all" || r.provider === provider) && (purpose === "all" || r.purpose === purpose) && matchesQuery([r.phone, r.requestId], query),
  );
  const shown = filtered.slice(0, limit);
  const anyFilter = status !== "all" || provider !== "all" || purpose !== "all" || query.trim() !== "";
  const reset = () => {
    setStatus("all");
    setProvider("all");
    setPurpose("all");
    setQuery("");
    setLimit(PAGE);
  };

  return (
    <>
      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <Stat label="Permintaan kode" value={summary.total} />
        <Stat label="Terverifikasi" value={summary.verified} sub={summary.verifyRate === null ? undefined : `${summary.verifyRate}%`} tone="text-primary" />
        <Stat label="Salah atau gagal kirim" value={summary.failed + summary.sendFailed} tone={summary.failed + summary.sendFailed ? "text-danger" : undefined} />
        <Stat label="Dibatasi (rate limit)" value={summary.rateLimited} tone={summary.rateLimited ? "text-accent" : undefined} />
      </div>

      <section aria-labelledby="otp-log-title" className="rounded-lg border border-border bg-surface">
        <div className="space-y-2 border-b border-border px-4 py-2.5">
          <div className="flex flex-wrap items-center gap-2">
            <h2 id="otp-log-title" className="text-sm font-semibold">
              Pengiriman OTP
            </h2>
            <span className="font-mono text-xs text-fg-muted">{filtered.length}</span>
            <div className="ml-auto">
              <RangeChips value={range} onChange={setRange} />
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Chips
              label="Saring status"
              value={status}
              onChange={setStatus}
              options={[{ id: "all", label: "Semua status" }, ...(Object.keys(OTP_STATUS_LABEL) as OtpStatus[]).map((s) => ({ id: s, label: OTP_STATUS_LABEL[s] }))]}
            />
            <select value={provider} onChange={(e) => setProvider(e.target.value as OtpProvider | "all")} aria-label="Saring provider" className="h-8 rounded-md border border-border bg-surface px-2 text-xs">
              <option value="all">Semua provider</option>
              {(Object.keys(PROVIDER_LABEL) as OtpProvider[]).map((p) => (
                <option key={p} value={p}>
                  {PROVIDER_LABEL[p]}
                </option>
              ))}
            </select>
            <select value={purpose} onChange={(e) => setPurpose(e.target.value as OtpPurpose | "all")} aria-label="Saring keperluan" className="h-8 rounded-md border border-border bg-surface px-2 text-xs">
              <option value="all">Semua keperluan</option>
              {(Object.keys(PURPOSE_LABEL) as OtpPurpose[]).map((p) => (
                <option key={p} value={p}>
                  {PURPOSE_LABEL[p]}
                </option>
              ))}
            </select>
            <div className="relative w-full sm:ml-auto sm:w-60">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
              <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Cari 4 digit akhir nomor, request…" className="pl-8" aria-label="Cari pengiriman OTP" />
            </div>
          </div>
        </div>
        {shown.length === 0 ? (
          <Empty total={ranged.length} anyFilter={anyFilter} onReset={reset} noun="pengiriman OTP" />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[42rem] text-xs">
              <thead>
                <tr className="border-b border-border text-left text-fg-muted">
                  <th scope="col" className="w-8 py-2 pl-4" aria-label="Detail" />
                  <th scope="col" className={th}>Waktu (UTC)</th>
                  <th scope="col" className={th}>Nomor</th>
                  <th scope="col" className={th}>Keperluan</th>
                  <th scope="col" className={th}>Provider</th>
                  <th scope="col" className={cn(th, "text-right")}>Percobaan</th>
                  <th scope="col" className="py-2 pr-4 font-medium">Status</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {shown.map((r) => {
                  const expanded = open === r.id;
                  const m = OTP_META[r.status];
                  const bad = r.status === "failed" || r.status === "send_failed";
                  return (
                    <Fragment key={r.id}>
                      <tr className={cn("align-top", bad && "bg-danger-soft/25")}>
                        <td className="py-2 pl-4">
                          <button type="button" onClick={() => setOpen(expanded ? null : r.id)} aria-expanded={expanded} aria-label={`Detail OTP ${r.phone}`} className="rounded p-0.5 text-fg-muted hover:bg-surface-muted hover:text-fg">
                            {expanded ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
                          </button>
                        </td>
                        <td className="py-2 pr-3 font-mono whitespace-nowrap text-fg-muted">{fmt.format(new Date(r.at))}</td>
                        <td className="py-2 pr-3 font-mono">{r.phone}</td>
                        <td className="py-2 pr-3">{PURPOSE_LABEL[r.purpose]}</td>
                        <td className="py-2 pr-3">{PROVIDER_LABEL[r.provider]}</td>
                        <td className="py-2 pr-3 text-right font-mono">{r.attempts}</td>
                        <td className="py-2 pr-4">
                          <Badge tone={m.tone}>
                            <m.icon className="size-3" aria-hidden="true" />
                            {OTP_STATUS_LABEL[r.status]}
                          </Badge>
                        </td>
                      </tr>
                      {expanded && (
                        <tr>
                          <td />
                          <td colSpan={6} className="space-y-2 pr-4 pb-3">
                            <dl className="grid grid-cols-[8rem_1fr] gap-x-3 gap-y-1">
                              <dt className="text-fg-muted">Request id</dt>
                              <dd className="font-mono">{r.requestId}</dd>
                            </dl>
                            <p className={cn("rounded-md border px-3 py-2", bad ? "border-danger/30 bg-danger-soft text-danger" : "border-border bg-surface-muted text-fg-muted")}>{r.message ?? "Kode diverifikasi sebelum kedaluwarsa."}</p>
                          </td>
                        </tr>
                      )}
                    </Fragment>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        {filtered.length > shown.length && (
          <div className="border-t border-border px-4 py-2.5 text-center">
            <Button size="sm" onClick={() => setLimit((n) => n + PAGE)}>
              Muat {Math.min(PAGE, filtered.length - shown.length)} lagi
            </Button>
          </div>
        )}
      </section>
    </>
  );
}
