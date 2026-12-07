import { Code2, Radio, Database, FileStack, FileText, FlaskConical, Settings, Users, X, type LucideIcon } from "lucide-react";
import { cn } from "@/lib/utils";

export type Page = "collections" | "api-explorer" | "migrations" | "hooks" | "realtime";

interface NavItem {
  label: string;
  icon: LucideIcon;
  page?: Page;
  /** Fitur di fase berikutnya: tampil tapi belum bisa diklik. */
  soon?: string;
}

const navItems: NavItem[] = [
  { label: "Collections", icon: Database, page: "collections" },
  { label: "API Explorer", icon: FlaskConical, page: "api-explorer" },
  { label: "Migrasi", icon: FileStack, page: "migrations" },
  { label: "JS Hooks", icon: Code2, page: "hooks" },
  { label: "Realtime", icon: Radio, page: "realtime" },
  { label: "Users", icon: Users, soon: "v0.3" },
  { label: "Logs", icon: FileText, soon: "v0.3" },
  { label: "Settings", icon: Settings, soon: "v0.3" },
];

interface AppSidebarProps {
  page: Page;
  env?: "dev" | "production";
  email: string;
  open: boolean;
  onClose: () => void;
}

export function AppSidebar({ page, env = "dev", email, open, onClose }: AppSidebarProps) {
  return (
    <>
      {/* Latar gelap saat menu terbuka di layar sempit */}
      <div className={cn("fixed inset-0 z-30 bg-fg/50 lg:hidden", open ? "block" : "hidden")} onClick={onClose} aria-hidden="true" />
      <aside
        className={cn(
          "fixed inset-y-0 left-0 z-40 flex w-56 flex-col bg-sidebar text-sidebar-text transition-transform lg:static lg:translate-x-0",
          open ? "translate-x-0" : "-translate-x-full",
        )}
        aria-label="Navigasi utama"
      >
        <div className="flex h-14 items-center gap-2.5 px-4">
          <div className="grid size-8 place-items-center rounded-md bg-primary font-mono text-sm font-bold text-on-primary">K</div>
          <div className="min-w-0 leading-tight">
            <p className="text-sm font-semibold text-white">KancilBase</p>
            <p className="text-xs text-sidebar-text-muted">Cilik, irit, lincah.</p>
          </div>
          <button
            type="button"
            className="ml-auto rounded-md p-1 text-sidebar-text-muted hover:bg-sidebar-muted hover:text-white lg:hidden"
            onClick={onClose}
            aria-label="Tutup menu"
          >
            <X className="size-4" />
          </button>
        </div>

        <nav className="flex-1 space-y-0.5 px-2 py-3">
          {navItems.map((item) => {
            const active = item.page === page;
            return (
              <a
                key={item.label}
                href={item.page ? `#/${item.page}` : undefined}
                onClick={item.page ? onClose : undefined}
                aria-current={active ? "page" : undefined}
                aria-disabled={item.soon ? true : undefined}
                title={item.soon ? `Hadir di ${item.soon}` : undefined}
                className={cn(
                  "flex items-center gap-2.5 rounded-md px-3 py-2 text-[13px]",
                  active && "bg-sidebar-muted font-medium text-white shadow-[inset_3px_0_0_var(--color-primary)]",
                  !active && !item.soon && "hover:bg-sidebar-muted hover:text-white",
                  item.soon && "cursor-not-allowed text-sidebar-text-muted",
                )}
              >
                <item.icon className={cn("size-4", active && "text-primary-soft")} aria-hidden="true" />
                <span>{item.label}</span>
                {item.soon && (
                  <span className="ml-auto rounded-sm bg-sidebar-muted px-1.5 py-0.5 font-mono text-[10px] text-sidebar-text-muted">
                    {item.soon}
                  </span>
                )}
              </a>
            );
          })}
        </nav>

        <div className="border-t border-sidebar-muted p-3">
          <div className="flex items-center gap-2.5 rounded-md px-2 py-1.5">
            <div className="grid size-7 place-items-center rounded-full bg-sidebar-muted text-xs font-semibold text-white uppercase">{email.charAt(0)}</div>
            <div className="min-w-0 flex-1 leading-tight">
              <p className="truncate text-xs text-white">{email}</p>
              <p className="text-[11px] text-sidebar-text-muted">Superuser</p>
            </div>
            <span
              className={cn(
                "rounded-sm px-1.5 py-0.5 font-mono text-[10px] font-semibold",
                env === "production" ? "bg-danger-soft text-danger" : "bg-accent-soft text-accent",
              )}
            >
              {env === "production" ? "PROD" : "DEV"}
            </span>
          </div>
        </div>
      </aside>
    </>
  );
}
