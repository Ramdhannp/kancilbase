import { useMemo, useState } from "react";
import { AlertTriangle, Code2, Globe, LogIn, Search, ShieldCheck, type LucideIcon } from "lucide-react";
import type { HookExecution, HookFile, HttpMethod, RouteAuth } from "@/data/hooks";
import { MethodBadge } from "@/components/ApiParts";
import { CopyButton } from "@/components/CopyButton";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { BASE_URL } from "@/lib/api";
import { RESERVED_PREFIXES, routeCurl, routeTable, type RouteEntry } from "@/lib/hooks";
import { cn } from "@/lib/utils";

const fmt = new Intl.DateTimeFormat("id-ID", { dateStyle: "short", timeStyle: "short", timeZone: "UTC" });

const AUTH_META: Record<RouteAuth, { label: string; icon: LucideIcon; tone: "primary" | "info" | "accent"; middleware: string }> = {
  public: { label: "Publik", icon: Globe, tone: "primary", middleware: "tanpa middleware" },
  auth: { label: "Login", icon: LogIn, tone: "info", middleware: "$apis.requireAuth()" },
  superuser: { label: "Superuser", icon: ShieldCheck, tone: "accent", middleware: "$apis.requireSuperuser()" },
};

const METHODS: (HttpMethod | "all")[] = ["all", "GET", "POST", "PATCH", "PUT", "DELETE"];

interface EndpointsViewProps {
  files: HookFile[];
  executions: HookExecution[];
  onOpen: (file: string, line: number) => void;
}

