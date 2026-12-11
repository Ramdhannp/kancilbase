import { markApiTried } from "@/lib/instanceStatus";
import { useEffect, useMemo, useState, type FormEvent } from "react";
import { Clock, EyeOff, FlaskConical, History, Inbox, Loader2, Lock, Menu, Search, Send, Trash2 } from "lucide-react";
import type { Collection, RecordValue } from "@/data/types";
import { AccessBadge, CodeBlock, MethodBadge, StatusBadge } from "@/components/ApiParts";
import { CopyButton } from "@/components/CopyButton";
import { FilterSortControls } from "@/components/FilterSortControls";
import { PageFieldsControls, ResponsePager } from "@/components/PageFieldsControls";
import { ExpandPicker } from "@/components/ExpandPicker";
import { ExpandPreview } from "@/components/ExpandPreview";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ruleAccess, type Endpoint } from "@/lib/api";
import { fetchApiPreview, listSampleRecords, tryRequest, type TryResponse } from "@/lib/previewApi";
import { useQuery } from "@/lib/useApi";
import { recordLabel } from "@/lib/records";
import { cn } from "@/lib/utils";
import { redactSecrets } from "@/lib/errors";
import { ErrorNotice } from "@/components/ErrorNotice";
import { explorerHref, parseExplorerHash } from "@/lib/explorerLink";
import { PublicOpIcon } from "@/components/PublicMarker";
import { lockedSuffix } from "@/lib/lock";
import { andFilters, searchableFields, searchFilter } from "@/lib/search";

/** Request dijalankan sungguhan dari browser: dengan sesi admin (superuser) atau tanpa token (anonim). Pengguna lain diuji lewat "Uji akses" di tab Rules. */
type AuthMode = "superuser" | "anon";

const AUTH_MODES: { id: AuthMode; label: string; hint: string }[] = [
  { id: "superuser", label: "Superuser", hint: "Memakai sesi admin; melewati semua rule" },
  { id: "anon", label: "Anonim", hint: "Tanpa token" },
];

/** Placeholder selama pratinjau endpoint dari server dimuat. */
const PLACEHOLDER: Endpoint = { id: "list", method: "GET", path: "", title: "", description: "", curl: "", fetch: "", sdk: "", responseStatus: "", response: null, statuses: [] };

interface HistoryItem {
  id: number;
  method: Endpoint["method"];
  url: string;
  auth: AuthMode;
  status: number;
  durationMs: number;
}

