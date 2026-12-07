import { Globe, Lock, LogIn, ShieldCheck } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { CopyButton } from "@/components/CopyButton";
import type { Access, HttpMethod } from "@/lib/api";
import { cn } from "@/lib/utils";

const methodClass: Record<HttpMethod | "PUT", string> = {
  GET: "bg-info-soft text-info",
  POST: "bg-primary-soft text-primary",
  PATCH: "bg-accent-soft text-accent",
  PUT: "bg-accent-soft text-accent",
  DELETE: "bg-danger-soft text-danger",
};

export function MethodBadge({ method, className }: { method: HttpMethod | "PUT"; className?: string }) {
  return (
    <span className={cn("inline-flex w-14 shrink-0 justify-center rounded-sm py-0.5 font-mono text-[11px] font-semibold", methodClass[method], className)}>
      {method}
    </span>
  );
}

export function AccessBadge({ access, rule }: { access: Access; rule?: string | null }) {
  const tone = access.kind === "locked" ? "accent" : access.kind === "public" ? "primary" : "info";
  const Icon = access.kind === "locked" ? Lock : access.kind === "public" ? Globe : access.kind === "login" ? LogIn : ShieldCheck;
  return (
    <Badge tone={tone} title={rule ?? undefined}>
      <Icon className="size-3" aria-hidden="true" />
      {access.label}
    </Badge>
  );
}

export function statusTone(code: number) {
  if (code < 300) return "text-primary";
  if (code === 401 || code === 429) return "text-accent";
  return "text-danger";
}

export function CodeBlock({ title, code, copy, wrap }: { title: string; code: string; copy?: boolean; wrap?: boolean }) {
  return (
    <div className="overflow-hidden rounded-lg bg-sidebar">
      <div className="flex items-center justify-between border-b border-sidebar-muted px-3 py-1.5">
        <span className="text-xs text-sidebar-text-muted">{title}</span>
        {copy && <CopyButton text={code} />}
      </div>
      <pre className={cn("max-h-80 overflow-auto px-3 py-2.5 font-mono text-xs leading-relaxed text-sidebar-text", wrap && "break-all whitespace-pre-wrap")}>
        <code>{code}</code>
      </pre>
    </div>
  );
}


const STATUS_TEXT: Record<number, string> = {
  200: "OK",
  201: "Created",
  204: "No Content",
  400: "Bad Request",
  401: "Unauthorized",
  403: "Forbidden",
  404: "Not Found",
  405: "Method Not Allowed",
  409: "Conflict",
  429: "Too Many Requests",
  500: "Server Error",
};

const STATUS_MEANING: Record<number, string> = {
  200: "Berhasil. Untuk list, baris yang tidak lolos rule tersaring diam-diam.",
  204: "Berhasil tanpa body.",
  400: "Input atau parameter tidak valid.",
  401: "Belum login, token tidak valid, atau kedaluwarsa.",
  403: "Record boleh dilihat, tapi operasi ini ditolak rule (create ditolak juga 403).",
  404: "Tidak ada, atau tidak lolos rule view — keberadaan record tidak dibocorkan.",
  409: "Bentrok dengan data lain, mis. masih dirujuk relation.",
  429: "Terlalu banyak percobaan; tunggu sebentar.",
};

export function statusSoft(code: number) {
  if (code < 300) return "bg-primary-soft text-primary";
  if (code === 401 || code === 429) return "bg-accent-soft text-accent";
  return "bg-danger-soft text-danger";
}

/** Badge status HTTP: kode + nama, dengan penjelasan arti di tooltip. */
export function StatusBadge({ code, note, size = "sm", className }: { code: number; note?: string; size?: "sm" | "lg"; className?: string }) {
  const text = note ?? STATUS_TEXT[code] ?? "";
  return (
    <span
      title={STATUS_MEANING[code]}
      className={cn(
        "inline-flex items-center gap-1 rounded-full font-mono font-semibold whitespace-nowrap",
        size === "lg" ? "px-2.5 py-1 text-sm" : "px-2 py-0.5 text-[11px]",
        statusSoft(code),
        className,
      )}
    >
      {code}
      {text && <span className="font-sans font-medium opacity-90">{text}</span>}
    </span>
  );
}
