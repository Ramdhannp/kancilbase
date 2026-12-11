import { Fragment, useEffect, useMemo, useState } from "react";
import { AlertTriangle, CheckCircle2, ChevronDown, ChevronRight, CircleSlash, Clock, Loader2, MessageSquareText, RefreshCw, RotateCcw, Search, Send, ShieldAlert, Undo2, Wallet, XCircle, type LucideIcon } from "lucide-react";
import { fetchOtpLogs, fetchPaymentLogs, type OtpLog, type OtpPurpose, type OtpStatus, type PaymentLog, type PaymentStatus } from "@/lib/pluginsApi";
import { LOG_RANGES, OTP_PURPOSE_LABEL, OTP_STATUS_LABEL, PAYMENT_STATUS_LABEL, count, otpVerifyRate, paymentSuccessRate, rangeFrom, rupiah, type LogRangeId } from "@/lib/pluginLogs";
import { useQuery } from "@/lib/useApi";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";

const fmt = new Intl.DateTimeFormat("id-ID", { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", second: "2-digit", timeZone: "UTC" });
const PER_PAGE = 20;

type Tone = "primary" | "neutral" | "accent" | "danger" | "info";

const PAYMENT_META: Record<PaymentStatus, { icon: LucideIcon; tone: Tone }> = {
  paid: { icon: CheckCircle2, tone: "primary" },
  pending: { icon: Clock, tone: "info" },
  expired: { icon: CircleSlash, tone: "neutral" },
  failed: { icon: XCircle, tone: "danger" },
  refunded: { icon: Undo2, tone: "accent" },
};
const OTP_META: Record<OtpStatus, { icon: LucideIcon; tone: Tone }> = {
  sent: { icon: Send, tone: "info" },
  verified: { icon: CheckCircle2, tone: "primary" },
  expired: { icon: CircleSlash, tone: "neutral" },
  failed: { icon: XCircle, tone: "danger" },
  rate_limited: { icon: ShieldAlert, tone: "accent" },
  send_failed: { icon: AlertTriangle, tone: "danger" },
};
const CALLBACK_LABEL: Record<string, string> = { verified: "Tanda tangan cocok", invalid_signature: "Tanda tangan tidak cocok", none: "Belum ada callback" };
const PAYMENT_PROVIDERS = ["midtrans", "xendit"];
const OTP_PROVIDERS = ["fonnte", "wablas", "twilio"];
const providerLabel = (p: string) => p.charAt(0).toUpperCase() + p.slice(1);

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

type LogKind = "payments" | "otp";

/** Log transaksi pembayaran (Midtrans/Xendit) dan kode OTP WhatsApp dari server, dengan saringan dan paginasi server. Nomor tersamarkan; tanpa kode OTP, kunci, atau tanda tangan. */
export function PluginLogView() {
  const [kind, setKind] = useState<LogKind>("payments");
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <div className="inline-flex rounded-lg border border-border bg-surface p-0.5" role="group" aria-label="Jenis log">
          {([
            { id: "payments", label: "Pembayaran", icon: Wallet },
            { id: "otp", label: "OTP WhatsApp", icon: MessageSquareText },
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
            </button>
          ))}
        </div>
        <p className="max-w-xl text-xs text-fg-muted">Nomor telepon tersamarkan dan kode OTP, kunci API, serta tanda tangan mentah tidak pernah disimpan di log atau dikirim ke halaman ini.</p>
      </div>
      {kind === "payments" ? <PaymentLogTable /> : <OtpLogTable />}
    </div>
  );
}

function useDebounced<T>(value: T, ms = 300): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = window.setTimeout(() => setV(value), ms);
    return () => window.clearTimeout(t);
  }, [value, ms]);
  return v;
}

