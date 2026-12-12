import { cn } from "@/lib/utils";
import { MIN_PASSWORD, type PasswordCheck } from "@/lib/auth";

const BAR_TONE = ["bg-danger", "bg-danger", "bg-accent", "bg-primary", "bg-primary"];

interface PasswordMeterProps {
  id: string;
  password: string;
  check: PasswordCheck;
  /** Pesan galat dari server/validasi; menggantikan petunjuk. */
  error?: string;
  hint?: string;
}

/** Meter kekuatan password + petunjuk/galat di bawah input (dipakai form daftar dan reset). */
export function PasswordMeter({ id, password, check, error, hint }: PasswordMeterProps) {
  return (
    <div id={id} className="space-y-1">
      {password && (
        <div className="flex items-center gap-2">
          <div className="flex flex-1 gap-1" aria-hidden="true">
            {[0, 1, 2, 3].map((i) => (
              <span key={i} className={cn("h-1 flex-1 rounded-full", i < check.score ? BAR_TONE[check.score] : "bg-surface-muted")} />
            ))}
          </div>
          <span className="w-20 text-right text-[11px] text-fg-muted">{check.label}</span>
        </div>
      )}
      {error ? (
        <p className="text-xs text-danger">{error}</p>
      ) : (
        <p className="text-xs text-fg-muted">{password && check.issues.length ? check.issues[0] : (hint ?? `Minimal ${MIN_PASSWORD} karakter.`)}</p>
      )}
    </div>
  );
}
