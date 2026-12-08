import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

interface AuthShellProps {
  title: string;
  subtitle?: ReactNode;
  env: "dev" | "production";
  children: ReactNode;
  footer?: ReactNode;
}

/** Kerangka halaman akun publik (lupa/reset password, verifikasi email): logo, judul, kartu, penanda env. */
export function AuthShell({ title, subtitle, env, children, footer }: AuthShellProps) {
  return (
    <main className="grid min-h-full place-items-center bg-bg px-4 py-10">
      <div className="w-full max-w-sm space-y-5">
        <div className="flex flex-col items-center gap-2 text-center">
          <div className="grid size-11 place-items-center rounded-lg bg-primary font-mono text-lg font-bold text-on-primary">K</div>
          <h1 className="text-xl font-semibold">{title}</h1>
          {subtitle && <p className="text-[13px] text-fg-muted">{subtitle}</p>}
        </div>
        {children}
        <div className="space-y-2 text-center text-xs text-fg-muted">
          {footer}
          <p className={cn("font-mono text-[10px]", env === "production" ? "text-danger" : "text-accent")}>{env === "production" ? "PRODUCTION" : "DEV"}</p>
        </div>
      </div>
    </main>
  );
}

/** Kotak status di dalam kartu: info (biru), sukses, atau bahaya. */
export function Notice({ tone, title, children }: { tone: "info" | "success" | "danger"; title: string; children?: ReactNode }) {
  const style = {
    info: "border-info/30 bg-info-soft text-info",
    success: "border-primary/30 bg-primary-soft text-primary",
    danger: "border-danger/30 bg-danger-soft text-danger",
  }[tone];
  return (
    <div role={tone === "danger" ? "alert" : "status"} className={cn("space-y-0.5 rounded-md border px-3 py-2 text-xs", style)}>
      <p className="font-semibold">{title}</p>
      {children && <div>{children}</div>}
    </div>
  );
}
