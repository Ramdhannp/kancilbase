import { useEffect, useState } from "react";
import { Check, Copy } from "lucide-react";
import { cn } from "@/lib/utils";

export function CopyButton({ text, label = "Salin", className, checkClass = "text-primary-soft" }: { text: string; label?: string; className?: string; checkClass?: string }) {
  const [state, setState] = useState<"idle" | "copied" | "failed">("idle");

  useEffect(() => {
    if (state === "idle") return;
    const t = setTimeout(() => setState("idle"), 2000);
    return () => clearTimeout(t);
  }, [state]);

  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setState("copied");
    } catch {
      setState("failed");
    }
  }

  return (
    <button
      type="button"
      onClick={copy}
      className={cn(
        "inline-flex h-7 items-center gap-1.5 rounded-md px-2 text-xs font-medium text-sidebar-text hover:bg-sidebar-muted hover:text-white focus-visible:outline-2 focus-visible:outline-primary",
        className,
      )}
    >
      {state === "copied" ? <Check className={cn("size-3.5", checkClass)} aria-hidden="true" /> : <Copy className="size-3.5" aria-hidden="true" />}
      <span aria-live="polite">{state === "copied" ? "Tersalin" : state === "failed" ? "Gagal menyalin" : label}</span>
    </button>
  );
}
