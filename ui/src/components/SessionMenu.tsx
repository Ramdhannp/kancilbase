import { useEffect, useRef, useState } from "react";
import { ChevronUp, UserX, Clock, KeyRound, Loader2, LogOut, RefreshCw, ShieldOff, Timer } from "lucide-react";
import type { AdminSession } from "@/lib/auth";
import { cn } from "@/lib/utils";

function fmtClock(iso: string) {
  return new Date(iso).toISOString().slice(11, 16);
}

function fmtLeft(ms: number) {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return `${s} dtk`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m} mnt`;
  const h = Math.floor(m / 60);
  return h < 24 ? `${h} jam` : `${Math.floor(h / 24)} hari`;
}

export type RefreshState = "idle" | "refreshing" | "error";

interface SessionMenuProps {
  session: AdminSession;
  env: "dev" | "production";
  refreshState: RefreshState;
  onRefresh: () => void;
  onLogout: () => void;
  /** Hanya mode dev, data tiruan. */
  onSimulateExpiring?: () => void;
  onSimulateRevoke?: () => void;
  onSimulateNonAdmin?: () => void;
}

export function SessionMenu({ session, env, refreshState, onRefresh, onLogout, onSimulateExpiring, onSimulateRevoke, onSimulateNonAdmin }: SessionMenuProps) {
  const [open, setOpen] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const t = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, []);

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

  const accessLeft = new Date(session.expiresAt).getTime() - now;
  const refreshLeft = session.refreshExpiresAt ? new Date(session.refreshExpiresAt).getTime() - now : null;
  const soon = accessLeft < 2 * 60 * 1000;
  const email = session.record.email;

  return (
    <div ref={ref} className="relative">
      {open && (
        <div role="dialog" aria-label="Status sesi" className="absolute bottom-full left-0 z-50 mb-2 w-72 rounded-lg border border-border bg-surface text-xs text-fg shadow-lg">
          <div className="space-y-1 border-b border-border p-3">
            <p className="truncate text-sm font-semibold">{email}</p>
            <p className="text-fg-muted">
              Superuser · sesi <span className="font-mono">_superusers</span>
            </p>
          </div>
          <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1.5 p-3">
            <dt className="flex items-center gap-1 text-fg-muted">
              <Clock className="size-3" aria-hidden="true" />
              Masuk
            </dt>
            <dd>{fmtClock(session.issuedAt)} UTC</dd>
            <dt className="flex items-center gap-1 text-fg-muted">
              <Timer className="size-3" aria-hidden="true" />
              Token akses
            </dt>
            <dd className={cn(soon && "text-accent")}>
              {accessLeft > 0 ? `${fmtLeft(accessLeft)} lagi` : "kedaluwarsa"}
              <span className="block text-[11px] text-fg-muted">
                {refreshState === "refreshing" ? "Sedang diperbarui…" : refreshState === "error" ? "Gagal diperbarui, mencoba lagi" : "Diperbarui otomatis 1 menit sebelum habis"}
              </span>
            </dd>
            <dt className="flex items-center gap-1 text-fg-muted">
              <KeyRound className="size-3" aria-hidden="true" />
              Sesi berakhir
            </dt>
            <dd>{refreshLeft !== null ? `${fmtLeft(refreshLeft)} lagi, lalu harus masuk ulang` : "—"}</dd>
            {session.refreshedAt && (
              <>
                <dt className="text-fg-muted">Diperbarui</dt>
                <dd>{fmtClock(session.refreshedAt)} UTC</dd>
              </>
            )}
          </dl>
          <div className="space-y-1 border-t border-border p-2">
            <button
              type="button"
              onClick={onRefresh}
              disabled={refreshState === "refreshing"}
              className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-surface-muted disabled:opacity-50"
            >
              {refreshState === "refreshing" ? <Loader2 className="size-3.5 animate-spin" aria-hidden="true" /> : <RefreshCw className="size-3.5" aria-hidden="true" />}
              Perbarui sesi sekarang
            </button>
            <button type="button" onClick={onLogout} className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-danger hover:bg-danger-soft">
              <LogOut className="size-3.5" aria-hidden="true" />
              Keluar
            </button>
          </div>
          {env === "dev" && (onSimulateExpiring || onSimulateRevoke) && (
            <div className="space-y-1 border-t border-dashed border-border p-2">
              <p className="px-2 text-[10px] font-semibold tracking-wide text-fg-muted uppercase">Simulasi (data tiruan)</p>
              {onSimulateExpiring && (
                <button type="button" onClick={onSimulateExpiring} className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-surface-muted">
                  <Timer className="size-3.5" aria-hidden="true" />
                  Token habis dalam 70 dtk
                </button>
              )}
              {onSimulateRevoke && (
                <button type="button" onClick={onSimulateRevoke} className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-surface-muted">
                  <ShieldOff className="size-3.5" aria-hidden="true" />
                  Cabut sesi dari perangkat lain
                </button>
              )}
              {onSimulateNonAdmin && (
                <button type="button" onClick={onSimulateNonAdmin} className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-surface-muted">
                  <UserX className="size-3.5" aria-hidden="true" />
                  Pakai token akun users (bukan superuser)
                </button>
              )}
            </div>
          )}
        </div>
      )}
      <button
        type="button"
        onClick={() => setOpen((o) => !o)}
        aria-expanded={open}
        aria-haspopup="dialog"
        className="flex w-full items-center gap-2.5 rounded-md px-2 py-1.5 text-left hover:bg-sidebar-muted"
      >
        <span className="relative grid size-7 shrink-0 place-items-center rounded-full bg-sidebar-muted text-xs font-semibold text-white uppercase">
          {email.charAt(0)}
          <span
            className={cn(
              "absolute -right-0.5 -bottom-0.5 size-2.5 rounded-full border-2 border-sidebar",
              refreshState === "error" ? "bg-danger" : soon ? "bg-accent" : "bg-primary",
            )}
            aria-hidden="true"
          />
        </span>
        <span className="min-w-0 flex-1 leading-tight">
          <span className="block truncate text-xs text-white">{email}</span>
          <span className="block text-[11px] text-sidebar-text-muted">
            {refreshState === "refreshing" ? "Memperbarui sesi…" : refreshState === "error" ? "Sesi bermasalah" : soon ? `Sesi diperbarui ${fmtLeft(Math.max(0, accessLeft - 60_000))} lagi` : "Sesi aktif"}
          </span>
        </span>
        <span
          className={cn("rounded-sm px-1.5 py-0.5 font-mono text-[10px] font-semibold", env === "production" ? "bg-danger-soft text-danger" : "bg-accent-soft text-accent")}
        >
          {env === "production" ? "PROD" : "DEV"}
        </span>
        <ChevronUp className="size-3.5 text-sidebar-text-muted" aria-hidden="true" />
      </button>
    </div>
  );
}
