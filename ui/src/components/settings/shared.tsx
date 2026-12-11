import { useId, type ReactNode } from "react";
import { AlertTriangle, Loader2, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import type { ApiError } from "@/lib/http";

/** Label + kontrol + petunjuk/galat. `children` menerima id untuk dihubungkan ke label. */
export function Field({ label, hint, error, optional, children }: { label: string; hint?: ReactNode; error?: string; optional?: boolean; children: (id: string, describedBy: string | undefined) => ReactNode }) {
  const id = useId();
  const describedBy = error ? `${id}-err` : hint ? `${id}-hint` : undefined;
  return (
    <div className="space-y-1.5">
      <label htmlFor={id} className="flex items-center gap-2 text-[13px] font-medium">
        {label}
        {optional && <span className="text-xs font-normal text-fg-muted">opsional</span>}
      </label>
      {children(id, describedBy)}
      {error ? (
        <p id={`${id}-err`} role="alert" className="text-xs text-danger">
          {error}
        </p>
      ) : hint ? (
        <p id={`${id}-hint`} className="text-xs text-fg-muted">
          {hint}
        </p>
      ) : null}
    </div>
  );
}

export function Panel({ title, description, children, id }: { title: string; description?: ReactNode; children: ReactNode; id: string }) {
  return (
    <section aria-labelledby={id} className="space-y-4 rounded-lg border border-border bg-surface p-4">
      <div>
        <h2 id={id} className="text-sm font-semibold">
          {title}
        </h2>
        {description && <p className="mt-0.5 text-xs text-fg-muted">{description}</p>}
      </div>
      {children}
    </section>
  );
}

export function LoadingBlock({ label }: { label: string }) {
  return (
    <p className="flex items-center gap-2 text-xs text-fg-muted" role="status">
      <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
      {label}
    </p>
  );
}

export function LoadFailed({ what, error, onRetry }: { what: string; error: ApiError; onRetry: () => void }) {
  return (
    <div className="flex flex-wrap items-center gap-3 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="alert">
      <AlertTriangle className="size-3.5 shrink-0" aria-hidden="true" />
      <span className="flex-1">
        {what} tidak bisa dimuat: {error.message}
      </span>
      <Button size="sm" onClick={onRetry}>
        <RefreshCw aria-hidden="true" />
        Coba lagi
      </Button>
    </div>
  );
}

export function SaveBar({ dirty, saving, failure, onSave, onReset, savedAt }: { dirty: boolean; saving: boolean; failure?: string | null; onSave: () => void; onReset: () => void; savedAt?: boolean }) {
  return (
    <div className="flex flex-wrap items-center gap-3 border-t border-border pt-3">
      <p className="min-w-0 flex-1 text-xs" role="status">
        {failure ? <span className="text-danger">{failure}</span> : dirty ? <span className="text-fg-muted">Ada perubahan yang belum disimpan.</span> : savedAt ? <span className="text-primary">Tersimpan.</span> : <span className="text-fg-muted">Tidak ada perubahan.</span>}
      </p>
      <Button variant="ghost" onClick={onReset} disabled={!dirty || saving}>
        Batalkan perubahan
      </Button>
      <Button variant="primary" onClick={onSave} disabled={!dirty || saving}>
        {saving && <Loader2 className="animate-spin" aria-hidden="true" />}
        {saving ? "Menyimpan…" : "Simpan"}
      </Button>
    </div>
  );
}

export const selectClass = "h-8 w-full rounded-md border border-border bg-surface px-2 text-[13px] text-fg focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-primary";
