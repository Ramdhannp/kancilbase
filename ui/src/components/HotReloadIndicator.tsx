import { useEffect, useRef, useState } from "react";
import { AlertTriangle, CheckCircle2, ChevronDown, FileCode2, Loader2, Power, RefreshCw, XCircle } from "lucide-react";
import { HOOKS_DIR, type HookFile, type HooksRuntime, type ReloadEvent } from "@/data/hooks";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

export type HotReloadState = "reloading" | "disabled" | "failing" | "active";

/** Status ringkas yang ditampilkan di header JS Hooks. */
export function hotReloadState(runtime: HooksRuntime, files: HookFile[], reloading: boolean): HotReloadState {
  if (reloading) return "reloading";
  if (!runtime.hotReload) return "disabled";
  if (files.some((f) => f.status === "error")) return "failing";
  return "active";
}

/** "3 mnt lalu", "2 jam lalu" — relatif ke `now` (jam mock agar stabil). */
export function timeAgo(iso: string, now: Date): string {
  const s = Math.max(0, Math.round((now.getTime() - new Date(iso).getTime()) / 1000));
  if (s < 10) return "baru saja";
  if (s < 60) return `${s} dtk lalu`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m} mnt lalu`;
  const h = Math.round(m / 60);
  if (h < 24) return `${h} jam lalu`;
  return `${Math.round(h / 24)} hari lalu`;
}

const STATE_META: Record<HotReloadState, { label: string; className: string; dot: string }> = {
  active: { label: "Hot reload aktif", className: "bg-primary-soft text-primary", dot: "bg-primary" },
  failing: { label: "Hot reload aktif · ada file gagal", className: "bg-danger-soft text-danger", dot: "bg-danger" },
  reloading: { label: "Memuat ulang…", className: "bg-info-soft text-info", dot: "bg-info" },
  disabled: { label: "Hot reload mati", className: "bg-surface-muted text-fg-muted", dot: "bg-fg-muted" },
};

const TRIGGER_LABEL: Record<ReloadEvent["trigger"], string> = {
  watcher: "File disimpan",
  manual: "Muat ulang manual",
  startup: "Server start",
};

function fmtTime(iso: string) {
  return new Date(iso).toISOString().slice(11, 19);
}

interface HotReloadIndicatorProps {
  runtime: HooksRuntime;
  files: HookFile[];
  events: ReloadEvent[];
  reloading: boolean;
  now: Date;
  onReload: () => void;
  onOpenFile: (path: string) => void;
}

export function HotReloadIndicator({ runtime, files, events, reloading, now, onReload, onOpenFile }: HotReloadIndicatorProps) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const state = hotReloadState(runtime, files, reloading);
  const meta = STATE_META[state];
  const last = events[0];
  const broken = files.filter((f) => f.status === "error");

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
        {state === "reloading" ? (
          <Loader2 className="size-3 animate-spin" aria-hidden="true" />
        ) : state === "disabled" ? (
          <Power className="size-3" aria-hidden="true" />
        ) : (
          <span className="relative flex size-2" aria-hidden="true">
            {state === "active" && <span className={cn("absolute inline-flex size-full animate-ping rounded-full opacity-60", meta.dot)} />}
            <span className={cn("relative inline-flex size-2 rounded-full", meta.dot)} />
          </span>
        )}
        <span role="status">{meta.label}</span>
        {last && state !== "reloading" && <span className="font-normal opacity-75">· {timeAgo(last.at, now)}</span>}
        <ChevronDown className="size-3 opacity-70" aria-hidden="true" />
      </button>

      {open && (
        <div role="dialog" aria-label="Status hot reload" className="absolute top-full left-0 z-30 mt-2 w-[22rem] rounded-lg border border-border bg-surface shadow-lg">
          <div className="space-y-2 border-b border-border p-3 text-xs">
            <p className="text-sm font-semibold">{meta.label}</p>
            {state === "disabled" ? (
              <p className="text-fg-muted">
                Mode <span className="font-mono">{runtime.env}</span>: watcher tidak berjalan. Perubahan file di <span className="font-mono">{HOOKS_DIR}/</span> baru
                dimuat setelah restart server atau lewat tombol Muat ulang.
              </p>
            ) : (
              <p className="text-fg-muted">
                Watcher memantau <span className="font-mono">{HOOKS_DIR}/</span> (debounce 300 ms). VM baru disiapkan di belakang; request yang sedang jalan
                diselesaikan oleh VM lama, jadi tidak ada downtime.
              </p>
            )}
            <dl className="grid grid-cols-[7.5rem_1fr] gap-x-3 gap-y-1">
              <dt className="text-fg-muted">Terakhir dimuat</dt>
              <dd>{last ? `${fmtTime(last.at)} UTC (${timeAgo(last.at, now)})` : "—"}</dd>
              <dt className="text-fg-muted">File aktif</dt>
              <dd>
                {files.length - broken.length} / {files.length}
              </dd>
            </dl>
            {broken.length > 0 && (
              <div className="space-y-1 rounded-md bg-danger-soft px-2.5 py-2 text-danger">
                <p className="flex items-center gap-1 font-semibold">
                  <AlertTriangle className="size-3.5" aria-hidden="true" />
                  Hook di file ini tidak aktif sampai diperbaiki
                </p>
                {broken.map((f) => (
                  <button
                    key={f.path}
                    type="button"
                    onClick={() => {
                      onOpenFile(f.path);
                      setOpen(false);
                    }}
                    className="block text-left font-mono underline-offset-2 hover:underline"
                  >
                    {f.path}:{f.error?.line} — {f.error?.message}
                  </button>
                ))}
              </div>
            )}
          </div>

          <div className="p-3">
            <p className="mb-1.5 text-[11px] font-semibold tracking-wide text-fg-muted uppercase">Riwayat muat ulang</p>
            <ol className="max-h-56 space-y-1.5 overflow-auto text-xs">
              {events.map((ev) => (
                <li key={ev.id} className="flex gap-2">
                  {ev.status === "ok" ? (
                    <CheckCircle2 className="mt-px size-3.5 shrink-0 text-primary" aria-label="Berhasil" />
                  ) : ev.status === "partial" ? (
                    <AlertTriangle className="mt-px size-3.5 shrink-0 text-accent" aria-label="Sebagian gagal" />
                  ) : (
                    <XCircle className="mt-px size-3.5 shrink-0 text-danger" aria-label="Gagal" />
                  )}
                  <div className="min-w-0 flex-1">
                    <p className="flex justify-between gap-2">
                      <span className="font-medium">{TRIGGER_LABEL[ev.trigger]}</span>
                      <span className="font-mono text-fg-muted">
                        {fmtTime(ev.at)} · {ev.durationMs} ms
                      </span>
                    </p>
                    {ev.changed.length > 0 && (
                      <p className="flex flex-wrap items-center gap-1 text-fg-muted">
                        <FileCode2 className="size-3" aria-hidden="true" />
                        <span className="font-mono">{ev.changed.join(", ")}</span>
                      </p>
                    )}
                    {ev.failed.length > 0 && <p className="text-danger">Gagal: {ev.failed.join(", ")}</p>}
                  </div>
                </li>
              ))}
            </ol>
            <Button size="sm" className="mt-3 w-full" onClick={onReload} disabled={reloading}>
              <RefreshCw aria-hidden="true" className={cn(reloading && "animate-spin")} />
              Muat ulang sekarang
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}
