import { useMemo, useState } from "react";
import { Globe, Lock, LogIn, ShieldCheck } from "lucide-react";
import type { Collection } from "@/data/types";
import { Badge } from "@/components/ui/badge";
import { CopyButton } from "@/components/CopyButton";
import { BASE_URL, buildEndpoints, LIST_PARAMS, ruleAccess, type Access, type Endpoint, type HttpMethod } from "@/lib/api";
import { cn } from "@/lib/utils";

const methodClass: Record<HttpMethod, string> = {
  GET: "bg-info-soft text-info",
  POST: "bg-primary-soft text-primary",
  PATCH: "bg-accent-soft text-accent",
  DELETE: "bg-danger-soft text-danger",
};

function MethodBadge({ method, className }: { method: HttpMethod; className?: string }) {
  return (
    <span className={cn("inline-flex w-14 shrink-0 justify-center rounded-sm py-0.5 font-mono text-[11px] font-semibold", methodClass[method], className)}>
      {method}
    </span>
  );
}

function AccessBadge({ access, rule }: { access: Access; rule?: string | null }) {
  const tone = access.kind === "locked" ? "accent" : access.kind === "public" ? "primary" : "info";
  const Icon = access.kind === "locked" ? Lock : access.kind === "public" ? Globe : access.kind === "login" ? LogIn : ShieldCheck;
  return (
    <Badge tone={tone} title={rule ?? undefined}>
      <Icon className="size-3" aria-hidden="true" />
      {access.label}
    </Badge>
  );
}

function statusTone(code: number) {
  if (code < 300) return "text-primary";
  if (code === 401 || code === 429) return "text-accent";
  return "text-danger";
}

function CodeBlock({ title, code, copy, wrap }: { title: string; code: string; copy?: boolean; wrap?: boolean }) {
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

export function ApiPreview({ collection }: { collection: Collection }) {
  const endpoints = useMemo(() => buildEndpoints(collection), [collection]);
  const [activeId, setActiveId] = useState(endpoints[0].id);
  const active: Endpoint = endpoints.find((e) => e.id === activeId) ?? endpoints[0];
  const rule = active.op ? collection.rules[active.op] : undefined;
  const access = active.op ? ruleAccess(rule ?? null) : null;
  const anyLocked = endpoints.some((e) => e.op && collection.rules[e.op] === null);

  return (
    <div className="min-h-0 flex-1 overflow-auto p-4">
      <div className="grid gap-4 xl:grid-cols-[18rem_1fr]">
        {/* Daftar endpoint */}
        <nav aria-label="Endpoint" className="self-start rounded-lg border border-border bg-surface p-1.5">
          <p className="px-2.5 pt-1.5 pb-2 font-mono text-[11px] break-all text-fg-muted">{BASE_URL}</p>
          <ul className="space-y-0.5">
            {endpoints.map((e) => {
              const selected = e.id === active.id;
              return (
                <li key={e.id}>
                  <button
                    type="button"
                    onClick={() => setActiveId(e.id)}
                    aria-current={selected ? "true" : undefined}
                    className={cn(
                      "flex w-full items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-[13px] transition-colors",
                      selected ? "bg-primary-soft/60 font-medium" : "hover:bg-surface-muted",
                    )}
                  >
                    <MethodBadge method={e.method} />
                    <span className="min-w-0 flex-1 truncate">{e.title}</span>
                    {e.op && collection.rules[e.op] === null && <Lock className="size-3.5 shrink-0 text-accent" aria-label="Hanya superuser" />}
                  </button>
                </li>
              );
            })}
          </ul>
        </nav>

        {/* Detail endpoint */}
        <section aria-labelledby="endpoint-title" className="min-w-0 space-y-4">
          <div className="space-y-2 rounded-lg border border-border bg-surface p-4">
            <div className="flex flex-wrap items-center gap-2">
              <h3 id="endpoint-title" className="text-sm font-semibold">
                {active.title}
              </h3>
              {access && <AccessBadge access={access} rule={rule} />}
              {!active.op && <Badge>Auth</Badge>}
            </div>
            <p className="flex min-w-0 items-center gap-2">
              <MethodBadge method={active.method} />
              <code className="min-w-0 font-mono text-[13px] break-all">{active.path}</code>
            </p>
            <p className="text-[13px] text-fg-muted">{active.description}</p>
            {active.op && (
              <p className="text-xs text-fg-muted">
                Rule <span className="font-mono">{active.op}</span>:{" "}
                <code className="rounded-sm bg-surface-muted px-1.5 py-0.5 font-mono text-fg">{rule ?? "kosong — hanya superuser"}</code>
              </p>
            )}
          </div>

          {access?.kind === "locked" && (
            <p className="flex gap-2 rounded-md border border-accent/30 bg-accent-soft px-3 py-2.5 text-xs text-accent">
              <Lock className="mt-px size-3.5 shrink-0" aria-hidden="true" />
              Rule ini masih kosong, jadi contoh di bawah hanya berhasil dengan token superuser. Atur rule di tab Rules untuk membukanya.
            </p>
          )}

          <CodeBlock title="Request · curl" code={active.curl} copy wrap />

          {active.id === "list" && (
            <div className="overflow-x-auto rounded-lg border border-border bg-surface">
              <table className="w-full text-[13px]">
                <caption className="border-b border-border px-4 py-2 text-left text-xs font-medium text-fg-muted">Parameter query</caption>
                <tbody>
                  {LIST_PARAMS.map((p) => (
                    <tr key={p.name} className="border-t border-border first:border-t-0">
                      <th scope="row" className="w-24 px-4 py-2 text-left font-mono text-xs font-semibold">
                        {p.name}
                      </th>
                      <td className="min-w-48 px-4 py-2 text-xs text-fg-muted">{p.text}</td>
                      <td className="px-4 py-2 font-mono text-xs whitespace-nowrap">{p.example}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}

          {active.response ? (
            <CodeBlock title={`Response · ${active.responseStatus}`} code={active.response} />
          ) : (
            <p className="rounded-lg border border-border bg-surface px-4 py-3 text-xs text-fg-muted">
              Response <span className="font-mono text-fg">{active.responseStatus}</span> — tanpa body.
            </p>
          )}

          <div className="rounded-lg border border-border bg-surface">
            <p className="border-b border-border px-4 py-2 text-xs font-medium text-fg-muted">Status code</p>
            <ul className="divide-y divide-border">
              {active.statuses.map((s) => (
                <li key={s.code} className="flex gap-3 px-4 py-2 text-[13px]">
                  <span className={cn("w-9 font-mono font-semibold", statusTone(s.code))}>{s.code}</span>
                  <span className="text-fg-muted">{s.text}</span>
                </li>
              ))}
            </ul>
          </div>

          <p className="text-xs text-fg-muted">
            Field hidden tidak pernah muncul di response. Format error:{" "}
            <code className="font-mono text-fg">{'{ "code": 403, "message": "Rule menolak akses.", "data": {} }'}</code>
            {anyLocked && " · Ikon gembok = hanya superuser."}
          </p>
        </section>
      </div>
    </div>
  );
}
