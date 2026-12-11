import { useEffect, useRef, useState } from "react";
import { ChevronUp, Clock, KeyRound, Loader2, LogOut, MonitorSmartphone, RefreshCw, Timer, XCircle } from "lucide-react";
import { listOwnSessions, revokeOtherSessions, revokeOwnSession, type AdminSession, type OwnSession } from "@/lib/auth";
import { useQuery } from "@/lib/useApi";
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

/** Ringkas User-Agent jadi "Browser · OS" tanpa pustaka. */
export function deviceLabel(ua: string): string {
  if (!ua) return "Perangkat tidak dikenal";
  const browser = /Edg\//.test(ua) ? "Edge" : /Firefox\//.test(ua) ? "Firefox" : /Chrome\//.test(ua) ? "Chrome" : /Safari\//.test(ua) ? "Safari" : /curl\//i.test(ua) ? "curl" : "Browser";
  const os = /Windows/.test(ua) ? "Windows" : /Android/.test(ua) ? "Android" : /iPhone|iPad/.test(ua) ? "iOS" : /Mac OS X/.test(ua) ? "macOS" : /Linux/.test(ua) ? "Linux" : "";
  return os ? `${browser} · ${os}` : browser;
}

export type RefreshState = "idle" | "refreshing" | "error";

interface SessionMenuProps {
  session: AdminSession;
  env: "dev" | "production";
  refreshState: RefreshState;
  onRefresh: () => void;
  onLogout: () => void;
  onNotice?: (message: string) => void;
}

export function SessionMenu({ session, env, refreshState, onRefresh, onLogout, onNotice }: SessionMenuProps) {
  const [open, setOpen] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  const [busy, setBusy] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const ref = useRef<HTMLDivElement>(null);
  const sessions = useQuery((signal) => listOwnSessions(signal), [], { enabled: open });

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
  const refreshLeft = new Date(session.refreshExpiresAt).getTime() - now;
  const soon = accessLeft < 2 * 60 * 1000;
  const email = session.record.email;
  const list = sessions.data ?? [];
  const current = list.find((s) => s.current);
  const others = list.filter((s) => !s.current);

  async function revokeOne(s: OwnSession) {
    setBusy(s.id);
    setActionError(null);
    try {
      await revokeOwnSession(s.id);
      onNotice?.("Sesi perangkat itu dicabut.");
      sessions.reload();
    } catch (e) {
      setActionError(e instanceof Error ? e.message : "Gagal mencabut sesi.");
    } finally {
      setBusy(null);
    }
  }

  async function revokeAllOthers() {
    setBusy("others");
    setActionError(null);
    try {
      const n = await revokeOtherSessions();
      onNotice?.(n > 0 ? `${n} sesi lain dicabut.` : "Tidak ada sesi lain yang aktif.");
      sessions.reload();
    } catch (e) {
      setActionError(e instanceof Error ? e.message : "Gagal mencabut sesi.");
    } finally {
      setBusy(null);
    }
  }

  return (
    <div ref={ref} className="relative">
      {open && (
        <div role="dialog" aria-label="Status sesi" className="absolute bottom-full left-0 z-50 mb-2 max-h-[80vh] w-72 overflow-y-auto rounded-lg border border-border bg-surface text-xs text-fg shadow-lg">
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
            <dd>{current ? `${fmtClock(current.createdAt)} UTC` : sessions.loading ? "…" : "—"}</dd>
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
            <dd>{refreshLeft > 0 ? `${fmtLeft(refreshLeft)} lagi, lalu harus masuk ulang` : "segera"}</dd>
            {session.refreshedAt && (
              <>
                <dt className="text-fg-muted">Diperbarui</dt>
                <dd>{fmtClock(session.refreshedAt)} UTC</dd>
              </>
            )}
          </dl>
          <div className="space-y-1.5 border-t border-border p-3">
            <p className="flex items-center gap-1 font-medium">
              <MonitorSmartphone className="size-3" aria-hidden="true" />
              Sesi aktif{sessions.data ? ` (${list.length})` : ""}
            </p>
            {sessions.loading && !sessions.data && <p className="text-fg-muted">Memuat…</p>}
            {sessions.error && (
              <p role="alert" className="text-danger">
                Daftar sesi tidak bisa dimuat. {sessions.error.message}
              </p>
            )}
            {sessions.data && others.length === 0 && <p className="text-fg-muted">Tidak ada sesi lain.</p>}
            {others.map((s) => (
              <div key={s.id} className="flex items-center gap-2 rounded-md bg-surface-muted px-2 py-1.5">
                <div className="min-w-0 flex-1">
                  <p className="truncate font-medium">{deviceLabel(s.userAgent)}</p>
                  <p className="truncate text-[11px] text-fg-muted">
                    <span className="font-mono">{s.ip || "—"}</span> · aktif {fmtClock(s.lastActiveAt)} UTC
                  </p>
                </div>
                <button
                  type="button"
                  onClick={() => revokeOne(s)}
                  disabled={busy !== null}
                  className="rounded-sm p-1 text-danger hover:bg-danger-soft disabled:opacity-50"
                  aria-label={`Cabut sesi ${deviceLabel(s.userAgent)} ${s.ip}`}
                >
                  {busy === s.id ? <Loader2 className="size-3.5 animate-spin" aria-hidden="true" /> : <XCircle className="size-3.5" aria-hidden="true" />}
                </button>
              </div>
            ))}
            {others.length > 0 && (
              <button type="button" onClick={revokeAllOthers} disabled={busy !== null} className="w-full rounded-md border border-border px-2 py-1.5 text-left text-danger hover:bg-danger-soft disabled:opacity-50">
                {busy === "others" ? "Mencabut…" : "Keluarkan semua perangkat lain"}
              </button>
            )}
            {actionError && (
              <p role="alert" className="text-danger">
                {actionError}
              </p>
            )}
          </div>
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