function Empty({ anyFilter, onReset, noun }: { anyFilter: boolean; onReset: () => void; noun: string }) {
  return (
    <div className="px-4 py-8 text-center text-xs text-fg-muted">
      <p>{anyFilter ? `Tidak ada ${noun} yang cocok dengan saringan.` : `Belum ada ${noun} di rentang waktu ini.`}</p>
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

function LoadError({ message, onRetry }: { message: string; onRetry: () => void }) {
  return (
    <div className="flex flex-wrap items-center gap-3 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="alert">
      <AlertTriangle className="size-3.5 shrink-0" aria-hidden="true" />
      <span className="flex-1">Log tidak bisa dimuat: {message}</span>
      <Button size="sm" onClick={onRetry}>
        <RefreshCw aria-hidden="true" />
        Coba lagi
      </Button>
    </div>
  );
}

function Pager({ page, totalPages, totalItems, perPage, loading, onPage }: { page: number; totalPages: number; totalItems: number; perPage: number; loading: boolean; onPage: (p: number) => void }) {
  if (totalPages <= 1) return null;
  const from = (page - 1) * perPage + 1;
  const to = Math.min(page * perPage, totalItems);
  return (
    <nav aria-label="Halaman log" className="flex flex-wrap items-center gap-2 border-t border-border px-4 py-2.5 text-xs text-fg-muted">
      <span className="font-mono">
        {from}–{to} dari {totalItems}
      </span>
      {loading && <Loader2 className="size-3.5 animate-spin" aria-label="Memuat" />}
      <div className="ml-auto flex items-center gap-2">
        <Button size="sm" disabled={page <= 1 || loading} onClick={() => onPage(page - 1)}>
          Sebelumnya
        </Button>
        <span className="font-mono">
          {page}/{totalPages}
        </span>
        <Button size="sm" disabled={page >= totalPages || loading} onClick={() => onPage(page + 1)}>
          Berikutnya
        </Button>
      </div>
    </nav>
  );
}

const th = "py-2 pr-3 font-medium";

function PaymentLogTable() {
  const [range, setRange] = useState<LogRangeId>("7d");
  const [status, setStatus] = useState<PaymentStatus | "all">("all");
  const [provider, setProvider] = useState("all");
  const [query, setQuery] = useState("");
  const [page, setPage] = useState(1);
  const [open, setOpen] = useState<string | null>(null);
  const [stamp, setStamp] = useState(0);
  const dq = useDebounced(query.trim());
  // Batas waktu dihitung ulang hanya saat rentang diganti atau muat ulang ditekan, bukan tiap render.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const fromKey = useMemo(() => rangeFrom(range), [range, stamp]);

  const q = useQuery((signal) => fetchPaymentLogs({ provider: provider === "all" ? undefined : provider, status: status === "all" ? undefined : status, from: fromKey, q: dq || undefined, page, perPage: PER_PAGE }, signal), [provider, status, fromKey, dq, page, stamp]);
  const data = q.data;
  const summary = data?.summary;
  const anyFilter = status !== "all" || provider !== "all" || query.trim() !== "";
  const reset = () => {
    setStatus("all");
    setProvider("all");
    setQuery("");
    setPage(1);
  };
  const byStatus = summary?.byStatus ?? {};
  const rate = summary ? paymentSuccessRate(byStatus) : null;
  const failedOrExpired = count(byStatus, "failed") + count(byStatus, "expired");
  const rejected = summary?.rejectedCallbacks ?? 0;

  return (
    <>
      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <Stat label="Transaksi" value={summary ? summary.total : "—"} />
        <Stat label="Dibayar" value={summary ? count(byStatus, "paid") : "—"} sub={rate === null ? undefined : `sukses ${rate}%`} tone="text-primary" />
        <Stat label="Gagal atau kedaluwarsa" value={summary ? failedOrExpired : "—"} tone={failedOrExpired ? "text-accent" : undefined} />
        <Stat label="Callback ditolak" value={summary ? rejected : "—"} tone={rejected ? "text-danger" : undefined} />
      </div>

      {rejected > 0 && (
        <div className="flex gap-2 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="alert">
          <ShieldAlert className="mt-px size-3.5 shrink-0" aria-hidden="true" />
          <p>
            <span className="font-semibold">{rejected} callback pembayaran ditolak karena tanda tangan tidak cocok.</span> Status transaksinya tidak diubah. Bila berulang dari satu sumber, ada pihak yang mencoba memalsukan callback.
          </p>
        </div>
      )}

      <section aria-labelledby="pay-log-title" className="rounded-lg border border-border bg-surface">
        <div className="space-y-2 border-b border-border px-4 py-2.5">
          <div className="flex flex-wrap items-center gap-2">
            <h2 id="pay-log-title" className="text-sm font-semibold">
              Transaksi pembayaran
            </h2>
            <span className="font-mono text-xs text-fg-muted">{data ? data.totalItems : "…"}</span>
            <Button size="sm" onClick={() => setStamp((n) => n + 1)} disabled={q.loading} aria-label="Muat ulang log pembayaran">
              <RefreshCw className={cn(q.loading && "animate-spin")} aria-hidden="true" />
            </Button>
            <div className="ml-auto">
              <RangeChips
                value={range}
                onChange={(r) => {
                  setRange(r);
                  setPage(1);
                }}
              />
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Chips
              label="Saring status"
              value={status}
              onChange={(v) => {
                setStatus(v);
                setPage(1);
              }}
              options={[
                { id: "all", label: "Semua status" },
                ...(Object.keys(PAYMENT_STATUS_LABEL) as PaymentStatus[]).map((s) => ({ id: s, label: summary ? `${PAYMENT_STATUS_LABEL[s]} ${count(byStatus, s)}` : PAYMENT_STATUS_LABEL[s] })),
              ]}
            />
            <select
              value={provider}
              onChange={(e) => {
                setProvider(e.target.value);
                setPage(1);
              }}
              aria-label="Saring plugin"
              className="h-8 rounded-md border border-border bg-surface px-2 text-xs"
            >
              <option value="all">Semua plugin</option>
              {PAYMENT_PROVIDERS.map((p) => (
                <option key={p} value={p}>
                  {providerLabel(p)}
                </option>
              ))}
            </select>
            <div className="relative w-full sm:ml-auto sm:w-60">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
              <Input
                value={query}
                onChange={(e) => {
                  setQuery(e.target.value);
                  setPage(1);
                }}
                placeholder="Cari nomor pesanan atau id penyedia…"
                className="pl-8"
                aria-label="Cari transaksi"
              />
            </div>
          </div>
        </div>
        {q.error && <div className="p-3"><LoadError message={q.error.message} onRetry={q.reload} /></div>}
        {!data && q.loading ? (
          <p className="flex items-center gap-2 px-4 py-6 text-xs text-fg-muted" role="status">
            <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
            Memuat transaksi…
          </p>
        ) : data && data.items.length === 0 ? (
          <Empty anyFilter={anyFilter} onReset={reset} noun="transaksi" />
        ) : data ? (
          <div className={cn("overflow-x-auto", q.loading && "opacity-60")}>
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
                {data.items.map((r) => (
                  <PaymentRow key={r.id} row={r} expanded={open === r.id} onToggle={() => setOpen(open === r.id ? null : r.id)} />
                ))}
              </tbody>
            </table>
          </div>
        ) : null}
        {data && <Pager page={data.page} totalPages={data.totalPages} totalItems={data.totalItems} perPage={data.perPage} loading={q.loading} onPage={setPage} />}
      </section>
    </>
  );
}

function PaymentRow({ row: r, expanded, onToggle }: { row: PaymentLog; expanded: boolean; onToggle: () => void }) {
  const m = PAYMENT_META[r.status] ?? PAYMENT_META.pending;
  return (
    <Fragment>
      <tr className={cn("align-top", r.rejected && "bg-danger-soft/25")}>
        <td className="py-2 pl-4">
          <button type="button" onClick={onToggle} aria-expanded={expanded} aria-label={`Detail transaksi ${r.orderId}`} className="rounded p-0.5 text-fg-muted hover:bg-surface-muted hover:text-fg">
            {expanded ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
          </button>
        </td>
        <td className="py-2 pr-3 font-mono whitespace-nowrap text-fg-muted">{fmt.format(new Date(r.createdAt))}</td>
        <td className="py-2 pr-3 font-mono">{r.orderId}</td>
        <td className="py-2 pr-3">{providerLabel(r.provider)}</td>
        <td className="py-2 pr-3">{r.method}</td>
        <td className="py-2 pr-3 text-right font-mono whitespace-nowrap">{r.currency === "IDR" ? rupiah.format(r.amount) : `${r.amount} ${r.currency}`}</td>
        <td className="py-2 pr-4">
          <span className="flex flex-wrap items-center gap-1">
            <Badge tone={m.tone}>
              <m.icon className="size-3" aria-hidden="true" />
              {PAYMENT_STATUS_LABEL[r.status] ?? r.status}
            </Badge>
            {r.rejected && (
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
              <dd className="font-mono break-all">{r.providerRef ?? "—"}</dd>
              <dt className="text-fg-muted">Verifikasi callback</dt>
              <dd className={cn(r.rejected && "text-danger")}>{CALLBACK_LABEL[r.callbackCheck] ?? r.callbackCheck}</dd>
              <dt className="text-fg-muted">Request id</dt>
              <dd className="font-mono">{r.requestId ?? "—"}</dd>
              {r.paidAt && (
                <>
                  <dt className="text-fg-muted">Dibayar</dt>
                  <dd className="font-mono">{fmt.format(new Date(r.paidAt))}</dd>
                </>
              )}
            </dl>
            {r.message && <p className={cn("rounded-md border px-3 py-2", r.rejected ? "border-danger/30 bg-danger-soft text-danger" : "border-border bg-surface-muted text-fg-muted")}>{r.message}</p>}
          </td>
        </tr>
      )}
    </Fragment>
  );
}

function OtpLogTable() {
  const [range, setRange] = useState<LogRangeId>("7d");
  const [status, setStatus] = useState<OtpStatus | "all">("all");
  const [provider, setProvider] = useState("all");
  const [purpose, setPurpose] = useState<OtpPurpose | "all">("all");
  const [query, setQuery] = useState("");
  const [page, setPage] = useState(1);
  const [open, setOpen] = useState<string | null>(null);
  const [stamp, setStamp] = useState(0);
  const dq = useDebounced(query.trim());
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const fromKey = useMemo(() => rangeFrom(range), [range, stamp]);

  const q = useQuery(
    (signal) => fetchOtpLogs({ provider: provider === "all" ? undefined : provider, status: status === "all" ? undefined : status, purpose: purpose === "all" ? undefined : purpose, from: fromKey, q: dq || undefined, page, perPage: PER_PAGE }, signal),
    [provider, status, purpose, fromKey, dq, page, stamp],
  );
  const data = q.data;
  const summary = data?.summary;
  const byStatus = summary?.byStatus ?? {};
  const rate = summary ? otpVerifyRate(byStatus) : null;
  const bad = count(byStatus, "failed") + count(byStatus, "send_failed");
  const anyFilter = status !== "all" || provider !== "all" || purpose !== "all" || query.trim() !== "";
  const reset = () => {
    setStatus("all");
    setProvider("all");
    setPurpose("all");
    setQuery("");
    setPage(1);
  };
  const first = <T,>(setter: (v: T) => void) => (v: T) => {
    setter(v);
    setPage(1);
  };

  return (
    <>
      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <Stat label="Permintaan kode" value={summary ? summary.total : "—"} />
        <Stat label="Terverifikasi" value={summary ? count(byStatus, "verified") : "—"} sub={rate === null ? undefined : `${rate}%`} tone="text-primary" />
        <Stat label="Salah atau gagal kirim" value={summary ? bad : "—"} tone={bad ? "text-danger" : undefined} />
        <Stat label="Dibatasi (rate limit)" value={summary ? count(byStatus, "rate_limited") : "—"} tone={count(byStatus, "rate_limited") ? "text-accent" : undefined} />
      </div>

      <section aria-labelledby="otp-log-title" className="rounded-lg border border-border bg-surface">
        <div className="space-y-2 border-b border-border px-4 py-2.5">
          <div className="flex flex-wrap items-center gap-2">
            <h2 id="otp-log-title" className="text-sm font-semibold">
              Pengiriman OTP
            </h2>
            <span className="font-mono text-xs text-fg-muted">{data ? data.totalItems : "…"}</span>
            <Button size="sm" onClick={() => setStamp((n) => n + 1)} disabled={q.loading} aria-label="Muat ulang log OTP">
              <RefreshCw className={cn(q.loading && "animate-spin")} aria-hidden="true" />
            </Button>
            <div className="ml-auto">
              <RangeChips value={range} onChange={first(setRange)} />
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Chips
              label="Saring status"
              value={status}
              onChange={first(setStatus)}
              options={[
                { id: "all", label: "Semua status" },
                ...(Object.keys(OTP_STATUS_LABEL) as OtpStatus[]).map((s) => ({ id: s, label: summary ? `${OTP_STATUS_LABEL[s]} ${count(byStatus, s)}` : OTP_STATUS_LABEL[s] })),
              ]}
            />
            <select value={provider} onChange={(e) => first(setProvider)(e.target.value)} aria-label="Saring provider" className="h-8 rounded-md border border-border bg-surface px-2 text-xs">
              <option value="all">Semua provider</option>
              {OTP_PROVIDERS.map((p) => (
                <option key={p} value={p}>
                  {providerLabel(p)}
                </option>
              ))}
            </select>
            <select value={purpose} onChange={(e) => first(setPurpose)(e.target.value as OtpPurpose | "all")} aria-label="Saring keperluan" className="h-8 rounded-md border border-border bg-surface px-2 text-xs">
              <option value="all">Semua keperluan</option>
              {(Object.keys(OTP_PURPOSE_LABEL) as OtpPurpose[]).map((p) => (
                <option key={p} value={p}>
                  {OTP_PURPOSE_LABEL[p]}
                </option>
              ))}
            </select>
            <div className="relative w-full sm:ml-auto sm:w-60">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
              <Input value={query} onChange={(e) => first(setQuery)(e.target.value)} placeholder="Cari nomor tersamar atau request…" className="pl-8" aria-label="Cari pengiriman OTP" />
            </div>
          </div>
        </div>
        {q.error && <div className="p-3"><LoadError message={q.error.message} onRetry={q.reload} /></div>}
        {!data && q.loading ? (
          <p className="flex items-center gap-2 px-4 py-6 text-xs text-fg-muted" role="status">
            <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
            Memuat pengiriman OTP…
          </p>
        ) : data && data.items.length === 0 ? (
          <Empty anyFilter={anyFilter} onReset={reset} noun="pengiriman OTP" />
        ) : data ? (
          <div className={cn("overflow-x-auto", q.loading && "opacity-60")}>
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
                {data.items.map((r) => (
                  <OtpRow key={r.id} row={r} expanded={open === r.id} onToggle={() => setOpen(open === r.id ? null : r.id)} />
                ))}
              </tbody>
            </table>
          </div>
        ) : null}
        {data && <Pager page={data.page} totalPages={data.totalPages} totalItems={data.totalItems} perPage={data.perPage} loading={q.loading} onPage={setPage} />}
      </section>
    </>
  );
}

function OtpRow({ row: r, expanded, onToggle }: { row: OtpLog; expanded: boolean; onToggle: () => void }) {
  const m = OTP_META[r.status] ?? OTP_META.sent;
  const bad = r.status === "failed" || r.status === "send_failed";
  return (
    <Fragment>
      <tr className={cn("align-top", bad && "bg-danger-soft/25")}>
        <td className="py-2 pl-4">
          <button type="button" onClick={onToggle} aria-expanded={expanded} aria-label={`Detail OTP ${r.phoneMasked}`} className="rounded p-0.5 text-fg-muted hover:bg-surface-muted hover:text-fg">
            {expanded ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
          </button>
        </td>
        <td className="py-2 pr-3 font-mono whitespace-nowrap text-fg-muted">{fmt.format(new Date(r.createdAt))}</td>
        <td className="py-2 pr-3 font-mono">{r.phoneMasked}</td>
        <td className="py-2 pr-3">{OTP_PURPOSE_LABEL[r.purpose] ?? r.purpose}</td>
        <td className="py-2 pr-3">{providerLabel(r.provider)}</td>
        <td className="py-2 pr-3 text-right font-mono">{r.attempts}</td>
        <td className="py-2 pr-4">
          <Badge tone={m.tone}>
            <m.icon className="size-3" aria-hidden="true" />
            {OTP_STATUS_LABEL[r.status] ?? r.status}
          </Badge>
        </td>
      </tr>
      {expanded && (
        <tr>
          <td />
          <td colSpan={6} className="space-y-2 pr-4 pb-3">
            <dl className="grid grid-cols-[8rem_1fr] gap-x-3 gap-y-1">
              <dt className="text-fg-muted">Request id</dt>
              <dd className="font-mono">{r.requestId ?? "—"}</dd>
              {r.expiresAt && (
                <>
                  <dt className="text-fg-muted">Kedaluwarsa</dt>
                  <dd className="font-mono">{fmt.format(new Date(r.expiresAt))}</dd>
                </>
              )}
              {r.finishedAt && (
                <>
                  <dt className="text-fg-muted">Selesai</dt>
                  <dd className="font-mono">{fmt.format(new Date(r.finishedAt))}</dd>
                </>
              )}
            </dl>
            {r.message && <p className={cn("rounded-md border px-3 py-2", bad ? "border-danger/30 bg-danger-soft text-danger" : "border-border bg-surface-muted text-fg-muted")}>{r.message}</p>}
          </td>
        </tr>
      )}
    </Fragment>
  );
}
