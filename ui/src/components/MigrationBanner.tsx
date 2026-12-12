import { useState } from "react";
import { AlertTriangle, ArrowRight, X } from "lucide-react";
import { warningsSignature, type MigrationWarning } from "@/lib/migrationWarnings";
import { cn } from "@/lib/utils";

const KEY = "kb_mig_banner_dismissed";

function dismissed(sig: string): boolean {
  try {
    return sessionStorage.getItem(KEY) === sig;
  } catch {
    return false;
  }
}

/** Banner di atas semua halaman admin; ditutup per tab dan muncul lagi bila peringatannya berubah. */
export function MigrationBanner({ warnings }: { warnings: MigrationWarning[] }) {
  const sig = warningsSignature(warnings);
  const [hidden, setHidden] = useState<string | null>(() => (dismissed(sig) ? sig : null));
  if (warnings.length === 0 || hidden === sig) return null;
  const danger = warnings.some((w) => w.tone === "danger");

  function close() {
    try {
      sessionStorage.setItem(KEY, sig);
    } catch {
      // diabaikan: hanya berlaku sampai muat ulang
    }
    setHidden(sig);
  }

  return (
    <section
      aria-label="Peringatan migrasi"
      role={danger ? "alert" : "status"}
      className={cn("border-b border-l-4 border-b-border bg-surface px-4 py-2.5 text-xs text-fg", danger ? "border-l-danger" : "border-l-accent")}
    >
      <div className="flex items-start gap-2.5">
        <ul className="min-w-0 flex-1 space-y-1.5">
          {warnings.map((w) => (
            <li key={w.id} data-warning={w.id} className="flex items-start gap-2">
              <AlertTriangle className={cn("mt-px size-3.5 shrink-0", w.tone === "danger" ? "text-danger" : "text-accent")} aria-hidden="true" />
              <span className="min-w-0">
                <span className={cn("font-semibold", w.tone === "danger" && "text-danger")}>{w.title}.</span> <span className="text-fg-muted">{w.detail}</span>{" "}
                <a href={w.action.href} className="inline-flex items-center gap-1 font-medium text-primary underline underline-offset-2">
                  {w.action.label}
                  <ArrowRight className="size-3" aria-hidden="true" />
                </a>
              </span>
            </li>
          ))}
        </ul>
        <button type="button" onClick={close} className="shrink-0 rounded-md p-1 text-fg-muted hover:bg-surface-muted hover:text-fg focus-visible:outline-2 focus-visible:outline-primary" aria-label="Sembunyikan peringatan migrasi">
          <X className="size-4" aria-hidden="true" />
        </button>
      </div>
    </section>
  );
}
