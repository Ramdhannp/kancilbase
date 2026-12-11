import { useEffect, useRef, useState } from "react";
import { ChevronDown, Loader2, RefreshCw, Wifi, WifiOff } from "lucide-react";
import { Button } from "@/components/ui/button";
import { backoffMs, POLL_MS, RETRY_LIMIT, type SseState } from "@/lib/realtime";
import { cn } from "@/lib/utils";

function fmtTime(iso: string) {
  return new Date(iso).toISOString().slice(11, 19);
}

const STATUS_META = {
  idle: { label: "Tidak tersambung", className: "bg-surface-muted text-fg-muted" },
  connecting: { label: "Menyambung…", className: "bg-info-soft text-info" },
  connected: { label: "Tersambung", className: "bg-primary-soft text-primary" },
  reconnecting: { label: "Terputus, menyambung ulang", className: "bg-accent-soft text-accent" },
  polling: { label: "Mode polling", className: "bg-danger-soft text-danger" },
} as const;

interface SseStatusIndicatorProps {
  sse: SseState;
  /** Jam browser (ms), diperbarui tiap detik saat terputus untuk hitung mundur. */
  clockMs: number;
  lastEventId: number;
  onRetryNow: () => void;
}

export function SseStatusIndicator({ sse, clockMs, lastEventId, onRetryNow }: SseStatusIndicatorProps) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const meta = STATUS_META[sse.status];
  const wait = sse.retryAt !== null ? Math.max(0, Math.ceil((sse.retryAt - clockMs) / 1000)) : null;

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  return (
    <div ref={ref} className="relative">
      <button
        type="button"
        onClick={() => setOpen((o) => !o)}
        aria-expanded={open}
        aria-haspopup="dialog"
        className={cn("inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-xs font-medium whitespace-nowrap", meta.className)}
      >
        {sse.status === "connected" ? (
          <Wifi className="size-3" aria-hidden="true" />
        ) : sse.status === "reconnecting" || sse.status === "connecting" ? (
          <Loader2 className="size-3 animate-spin" aria-hidden="true" />
        ) : (
          <WifiOff className="size-3" aria-hidden="true" />
        )}
        <span role="status" aria-live="polite">
          {sse.status === "connected" ? "SSE tersambung" : meta.label}
          {sse.status === "reconnecting" && wait !== null && ` · ${wait} dtk`}
          {sse.status === "polling" && ` · tiap ${POLL_MS / 1000} dtk`}
        </span>
        <ChevronDown className="size-3 opacity-70" aria-hidden="true" />
      </button>

      {open && (
        <div role="dialog" aria-label="Status koneksi realtime" className="fixed inset-x-4 z-30 mt-2 rounded-lg border border-border bg-surface text-xs shadow-lg sm:absolute sm:inset-x-auto sm:top-full sm:left-0 sm:w-[23rem]">
          <div className="space-y-2 border-b border-border p-3">
            <p className="text-sm font-semibold">{meta.label}</p>
            <p className="text-fg-muted">
              {sse.status === "idle"
                ? "Belum ada langganan. Hubungkan topik di panel Langganan."
                : sse.status === "connecting"
                  ? "Membuka EventSource ke /api/realtime."
                  : sse.status === "connected"
                ? "Admin UI menerima event lewat EventSource. Bila koneksi putus, klien menyambung ulang dengan jeda yang makin panjang (dengan jitter) dan header Last-Event-ID."
                : sse.status === "reconnecting"
                  ? "Event baru ditahan di server (outbox). Saat tersambung lagi, header Last-Event-ID membuat server mengirim ulang event yang terlewat."
                  : `SSE gagal ${RETRY_LIMIT} kali berturut-turut. Data diambil lewat REST tiap ${POLL_MS / 1000} dtk, sambil tetap mencoba SSE di latar.`}
            </p>
            <dl className="grid grid-cols-[8.5rem_1fr] gap-x-3 gap-y-1">
              <dt className="text-fg-muted">Last-Event-ID</dt>
              <dd className="font-mono">{lastEventId || "—"}</dd>
              {sse.downSince && (
                <>
                  <dt className="text-fg-muted">Terputus sejak</dt>
                  <dd className="font-mono">{fmtTime(sse.downSince)} UTC</dd>
                  <dt className="text-fg-muted">Percobaan gagal</dt>
                  <dd>
                    {sse.attempt}
                    {sse.status === "reconnecting" && ` dari ${RETRY_LIMIT} sebelum polling`}
                  </dd>
                  <dt className="text-fg-muted">Coba lagi</dt>
                  <dd>
                    {wait !== null ? `dalam ${wait} dtk` : "—"}
                    {sse.status === "reconnecting" && <span className="text-fg-muted"> (jeda {backoffMs(sse.attempt + 1) / 1000} dtk)</span>}
                  </dd>
                </>
              )}
            </dl>
            {sse.status !== "connected" && sse.status !== "idle" && sse.status !== "connecting" && (
              <Button size="sm" className="w-full" onClick={onRetryNow}>
                <RefreshCw aria-hidden="true" />
                Coba sambung sekarang
              </Button>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
