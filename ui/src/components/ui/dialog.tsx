import { useEffect, useRef, type ReactNode, type SyntheticEvent } from "react";
import { X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

interface DialogProps {
  open: boolean;
  onClose: () => void;
  /** Escape ditekan; panggil e.preventDefault() untuk menahan dialog tetap terbuka. */
  onCancel?: (e: SyntheticEvent<HTMLDialogElement>) => void;
  labelledBy: string;
  /** center = modal di tengah; sheet = panel dari kanan (untuk form panjang). */
  variant?: "center" | "sheet";
  className?: string;
  children: ReactNode;
}

/** Dialog native (<dialog>) yang mengikuti prop `open`; Escape & klik latar menutup. */
export function Dialog({ open, onClose, onCancel, labelledBy, variant = "center", className, children }: DialogProps) {
  const ref = useRef<HTMLDialogElement>(null);

  useEffect(() => {
    const dialog = ref.current;
    if (!dialog) return;
    if (open && !dialog.open) dialog.showModal();
    if (!open && dialog.open) dialog.close();
  }, [open]);

  return (
    <dialog
      ref={ref}
      onClose={onClose}
      onCancel={onCancel}
      onClick={(e) => e.target === ref.current && onClose()}
      aria-labelledby={labelledBy}
      className={cn(
        "border border-border bg-surface p-0 text-fg shadow-xl backdrop:bg-fg/50",
        variant === "center" && "m-auto w-[calc(100%-2rem)] max-w-xl rounded-lg",
        variant === "sheet" && "my-0 mr-0 ml-auto h-dvh max-h-dvh w-full max-w-md border-y-0 border-r-0 open:flex open:flex-col",
        className,
      )}
    >
      {open && children}
    </dialog>
  );
}

export function DialogHeader({ id, title, description, onClose }: { id: string; title: ReactNode; description?: ReactNode; onClose: () => void }) {
  return (
    <header className="flex items-start gap-3 border-b border-border px-5 py-4">
      <div className="min-w-0 flex-1">
        <h2 id={id} className="text-base font-semibold">
          {title}
        </h2>
        {description && <p className="mt-0.5 text-xs text-fg-muted">{description}</p>}
      </div>
      <Button size="icon" variant="ghost" onClick={onClose} aria-label="Tutup">
        <X aria-hidden="true" />
      </Button>
    </header>
  );
}

export function DialogBody({ children }: { children: ReactNode }) {
  return <div className="max-h-[65vh] space-y-5 overflow-y-auto px-5 py-4">{children}</div>;
}

export function DialogFooter({ children }: { children: ReactNode }) {
  return <footer className="flex justify-end gap-2 border-t border-border px-5 py-3">{children}</footer>;
}

/** Blok pratinjau SQL — wajib tampil sebelum perubahan skema dieksekusi. */
/**
 * Pratinjau SQL. `env` menentukan lencana & catatan: di dev perubahan juga ditulis sebagai file migrasi,
 * di production tidak. `loading` menandai pratinjau dari server yang sedang dihitung.
 */
export function SqlPreview({ sql, env = "dev", loading, empty }: { sql: string; env?: "dev" | "production"; loading?: boolean; empty?: string }) {
  return (
    <div className="space-y-1.5">
      <div className="flex items-center gap-2">
        <p className="text-[13px] font-medium">Pratinjau SQL</p>
        <span className="rounded-full bg-accent-soft px-2 py-0.5 text-xs font-medium text-accent">{env === "production" ? "production" : "mode dev"}</span>
        {loading && <span className="text-xs text-fg-muted">menghitung…</span>}
      </div>
      <pre className="overflow-x-auto rounded-md bg-sidebar px-3 py-2.5 font-mono text-xs leading-relaxed text-sidebar-text">
        <code>{sql || empty || "—"}</code>
      </pre>
      {env === "dev" ? (
        <p className="text-xs text-fg-muted">
          Disimpan juga sebagai file migrasi di <span className="font-mono">migrations/</span> untuk di-commit.
        </p>
      ) : (
        <p className="text-xs text-fg-muted">Di production tidak ada file migrasi otomatis; catat perubahan ini sebagai migrasi di repo agar bisa direplikasi.</p>
      )}
    </div>
  );
}
