import { Globe, Lock, LogIn, ShieldCheck } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { CopyButton } from "@/components/CopyButton";
import type { Access, HttpMethod } from "@/lib/api";
import { cn } from "@/lib/utils";

const methodClass: Record<HttpMethod, string> = {
  GET: "bg-info-soft text-info",
  POST: "bg-primary-soft text-primary",
  PATCH: "bg-accent-soft text-accent",
  DELETE: "bg-danger-soft text-danger",
};

export function MethodBadge({ method, className }: { method: HttpMethod; className?: string }) {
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