const shellQuote = (s: string) => `'${s.replace(/'/g, `'\\''`)}'`;

function buildCurl(baseUrl: string, method: Endpoint["method"], url: string, auth: AuthMode, body: string | null) {
  const BASE_URL = baseUrl;
  const lines = [method === "GET" ? `curl ${shellQuote(BASE_URL + url)}` : `curl -X ${method} ${shellQuote(BASE_URL + url)}`];
  if (auth !== "anon") lines.push(`  -H "Authorization: Bearer $${auth === "superuser" ? "SUPERUSER_TOKEN" : "TOKEN"}"`);
  if (body !== null) {
    let compact = body;
    try {
      compact = JSON.stringify(JSON.parse(body));
    } catch {
      /* kirim apa adanya */
    }
    lines.push(`  -H "Content-Type: application/json"`, `  -d ${shellQuote(compact)}`);
  }
  return lines.join(" \\\n");
}

/** Body awal yang lolos validasi: relation menunjuk record yang benar-benar ada. */
function initialBody(endpoint: Endpoint, c: Collection): string {
  if (endpoint.method !== "POST" && endpoint.method !== "PATCH") return "{}";
  const body: Record<string, RecordValue> = {};
  for (const f of c.fields) {
    if (f.system || f.hidden || f.type === "file") continue;
    switch (f.type) {
      case "relation":
        body[f.name] = null; // isi dengan id record tujuan
        break;
      case "select":
        body[f.name] = f.options?.[0] ?? null;
        break;
      case "number":
        body[f.name] = 1;
        break;
      case "bool":
        body[f.name] = false;
        break;
      case "date":
        body[f.name] = new Date().toISOString();
        break;
      case "json":
        body[f.name] = {};
        break;
      default:
        body[f.name] = f.name === "email" ? `baru${Math.floor(Math.random() * 1000)}@contoh.id` : `Contoh ${f.name}`;
    }
    if (endpoint.method === "PATCH") break; // cukup satu field untuk contoh update
  }
  if (c.type === "auth" && endpoint.method === "POST") {
    body.password = "rahasia123";
    body.passwordConfirm = "rahasia123";
  }
  return JSON.stringify(body, null, 2);
}

/** URL untuk dibaca manusia: query di-decode (yang dikirim tetap ter-encode). */
function readableUrl(url: string): string {
  try {
    return decodeURIComponent(url.replace(/\+/g, " "));
  } catch {
    return url;
  }
}

// `q` = pencarian cepat; tidak dikirim apa adanya, tapi digabung ke `filter` (lihat lib/search).
const DEFAULT_QUERY: Record<string, string> = { q: "", page: "1", perPage: "30", filter: "", sort: "-created_at", expand: "", fields: "" };

interface ApiExplorerProps {
  collections: Collection[];
  onOpenMenu: () => void;
}

export function ApiExplorer({ collections, onOpenMenu }: ApiExplorerProps) {
  // Collection & endpoint awal dibaca dari hash (#/api-explorer/<collection>/<endpoint>).
  const fromHash = () => {
    const link = parseExplorerHash(window.location.hash);
    const c = collections.find((x) => x.name === link.collection) ?? collections.find((x) => x.name === "posts") ?? collections[0];
    return { collectionId: c.id, endpointId: link.collection === c.name && link.endpoint ? link.endpoint : "list" };
  };
  const [collectionId, setCollectionId] = useState(() => fromHash().collectionId);
  const collection = collections.find((c) => c.id === collectionId) ?? collections[0];
  // Daftar endpoint, cuplikan, dan base URL dibangun server dari skema dan rule collection.
  const rulesKey = JSON.stringify(collection.rules);
  const previewQ = useQuery((signal) => fetchApiPreview(collection.id, signal), [collection.id, collection.fields.length, rulesKey]);
  const endpoints = useMemo(() => previewQ.data?.endpoints ?? [], [previewQ.data]);
  const BASE_URL = previewQ.data?.baseUrl ?? "";
  const [endpointId, setEndpointId] = useState(() => fromHash().endpointId);
  const endpoint = endpoints.find((e) => e.id === endpointId) ?? endpoints[0] ?? PLACEHOLDER;
  // Record contoh untuk {id} (30 pertama, dibaca dengan sesi admin).
  const sampleQ = useQuery((signal) => listSampleRecords(collection.name, 30, signal), [collection.name], { enabled: endpoint.path.includes("{id}") });
  const sampleRecords = sampleQ.data ?? [];

  // Hash diubah dari luar (tautan "Coba di API Explorer", tombol back) → ikuti.
  useEffect(() => {
    const onHash = () => {
      if (!window.location.hash.startsWith("#/api-explorer")) return;
      const next = fromHash();
      setCollectionId(next.collectionId);
      setEndpointId(next.endpointId);
    };
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [collections]);

  // Pilihan sekarang → hash, tanpa menambah riwayat browser untuk tiap klik.
  useEffect(() => {
    const href = explorerHref(collection.name, endpoint.id);
    if (window.location.hash !== href) window.history.replaceState(null, "", href);
  }, [collection.name, endpoint.id]);

  const [auth, setAuth] = useState<AuthMode>("superuser");
  const [query, setQuery] = useState(DEFAULT_QUERY);
  const [recordId, setRecordId] = useState("");
  const [body, setBody] = useState("{}");
  const [pending, setPending] = useState(false);
  const [response, setResponse] = useState<TryResponse | null>(null);
  const [history, setHistory] = useState<HistoryItem[]>([]);
  const [resetKey, setResetKey] = useState(0);
  const [view, setView] = useState<"json" | "relasi">("json");
  // Query & auth saat request terakhir dikirim: dasar penjelasan status kosong/error.
  const [lastSent, setLastSent] = useState<{ query: Record<string, string>; auth: AuthMode } | null>(null);

  // Ganti collection/endpoint → isi ulang contoh request.
  useEffect(() => {
    setQuery(DEFAULT_QUERY);
    setResetKey((k) => k + 1); // builder filter/sort ikut mulai dari awal
    setBody(initialBody(endpoint, collection));
    setResponse(null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [collection.id, endpoint.id]);

  const isAuthEndpoint = !endpoint.op;
  const hasBody = endpoint.method === "POST" || endpoint.method === "PATCH";
  const needsId = endpoint.path.includes("{id}");
  const rule = endpoint.op ? collection.rules[endpoint.op] : undefined;

  const buildUrl = (q: Record<string, string>) => {
    let path = endpoint.path.replace("{id}", encodeURIComponent(recordId || "{id}"));
    if (endpoint.id === "list" || endpoint.id === "view") {
      const qs = new URLSearchParams();
      const params = endpoint.id === "list" ? { ...q, filter: andFilters(q.filter ?? "", searchFilter(collection, q.q ?? "")) } : q;
      for (const [k, v] of Object.entries(params)) if (k !== "q" && v.trim() && (endpoint.id === "list" || k === "expand")) qs.set(k, v.trim());
      const s = qs.toString();
      if (s) path += `?${s}`;
    }
    return path;
  };
  const url = buildUrl(query);

  let bodyError: string | null = null;
  if (hasBody) {
    try {
      JSON.parse(body);
    } catch {
      bodyError = "JSON tidak valid.";
    }
  }
  // Explorer hanya menjalankan GET sungguhan; menulis data lewat tab Records, curl, atau "Uji akses" (simulasi).
  const readOnlyExplorer = endpoint.method !== "GET";
  const canSend = !pending && !!previewQ.data && !isAuthEndpoint && !readOnlyExplorer && !bodyError && (!needsId || recordId !== "");

  async function send(e?: FormEvent, override?: Record<string, string>, authOverride?: AuthMode) {
    e?.preventDefault();
    if (!canSend) return;
    const sentQuery = override ?? query;
    const sentAuth = authOverride ?? auth;
    const url = buildUrl(sentQuery);
    setPending(true);
    setLastSent({ query: sentQuery, auth: sentAuth });
    const res = await tryRequest(url, sentAuth === "anon");
    setPending(false);
    markApiTried();
    setResponse(res);
    setHistory((h) => [{ id: Date.now(), method: endpoint.method, url, auth: sentAuth, status: res.status, durationMs: res.durationMs }, ...h].slice(0, 8));
  }

  // Nilai sensitif (token, password, secret) disamarkan sebelum tampil atau disalin.
  const redacted = response?.body == null ? null : redactSecrets(response.body);
  const responseText = redacted ? JSON.stringify(redacted.value, null, 2) : "";
  const errorBody =
    response && response.status >= 400 && response.body && typeof response.body === "object" ? (response.body as { message?: string; data?: Record<string, unknown> }) : null;
  const bytes = new TextEncoder().encode(responseText).length;
  const canPreview = response !== null && response.status === 200 && (endpoint.id === "list" || endpoint.id === "view");
  const listMeta =
    endpoint.id === "list" && response?.status === 200 && response.body && typeof response.body === "object" && "totalPages" in response.body
      ? (response.body as { page: number; totalPages: number; totalItems: number; items: unknown[] })
      : null;

  function resendAsSuperuser() {
    setAuth("superuser");
    send(undefined, lastSent?.query, "superuser");
  }

  function clearSearchAndFilter() {
    const next = { ...query, q: "", filter: "", page: "1" };
    setQuery(next);
    setResetKey((k) => k + 1); // builder filter ikut kosong
    send(undefined, next);
  }

  /** Penjelasan list 200 tanpa item + satu aksi yang paling mungkin membantu. */
  function emptyListReason(): { title: string; detail: string; action?: { label: string; run: () => void } } | null {
    if (!listMeta || listMeta.items.length > 0 || !lastSent) return null;
    const q = lastSent.query;
    if (listMeta.totalItems > 0) {
      return {
        title: `Halaman ${listMeta.page} kosong`,
        detail: `Hanya ada ${listMeta.totalPages} halaman (${listMeta.totalItems} record) untuk query ini.`,
        action: {
          label: "Ke halaman 1",
          run: () => {
            const next = { ...query, page: "1" };
            setQuery(next);
            send(undefined, next);
          },
        },
      };
    }
    if ((q.q ?? "").trim() || (q.filter ?? "").trim()) {
      return {
        title: "Tidak ada record yang cocok",
        detail: "Pencarian atau filter menyaring semua record. Coba kata kunci lain atau longgarkan kondisinya.",
        action: { label: "Kosongkan pencarian & filter", run: clearSearchAndFilter },
      };
    }
    if ((collection.recordCount ?? 0) === 0) {
      return {
        title: `Collection ${collection.name} masih kosong`,
        detail: "Belum ada record sama sekali.",
        action: { label: "Buat record lewat endpoint ini", run: () => setEndpointId("create") },
      };
    }
    if (lastSent.auth !== "superuser") {
      return {
        title: "Semua baris tersaring oleh rule list",
        detail: `List tetap 200 tetapi hanya berisi baris yang lolos rule (${collection.rules.list ?? "kosong — hanya superuser"}) untuk pemanggil ${AUTH_MODES.find((m) => m.id === lastSent.auth)?.label.toLowerCase()}.`,
        action: { label: "Kirim ulang sebagai Superuser", run: resendAsSuperuser },
      };
    }
    return null;
  }
  const emptyReason = emptyListReason();

  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <header className="flex items-center gap-2 border-b border-border bg-surface px-4 py-3">
        <button
          type="button"
          onClick={onOpenMenu}
          className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg lg:hidden"
          aria-label="Buka menu"
        >
          <Menu className="size-5" />
        </button>
        <FlaskConical className="size-5 text-fg-muted" aria-hidden="true" />
        <h1 className="text-xl font-semibold">API Explorer</h1>
        <Badge tone="primary" className="ml-1" title="Request GET dijalankan sungguhan terhadap server ini">
          server nyata
        </Badge>
        <p className="ml-auto hidden font-mono text-xs text-fg-muted sm:block">{BASE_URL}</p>
      </header>

      <div className="min-h-0 flex-1 overflow-auto p-4">
        <div className="grid gap-4 xl:grid-cols-[17rem_1fr]">
          {/* Pemilih collection & endpoint */}
          <aside className="space-y-3 self-start">
            <div className="rounded-lg border border-border bg-surface p-3">
              <label htmlFor="explorer-collection" className="mb-1.5 block text-xs font-medium text-fg-muted">
                Collection
              </label>
              <select
                id="explorer-collection"
                value={collection.id}
                onChange={(e) => setCollectionId(e.target.value)}
                className="h-8 w-full rounded-md border border-border bg-surface px-2 font-mono text-[13px]"
              >
                {collections.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name} ({c.recordCount ?? c.records.length}){lockedSuffix(c)}
                  </option>
                ))}
              </select>
            </div>
            <nav aria-label="Endpoint" className="rounded-lg border border-border bg-surface p-1.5">
              <ul className="space-y-0.5">
                {endpoints.map((e) => (
                  <li key={e.id}>
                    <button
                      type="button"
                      onClick={() => setEndpointId(e.id)}
                      aria-current={e.id === endpoint.id ? "true" : undefined}
                      className={cn(
                        "flex w-full items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-[13px] transition-colors",
                        e.id === endpoint.id ? "bg-primary-soft/60 font-medium" : "hover:bg-surface-muted",
                      )}
                    >
                      <MethodBadge method={e.method} />
                      <span className="min-w-0 flex-1 truncate">{e.title}</span>
                      {e.op && collection.rules[e.op] === null && <Lock className="size-3.5 shrink-0 text-accent" aria-label="Hanya superuser" />}
                      <PublicOpIcon collection={collection} op={e.op} />
                    </button>
                  </li>
                ))}
              </ul>
            </nav>

            {history.length > 0 && (
              <div className="rounded-lg border border-border bg-surface">
                <div className="flex items-center justify-between border-b border-border px-3 py-2">
                  <p className="flex items-center gap-1.5 text-xs font-medium text-fg-muted">
                    <History className="size-3.5" aria-hidden="true" />
                    Riwayat
                  </p>
                  <button
                    type="button"
                    onClick={() => setHistory([])}
                    className="rounded-sm p-1 text-fg-muted hover:bg-surface-muted hover:text-fg"
                    aria-label="Hapus riwayat"
                  >
                    <Trash2 className="size-3.5" />
                  </button>
                </div>
                <ul className="divide-y divide-border">
                  {history.map((h) => (
                    <li key={h.id} className="flex items-center gap-2 px-3 py-1.5 text-xs">
                      <StatusBadge code={h.status} note="" />
                      <span className="font-mono text-[11px] text-fg-muted">{h.method}</span>
                      <span className="min-w-0 flex-1 truncate font-mono" title={h.url}>
                        {h.url.replace(/^\/api\/collections\//, "")}
                      </span>
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </aside>

          <section className="min-w-0 space-y-4" aria-label="Request dan response">
            <form onSubmit={send} className="space-y-4 rounded-lg border border-border bg-surface p-4">
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-sm font-semibold">{endpoint.title}</h2>
                {endpoint.op ? <AccessBadge access={ruleAccess(rule ?? null)} rule={rule} /> : <Badge>Auth</Badge>}
              </div>

              <div className="flex min-w-0 items-center gap-2 rounded-md border border-border bg-surface-muted px-2 py-1.5">
                <MethodBadge method={endpoint.method} />
                <code className="min-w-0 flex-1 font-mono text-[13px] break-all" aria-label="URL request" title={url}>
                  {readableUrl(url)}
                </code>
              </div>

              <fieldset>
                <legend className="mb-1.5 text-xs font-medium text-fg-muted">Kirim sebagai</legend>
                <div className="inline-flex flex-wrap rounded-md border border-border p-0.5">
                  {AUTH_MODES.map((m) => (
                    <label
                      key={m.id}
                      title={m.hint}
                      className={cn(
                        "cursor-pointer rounded-sm px-3 py-1 text-[13px] has-focus-visible:outline-2 has-focus-visible:outline-primary",
                        auth === m.id ? "bg-sidebar text-white" : "text-fg-muted hover:text-fg",
                      )}
                    >
                      <input type="radio" name="auth" value={m.id} checked={auth === m.id} onChange={() => setAuth(m.id)} className="sr-only" />
                      {m.label}
                    </label>
                  ))}
                </div>
              </fieldset>

              {needsId && (
                <div>
                  <label htmlFor="explorer-record" className="mb-1.5 block text-xs font-medium text-fg-muted">
                    Record <span className="font-mono">{"{id}"}</span>
                  </label>
                  {sampleRecords.length ? (
                    <select
                      id="explorer-record"
                      value={recordId}
                      onChange={(e) => setRecordId(e.target.value)}
                      className="h-8 w-full rounded-md border border-border bg-surface px-2 font-mono text-[13px]"
                    >
                      <option value="">— pilih record —</option>
                      {sampleRecords.map((r) => (
                        <option key={r.id} value={r.id}>
                          {recordLabel(r) === r.id ? r.id : `${recordLabel(r)} — ${r.id.slice(0, 8)}`}
                        </option>
                      ))}
                    </select>
                  ) : (
                    <p className="text-xs text-fg-muted">{sampleQ.loading ? "Memuat record…" : "Collection ini belum punya record yang terlihat. Buat dulu lewat tab Records."}</p>
                  )}
                </div>
              )}

              {endpoint.id === "list" && (
                <div className="space-y-4">
                  <div className="space-y-1.5">
                    <label htmlFor="explorer-search" className="block text-xs font-medium text-fg-muted">
                      Cari
                    </label>
                    <div className="relative">
                      <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
                      <input
                        id="explorer-search"
                        type="search"
                        value={query.q}
                        onChange={(e) => setQuery((q) => ({ ...q, q: e.target.value, page: "1" }))}
                        placeholder={searchableFields(collection).length ? `Kata kunci di ${searchableFields(collection).join(", ")}` : "Collection ini tidak punya field teks"}
                        disabled={searchableFields(collection).length === 0}
                        aria-describedby="explorer-search-hint"
                        className="h-8 w-full rounded-md border border-border bg-surface pr-2 pl-8 text-[13px] disabled:opacity-60"
                      />
                    </div>
                    <p id="explorer-search-hint" className="text-xs text-fg-muted">
                      Dikirim sebagai bagian <span className="font-mono">filter</span> (operator <span className="font-mono">~</span>), digabung dengan filter di bawah memakai{" "}
                      <span className="font-mono">&amp;&amp;</span>. Halaman kembali ke 1.
                    </p>
                  </div>
                  <FilterSortControls
                    key={resetKey}
                    collection={collection}
                    collections={collections}
                    filter={query.filter}
                    sort={query.sort}
                    onFilterChange={(filter) => setQuery((q) => ({ ...q, filter }))}
                    onSortChange={(sort) => setQuery((q) => ({ ...q, sort }))}
                  />
                  <div className="border-t border-border pt-4">
                    <PageFieldsControls collection={collection} collections={collections} query={query} onChange={(patch) => setQuery((q) => ({ ...q, ...patch }))} />
                  </div>
                </div>
              )}

              {endpoint.id === "view" && (
                <ExpandPicker collection={collection} collections={collections} value={query.expand} onChange={(expand) => setQuery((q) => ({ ...q, expand }))} />
              )}

              {hasBody && (
                <div>
                  <label htmlFor="explorer-body" className="mb-1.5 flex justify-between text-xs font-medium text-fg-muted">
                    <span>Body (JSON)</span>
                    {bodyError && <span className="text-danger">{bodyError}</span>}
                  </label>
                  <textarea
                    id="explorer-body"
                    value={body}
                    onChange={(e) => setBody(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) send();
                    }}
                    spellCheck={false}
                    rows={Math.min(14, Math.max(4, body.split("\n").length))}
                    aria-invalid={bodyError ? true : undefined}
                    className={cn(
                      "w-full rounded-md border bg-surface px-3 py-2 font-mono text-[13px] leading-relaxed focus-visible:outline-2 focus-visible:outline-primary-soft",
                      bodyError ? "border-danger" : "border-border focus-visible:border-primary",
                    )}
                  />
                </div>
              )}

              {readOnlyExplorer && !isAuthEndpoint && (
                <p role="note" className="rounded-md border border-border bg-surface-muted px-3 py-2 text-xs text-fg-muted">
                  Explorer hanya menjalankan request <span className="font-mono">GET</span> sungguhan agar tidak mengubah data tanpa sengaja. Untuk {endpoint.method}, salin curl di bawah, ubah data di tab
                  Records, atau simulasikan aksesnya dengan <span className="font-medium text-fg">Uji akses</span> di tab Rules.
                </p>
              )}
              {isAuthEndpoint && (
                <p className="rounded-md border border-border bg-surface-muted px-3 py-2 text-xs text-fg-muted">
                  Endpoint auth tidak dijalankan dari sini (butuh kredensial pengguna). Lihat contoh lengkapnya di tab API Preview.
                </p>
              )}

              <div className="flex flex-wrap items-center gap-2">
                <Button type="submit" variant="primary" disabled={!canSend}>
                  {pending ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Send aria-hidden="true" />}
                  Kirim
                </Button>
                {hasBody && <span className="text-xs text-fg-muted">Ctrl/⌘ + Enter</span>}
                <CopyButton
                  text={buildCurl(BASE_URL, endpoint.method, url, auth, hasBody ? body : null)}
                  label="Salin curl"
                  className="ml-auto text-fg-muted hover:bg-surface-muted hover:text-fg"
                />
              </div>
            </form>

            <div aria-live="polite" aria-busy={pending}>
              {response ? (
                <div className="space-y-2">
                  <div className="flex flex-wrap items-center gap-3 text-[13px]">
                    <StatusBadge code={response.status} size="lg" />
                    <span className="flex items-center gap-1 text-xs text-fg-muted">
                      <Clock className="size-3.5" aria-hidden="true" />
                      <span className="font-mono">{response.durationMs} ms</span>
                    </span>
                    <span className="font-mono text-xs text-fg-muted">{bytes} B</span>
                    {redacted && redacted.count > 0 && (
                      <span className="flex items-center gap-1 text-xs text-fg-muted">
                        <EyeOff className="size-3.5" aria-hidden="true" />
                        {redacted.count} nilai sensitif disamarkan
                      </span>
                    )}
                  </div>
                  {response.status >= 400 && (
                    <ErrorNotice status={response.status} message={errorBody?.message} fields={errorBody?.data} >
                      {[401, 403, 404].includes(response.status) && lastSent && lastSent.auth !== "superuser" && endpoint.op && (
                        <Button size="sm" onClick={resendAsSuperuser} disabled={pending}>
                          Kirim ulang sebagai Superuser
                        </Button>
                      )}
                    </ErrorNotice>
                  )}
                  {emptyReason && (
                    <div role="status" className="flex flex-wrap items-start gap-3 rounded-md border border-border bg-surface-muted px-3 py-2.5 text-xs">
                      <Inbox className="mt-px size-4 shrink-0 text-fg-muted" aria-hidden="true" />
                      <div className="min-w-0 flex-1 space-y-0.5">
                        <p className="font-semibold text-fg">{emptyReason.title}</p>
                        <p className="text-fg-muted">{emptyReason.detail}</p>
                      </div>
                      {emptyReason.action && (
                        <Button size="sm" onClick={emptyReason.action.run} disabled={pending}>
                          {emptyReason.action.label}
                        </Button>
                      )}
                    </div>
                  )}
                  {listMeta && (
                    <ResponsePager
                      {...listMeta}
                      disabled={pending}
                      onGo={(page) => {
                        const next = { ...query, page: String(page) };
                        setQuery(next);
                        send(undefined, next);
                      }}
                    />
                  )}
                  {responseText && canPreview && (
                    <div className="inline-flex rounded-md border border-border p-0.5 text-xs" role="group" aria-label="Tampilan response">
                      {(["json", "relasi"] as const).map((v) => (
                        <button
                          key={v}
                          type="button"
                          aria-pressed={view === v}
                          onClick={() => setView(v)}
                          className={cn("rounded-sm px-2.5 py-1", view === v ? "bg-sidebar text-white" : "text-fg-muted hover:text-fg")}
                        >
                          {v === "json" ? "JSON" : "Relasi"}
                        </button>
                      ))}
                    </div>
                  )}
                  {responseText && canPreview && view === "relasi" ? (
                    <ExpandPreview body={response.body} collection={collection} collections={collections} />
                  ) : responseText ? (
                    <CodeBlock title="Response" code={responseText} copy />
                  ) : (
                    <p className="rounded-lg border border-border bg-surface px-4 py-3 text-xs text-fg-muted">Tanpa body.</p>
                  )}
                </div>
              ) : (
                <p className="rounded-lg border border-dashed border-border-strong px-4 py-8 text-center text-[13px] text-fg-muted">
                  Tekan <span className="font-medium text-fg">Kirim</span> untuk menjalankan request GET sungguhan dan melihat response dari server.
                </p>
              )}
            </div>
          </section>
        </div>
      </div>
    </main>
  );
}
