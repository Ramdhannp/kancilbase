import { useMemo, useState } from "react";
import { FlaskConical, Lock } from "lucide-react";
import type { Collection } from "@/data/types";
import { Badge } from "@/components/ui/badge";
import { AccessBadge, CodeBlock, MethodBadge, StatusBadge } from "@/components/ApiParts";
import { ruleAccess, type Endpoint } from "@/lib/api";
import { fetchApiPreview } from "@/lib/previewApi";
import { useQuery } from "@/lib/useApi";
import { cn } from "@/lib/utils";
import { explorerHref } from "@/lib/explorerLink";
import { PublicOpIcon } from "@/components/PublicMarker";

type SnippetLang = "curl" | "fetch" | "sdk";

const SNIPPETS: { id: SnippetLang; label: string; title: string }[] = [
  { id: "curl", label: "curl", title: "curl" },
  { id: "fetch", label: "fetch", title: "JavaScript fetch" },
  { id: "sdk", label: "JS SDK", title: "JS SDK (v0.5)" },
];

const LANG_KEY = "kb_api_snippet_lang";

export function ApiPreview({ collection }: { collection: Collection }) {
  // Bahasa contoh diingat antar collection & kunjungan.
  const [lang, setLangState] = useState<SnippetLang>(() => {
    const v = localStorage.getItem(LANG_KEY);
    return v === "fetch" || v === "sdk" ? v : "curl";
  });
  const setLang = (v: SnippetLang) => {
    setLangState(v);
    localStorage.setItem(LANG_KEY, v);
  };
  // Cuplikan dibangun server dari skema, rule, dan record pertama; dimuat ulang saat skema/rule berubah.
  const rulesKey = JSON.stringify(collection.rules);
  const preview = useQuery((signal) => fetchApiPreview(collection.id, signal), [collection.id, collection.fields.length, rulesKey]);
  const endpoints = useMemo(() => preview.data?.endpoints ?? [], [preview.data]);
  const [activeId, setActiveId] = useState("list");
  const active: Endpoint | undefined = endpoints.find((e) => e.id === activeId) ?? endpoints[0];
  const BASE_URL = preview.data?.baseUrl ?? "";
  if (!active) {
    return (
      <div className="min-h-0 flex-1 overflow-auto p-4">
        {preview.error ? (
          <p role="alert" className="rounded-md bg-danger-soft px-3 py-2 text-sm text-danger">
            Pratinjau API tidak bisa dimuat: {preview.error.message}{" "}
            <button type="button" onClick={preview.reload} className="font-medium underline">
              Coba lagi
            </button>
          </p>
        ) : (
          <p role="status" className="text-sm text-fg-muted">
            Memuat pratinjau API…
          </p>
        )}
      </div>
    );
  }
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
                    <PublicOpIcon collection={collection} op={e.op} />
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
              {active.op && (
                <a
                  href={explorerHref(collection.name, active.id)}
                  className="ml-auto inline-flex items-center gap-1.5 rounded-md border border-border px-2 py-1 text-xs font-medium text-fg-muted hover:bg-surface-muted hover:text-fg"
                >
                  <FlaskConical className="size-3.5" aria-hidden="true" />
                  Coba di API Explorer
                </a>
              )}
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

          <div className="space-y-2">
            <div role="tablist" aria-label="Bahasa contoh request" className="inline-flex rounded-md border border-border bg-surface-muted p-0.5">
              {SNIPPETS.map((sn) => (
                <button
                  key={sn.id}
                  type="button"
                  role="tab"
                  aria-selected={lang === sn.id}
                  aria-controls="api-snippet"
                  onClick={() => setLang(sn.id)}
                  className={cn(
                    "rounded-sm px-2.5 py-1 text-xs font-medium",
                    lang === sn.id ? "bg-surface text-fg shadow-sm" : "text-fg-muted hover:text-fg",
                  )}
                >
                  {sn.label}
                </button>
              ))}
            </div>
            <div id="api-snippet" role="tabpanel">
              <CodeBlock
                title={`Request · ${SNIPPETS.find((sn) => sn.id === lang)!.title}`}
                code={active[lang]}
                copy
                wrap={lang === "curl"}
              />
            </div>
            {lang === "sdk" && (
              <p className="text-xs text-fg-muted">
                JS SDK <span className="font-mono">kancilbase</span> rilis di v0.5 (npm). Sampai saat itu, pakai fetch atau curl.
              </p>
            )}
          </div>

          {active.id === "list" && (
            <div className="overflow-x-auto rounded-lg border border-border bg-surface">
              <table className="w-full text-[13px]">
                <caption className="border-b border-border px-4 py-2 text-left text-xs font-medium text-fg-muted">Parameter query</caption>
                <tbody>
                  {(preview.data?.listParams ?? []).map((p) => (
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
                  <StatusBadge code={s.code} className="w-[8.5rem] justify-start" />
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