/** Daftar endpoint kustom (routerAdd) yang disusun dari file hooks yang dimuat. */
export function EndpointsView({ files, executions, onOpen }: EndpointsViewProps) {
  const routes = useMemo(() => routeTable(files, executions), [files, executions]);
  const [method, setMethod] = useState<HttpMethod | "all">("all");
  const [query, setQuery] = useState("");
  const [open, setOpen] = useState<string | null>(null);

  const q = query.trim().toLowerCase();
  const visible = routes.filter((r) => (method === "all" || r.method === method) && (!q || r.path.toLowerCase().includes(q) || r.file.toLowerCase().includes(q)));
  const problems = routes.filter((r) => !r.active);
  const key = (r: RouteEntry) => `${r.file}:${r.line}`;

  return (
    <div className="space-y-4">
      <p className="max-w-3xl text-[13px] text-fg-muted">
        Endpoint dari <span className="font-mono">routerAdd(method, path, handler, ...middleware)</span>. Route bawaan selalu didahulukan, dan bila method + path sama
        didaftarkan dua kali, yang dimuat lebih dulu yang dipakai.
      </p>

      {problems.length > 0 && (
        <div className="flex gap-2 rounded-md border border-accent/30 bg-accent-soft px-3 py-2.5 text-xs text-accent" role="status">
          <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
          <div>
            <p className="font-semibold">{problems.length} endpoint tidak akan pernah terpanggil.</p>
            <ul className="mt-1 space-y-0.5">
              {problems.map((r) => (
                <li key={key(r)}>
                  <span className="font-mono">
                    {r.method} {r.path}
                  </span>{" "}
                  ({r.file}:{r.line}) — {r.issues.map((i) => i.message).join(" ")}
                </li>
              ))}
            </ul>
          </div>
        </div>
      )}

      <section aria-labelledby="endpoints-title" className="rounded-lg border border-border bg-surface">
        <div className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-2.5">
          <h2 id="endpoints-title" className="text-sm font-semibold">
            Endpoint kustom
          </h2>
          <span className="font-mono text-xs text-fg-muted">{visible.length}</span>
          <div className="flex flex-wrap gap-1" role="group" aria-label="Saring method">
            {METHODS.map((m) => (
              <button
                key={m}
                type="button"
                aria-pressed={method === m}
                onClick={() => setMethod(m)}
                className={cn("rounded-md px-2 py-1 font-mono text-xs", method === m ? "bg-sidebar text-white" : "text-fg-muted hover:bg-surface-muted hover:text-fg")}
              >
                {m === "all" ? "Semua" : m}
              </button>
            ))}
          </div>
          <div className="relative ml-auto w-full sm:w-56">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
            <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Cari path atau file…" className="pl-8" aria-label="Cari endpoint" />
          </div>
        </div>

        {visible.length === 0 ? (
          <p className="px-4 py-8 text-center text-xs text-fg-muted">
            {routes.length === 0 ? (
              <>
                Belum ada endpoint kustom. Tambahkan <span className="font-mono">routerAdd("GET", "/api/hello", (c) =&gt; c.json(200, {"{}"}))</span> di folder hooks.
              </>
            ) : (
              "Tidak ada endpoint yang cocok."
            )}
          </p>
        ) : (
          <ul className="divide-y divide-border">
            {visible.map((r) => {
              const a = AUTH_META[r.auth];
              const expanded = open === key(r);
              return (
                <li key={key(r)} className={cn(!r.active && "bg-accent-soft/30")}>
                  <div className="grid items-center gap-x-3 gap-y-1.5 px-4 py-2.5 md:grid-cols-[minmax(0,1fr)_7rem_11rem_10rem_7rem]">
                    <button
                      type="button"
                      onClick={() => setOpen(expanded ? null : key(r))}
                      aria-expanded={expanded}
                      className="flex min-w-0 items-center gap-2 text-left"
                    >
                      <MethodBadge method={r.method} />
                      <span className={cn("truncate font-mono text-[13px]", !r.active && "text-fg-muted line-through decoration-accent/60")}>{r.path}</span>
                      {!r.active && (
                        <Badge tone="accent" className="shrink-0">
                          tidak aktif
                        </Badge>
                      )}
                    </button>
                    <span>
                      <Badge tone={a.tone} title={a.middleware}>
                        <a.icon className="size-3" aria-hidden="true" />
                        {a.label}
                      </Badge>
                    </span>
                    <button
                      type="button"
                      onClick={() => onOpen(r.file, r.line)}
                      className="flex min-w-0 items-center gap-1.5 text-left font-mono text-xs text-fg-muted hover:text-fg hover:underline"
                      title="Buka kode di tab File"
                    >
                      <Code2 className="size-3.5 shrink-0" aria-hidden="true" />
                      <span className="truncate">
                        {r.file}:{r.line}
                      </span>
                    </button>
                    <span className="font-mono text-xs text-fg-muted">
                      {r.calls ? (
                        <>
                          {r.calls}× · {r.avgMs} ms
                          {r.errors > 0 && <span className="text-danger"> · {r.errors} gagal</span>}
                        </>
                      ) : (
                        "belum dipanggil"
                      )}
                    </span>
                    <span className="text-xs text-fg-muted md:text-right">{r.lastAt ? fmt.format(new Date(r.lastAt)) : ""}</span>
                  </div>
                  {expanded && (
                    <div className="space-y-2 px-4 pb-3">
                      {r.issues.map((i) => (
                        <p key={i.kind} className="flex gap-1.5 text-xs text-accent">
                          <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
                          {i.message}
                        </p>
                      ))}
                      <p className="text-xs text-fg-muted">
                        Akses: <span className="font-mono">{a.middleware}</span>
                        {r.auth === "public" && ". Siapa pun bisa memanggil endpoint ini; rule collection tidak berlaku otomatis di handler."}
                      </p>
                      <div className="overflow-hidden rounded-md bg-sidebar">
                        <div className="flex items-center border-b border-sidebar-muted px-3 py-1">
                          <span className="font-mono text-[11px] text-sidebar-text-muted">curl</span>
                          <CopyButton text={routeCurl(BASE_URL, r)} className="ml-auto" />
                        </div>
                        <pre className="overflow-x-auto px-3 py-2 font-mono text-xs text-sidebar-text">
                          <code>{routeCurl(BASE_URL, r)}</code>
                        </pre>
                      </div>
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </section>

      <p className="text-xs text-fg-muted">
        Prefix yang dipakai route bawaan:{" "}
        {RESERVED_PREFIXES.map((p, i) => (
          <span key={p}>
            {i > 0 && ", "}
            <span className="font-mono">{p}</span>
          </span>
        ))}
        .
      </p>
    </div>
  );
}
