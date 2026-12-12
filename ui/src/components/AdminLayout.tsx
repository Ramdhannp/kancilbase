import type { ReactNode } from "react";
import { LogIn, LogOut, ShieldAlert } from "lucide-react";
import { Button } from "@/components/ui/button";
import { isSuperuser, type AdminSession } from "@/lib/auth";

interface AdminLayoutProps {
  session: AdminSession;
  sidebar: ReactNode;
  /** Peringatan di atas semua halaman (mis. selisih migrasi). */
  banner?: ReactNode;
  children: ReactNode;
  onLogout: () => void;
  /** Server menolak dengan 403 not_superuser walau sesi terlihat sah. */
  forbidden?: boolean;
}

/**
 * Kerangka area admin: sidebar + konten, hanya untuk superuser. Token yang sah tapi bukan dari
 * _superusers (mis. akun users dari aplikasi di domain yang sama) mendapat halaman 403, bukan isi admin.
 */
export function AdminLayout({ session, sidebar, banner, children, onLogout, forbidden }: AdminLayoutProps) {
  if (forbidden || !isSuperuser(session)) return <ForbiddenPage session={session} onLogout={onLogout} />;
  return (
    <div className="flex h-full overflow-hidden">
      <a
        href="#admin-main"
        onClick={(e) => {
          e.preventDefault();
          document.getElementById("admin-main")?.focus();
        }}
        className="sr-only z-50 rounded-md bg-surface px-3 py-2 text-sm focus:not-sr-only focus:fixed focus:top-2 focus:left-2"
      >
        Lompat ke konten
      </a>
      {sidebar}
      <div id="admin-main" tabIndex={-1} className="flex min-w-0 flex-1 flex-col overflow-hidden outline-none">
        {banner}
        <div className="flex min-h-0 min-w-0 flex-1 overflow-hidden">{children}</div>
      </div>
    </div>
  );
}

function ForbiddenPage({ session, onLogout }: { session: AdminSession; onLogout: () => void }) {
  return (
    <main className="grid min-h-full place-items-center bg-bg px-4 py-10">
      <div className="w-full max-w-md space-y-4 rounded-lg border border-border bg-surface p-6 text-center shadow-sm">
        <div className="mx-auto grid size-11 place-items-center rounded-full bg-danger-soft text-danger">
          <ShieldAlert className="size-5" aria-hidden="true" />
        </div>
        <div className="space-y-1">
          <p className="font-mono text-xs text-fg-muted">403</p>
          <h1 className="text-lg font-semibold">Area ini khusus superuser</h1>
          <p className="text-[13px] text-fg-muted">
            Kamu masuk sebagai <span className="font-medium text-fg">{session.record.email}</span> dari collection{" "}
            <span className="font-mono text-fg">{session.collection}</span>. Akun aplikasi tidak bisa membuka admin UI maupun endpoint{" "}
            <span className="font-mono">/api/admin/*</span>.
          </p>
        </div>
        <div className="flex flex-col gap-2 sm:flex-row sm:justify-center">
          <Button variant="primary" size="md" onClick={onLogout}>
            <LogIn aria-hidden="true" />
            Masuk sebagai superuser
          </Button>
          <Button size="md" onClick={onLogout}>
            <LogOut aria-hidden="true" />
            Keluar
          </Button>
        </div>
        <p className="text-xs text-fg-muted">Butuh akses? Minta superuser lain menambahkan email kamu di collection _superusers.</p>
      </div>
    </main>
  );
}
