import type { ButtonHTMLAttributes } from "react";
import { Loader2 } from "lucide-react";
import { cn } from "@/lib/utils";

interface SwitchProps extends Omit<ButtonHTMLAttributes<HTMLButtonElement>, "onChange" | "role" | "aria-checked"> {
  checked: boolean;
  onCheckedChange: (next: boolean) => void;
  /** Perubahan sedang dikirim: saklar menampilkan indikator dan tidak bisa ditekan lagi. */
  busy?: boolean;
}

/** Saklar on/off yang bisa dipakai keyboard (Spasi/Enter) dan dibaca pembaca layar (role="switch"). */
export function Switch({ checked, onCheckedChange, busy, disabled, className, ...props }: SwitchProps) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-busy={busy || undefined}
      disabled={disabled || busy}
      onClick={() => onCheckedChange(!checked)}
      className={cn(
        "relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border border-transparent transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary disabled:cursor-not-allowed disabled:opacity-60",
        checked ? "bg-primary" : "bg-border",
        className,
      )}
      {...props}
    >
      <span className={cn("grid size-4 place-items-center rounded-full bg-surface shadow-sm transition-transform", checked ? "translate-x-[1.125rem]" : "translate-x-0.5")}>
        {busy && <Loader2 className="size-3 animate-spin text-fg-muted" aria-hidden="true" />}
      </span>
    </button>
  );
}
