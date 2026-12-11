import { AlertTriangle, Loader2, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import type { AuthError } from "@/lib/auth";

/** Layar saat UI baru dibuka: memuat status sesi/setup, atau galat dengan tombol coba lagi. */
export function BootScreen({ error, onRetry, label = "Memuat KancilBase…" }: { error?: AuthError; onRetry?: () => void; label?: string }) {
  return (
    <main className="grid min-h-full place-items-center bg-bg px-4 py-10">
      <div className="w-full max-w-sm space-y-4 text-center">
        <div className="mx-auto grid size-11 place-items-center rounded-lg bg-primary font-mono text-lg font-bold text-on-primary">K</div>
        {error ? (
          <div role="alert" className="space-y-3 rounded-lg border border-danger/30 bg-danger-soft p-4 text-danger">
            <AlertTriangle className="mx-auto size-5" aria-hidden="true" />
            <p className="text-sm font-semibold">{error.status === 0 ? "Tidak bisa menghubungi server" : error.message}</p>
            <p className="text-xs">{error.status === 0 ? "Periksa koneksi atau pastikan server KancilBase berjalan, lalu coba lagi." : (error.detail ?? "Coba lagi sebentar.")}</p>
            {onRetry && (
              <Button size="md" onClick={onRetry}>
                <RefreshCw aria-hidden="true" />
                Coba lagi
              </Button>
            )}
          </div>
        ) : (
          <p role="status" className="flex items-center justify-center gap-2 text-[13px] text-fg-muted">
            <Loader2 className="size-4 animate-spin" aria-hidden="true" />
            {label}
          </p>
        )}
      </div>
    </main>
  );
}
