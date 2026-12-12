import { useMemo, useState } from "react";
import { AlertTriangle, CheckCircle2, CircleSlash, Clock, Globe, KeyRound, Loader2, Menu, Power, Puzzle, RefreshCw, Search, Settings2, ShieldCheck, Webhook, XCircle, type LucideIcon } from "lucide-react";
import type { Plugin, PluginContributionKind } from "@/data/plugins";
import type { HookExecution, HookFile } from "@/data/hooks";
import { relativeIn } from "@/lib/hooks";
import { summarizeLogic, type LogicCount } from "@/lib/logicSummary";
import { countContributions, disableImpact, missingSettings, needsAttention, pendingReload, pluginStatus, settingFilled, type PluginStatus } from "@/lib/plugins";
import { fetchPlugins, savePluginConfig, setPluginEnabled } from "@/lib/pluginsApi";
import { useQuery } from "@/lib/useApi";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { Dialog, DialogBody, DialogFooter, DialogHeader } from "@/components/ui/dialog";
import { PluginConfigSheet } from "@/components/PluginConfigForm";
import { PluginLogView } from "@/components/PluginLogView";
import { cn } from "@/lib/utils";

const dateFmt = new Intl.DateTimeFormat("id-ID", { dateStyle: "medium", timeStyle: "short", timeZone: "UTC" });
const fmt = { format: (d: Date) => dateFmt.format(d) };

const STATUS_META: Record<PluginStatus, { label: string; icon: LucideIcon; tone: "primary" | "neutral" | "accent" | "danger" }> = {
  active: { label: "Aktif", icon: CheckCircle2, tone: "primary" },
  disabled: { label: "Nonaktif", icon: CircleSlash, tone: "neutral" },
  needs_config: { label: "Perlu konfigurasi", icon: KeyRound, tone: "accent" },
  error: { label: "Gagal dimuat", icon: XCircle, tone: "danger" },
};

const KIND_META: Record<PluginContributionKind, { label: string; plural: string; icon: LucideIcon }> = {
  route: { label: "Endpoint", plural: "Endpoint", icon: Globe },
  hook: { label: "Hook", plural: "Hook", icon: Webhook },
  job: { label: "Job", plural: "Job", icon: Clock },
};

type Filter = "all" | "active" | "disabled" | "attention";

const FILTERS: { id: Filter; label: string }[] = [
  { id: "all", label: "Semua" },
  { id: "active", label: "Aktif" },
  { id: "disabled", label: "Nonaktif" },
  { id: "attention", label: "Perlu perhatian" },
];

function StatusBadge({ plugin }: { plugin: Plugin }) {
  const m = STATUS_META[pluginStatus(plugin)];
  return (
    <Badge tone={m.tone}>
      <m.icon className="size-3" aria-hidden="true" />
      {m.label}
    </Badge>
  );
}

function SummaryCard({ label, value, tone, icon: Icon }: { label: string; value: number; tone: string; icon: LucideIcon }) {
  return (
    <div className="rounded-lg border border-border bg-surface px-4 py-3">
      <p className="flex items-center gap-1.5 text-xs text-fg-muted">
        <Icon className="size-3.5" aria-hidden="true" />
        {label}
      </p>
      <p className={cn("font-mono text-2xl font-semibold", tone)}>{value}</p>
    </div>
  );
}

const LOGIC_CARDS: { id: "hooks" | "endpoints" | "jobs"; label: string; icon: LucideIcon; href: string; idleHint: string }[] = [
  { id: "hooks", label: "Hook data", icon: Webhook, href: "#/hooks/records", idleHint: "dari plugin nonaktif atau gagal dimuat" },
  { id: "endpoints", label: "Endpoint", icon: Globe, href: "#/hooks/routes", idleHint: "tertutup route lain atau dari plugin tidak aktif" },
  { id: "jobs", label: "Job terjadwal", icon: Clock, href: "#/hooks/cron", idleHint: "jadwal tidak valid atau nama ganda" },
];

function LogicCard({ label, icon: Icon, href, idleHint, count, extra }: { label: string; icon: LucideIcon; href: string; idleHint: string; count: LogicCount; extra?: string }) {
  const empty = count.running === 0 && count.idle === 0;
  return (
    <div className="flex flex-col rounded-lg border border-border bg-surface px-4 py-3">
      <p className="flex items-center gap-1.5 text-xs text-fg-muted">
        <Icon className="size-3.5" aria-hidden="true" />
        {label}
        <a href={href} className="ml-auto text-primary underline-offset-2 hover:underline" aria-label={`Lihat ${label.toLowerCase()}`}>
          Lihat
        </a>
      </p>
      <p className="font-mono text-2xl font-semibold" aria-label={`${count.running} ${label.toLowerCase()} berjalan`}>
        {count.running}
        <span className="ml-1.5 font-sans text-xs font-normal text-fg-muted">berjalan</span>
      </p>
      {empty ? (
        <p className="mt-1 text-xs text-fg-muted">Belum ada yang terdaftar.</p>
      ) : (
        <ul className="mt-1 space-y-0.5 text-xs text-fg-muted">
          <li>
            {count.fromFiles} dari file <span className="font-mono">kb_hooks</span> · {count.fromPlugins} dari plugin
          </li>
          {extra && <li>{extra}</li>}
          {count.idle > 0 && (
            <li className="text-accent">
              {count.idle} tidak berjalan ({idleHint})
            </li>
          )}
          {count.failed24h > 0 && (
            <li className="text-danger">
              <a href="#/hooks/logs" className="underline-offset-2 hover:underline">
                {count.failed24h} gagal dalam 24 jam
              </a>
            </li>
          )}
        </ul>
      )}
    </div>
  );
}

export type PluginsView = "plugins" | "logs";

const VIEWS: { id: PluginsView; label: string; href: string }[] = [
  { id: "plugins", label: "Plugin", href: "#/plugins" },
  { id: "logs", label: "Log OTP & pembayaran", href: "#/plugins/logs" },
];

interface PluginsPageProps {
  view: PluginsView;
  /** File dan log eksekusi kb_hooks, untuk panel ringkasan logika. */
  hookFiles: HookFile[];
  hookRuns: HookExecution[];
  onNotice: (message: string) => void;
  onOpenMenu: () => void;
}

export function PluginsPage({ view, hookFiles, hookRuns, onNotice, onOpenMenu }: PluginsPageProps) {
  const [now] = useState(() => new Date());
  const pluginsQ = useQuery((signal) => fetchPlugins(signal), []);
  const plugins = useMemo(() => pluginsQ.data ?? [], [pluginsQ.data]);
  const replacePlugin = (next: Plugin) => pluginsQ.setData((prev) => (prev ?? []).map((p) => (p.name === next.name ? next : p)));
  const logic = useMemo(() => summarizeLogic({ files: hookFiles, executions: hookRuns, plugins, now }), [hookFiles, hookRuns, plugins, now]);
  const [filter, setFilter] = useState<Filter>("all");
  const [query, setQuery] = useState("");
  const [selectedName, setSelectedName] = useState(plugins[0]?.name ?? "");
  const [confirming, setConfirming] = useState<Plugin | null>(null);
  const [configuring, setConfiguring] = useState<string | null>(null);
  // Plugin yang perubahannya sedang dikirim, dan kegagalan terakhir per plugin (status lama tetap berlaku).
  const [busy, setBusy] = useState<ReadonlySet<string>>(new Set());
  const [failed, setFailed] = useState<Record<string, string>>({});

  async function apply(p: Plugin, enabled: boolean) {
    if (busy.has(p.name)) return;
    setBusy((b) => new Set(b).add(p.name));
    setFailed(({ [p.name]: _drop, ...rest }) => rest);
    try {
      const res = await setPluginEnabled(p.name, enabled);
      replacePlugin(res.plugin);
      const missing = missingSettings(res.plugin).length;
      onNotice(
        enabled && missing > 0
          ? `Plugin ${p.name} diaktifkan, tetapi ${missing} pengaturan wajib belum terisi.`
          : !res.changed
            ? `Plugin ${p.name} sudah ${enabled ? "aktif" : "nonaktif"}.`
            : `Plugin ${p.name} ${enabled ? "diaktifkan" : "dinonaktifkan"}${res.impact.routes + res.impact.hooks + res.impact.jobs > 0 ? ` (${res.impact.routes} endpoint, ${res.impact.hooks} hook, ${res.impact.jobs} job)` : ""}.`,
      );
    } catch (e) {
      const why = e instanceof Error ? e.message : "kesalahan tidak diketahui";
      setFailed((f) => ({ ...f, [p.name]: `${enabled ? "Gagal mengaktifkan" : "Gagal menonaktifkan"} ${p.title}: ${why} Statusnya tidak berubah.` }));
    } finally {
      setBusy((b) => {
        const next = new Set(b);
        next.delete(p.name);
        return next;
      });
    }
  }

  const attention = plugins.filter(needsAttention);
  const active = plugins.filter((p) => pluginStatus(p) === "active");
  const disabled = plugins.filter((p) => !p.enabled);

  const q = query.trim().toLowerCase();
  const visible = useMemo(
    () =>
      plugins
        .filter((p) => {
          if (filter === "active") return pluginStatus(p) === "active";
          if (filter === "disabled") return !p.enabled;
          if (filter === "attention") return needsAttention(p);
          return true;
        })
        .filter((p) => !q || p.name.includes(q) || p.title.toLowerCase().includes(q) || p.description.toLowerCase().includes(q)),
    [plugins, filter, q],
  );
  const selected = plugins.find((p) => p.name === selectedName) ?? visible[0] ?? plugins[0];

  function toggle(p: Plugin) {
    // Menonaktifkan plugin yang sedang melayani endpoint atau hook perlu konfirmasi; mengaktifkan langsung.
    if (p.enabled && p.routes.length + p.hooks.length + p.jobs.length > 0) setConfirming(p);
    else void apply(p, !p.enabled);
  }

  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <header className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-4 py-3">
        <button type="button" onClick={onOpenMenu} className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg lg:hidden" aria-label="Buka menu">
          <Menu className="size-5" />
        </button>
        <Puzzle className="size-5 text-fg-muted" aria-hidden="true" />
        <h1 className="text-xl font-semibold">Plugin</h1>
        <span className="font-mono text-xs text-fg-muted">{plugins.length} terdaftar</span>
        <nav aria-label="Bagian Plugin" className="-mb-3 flex w-full gap-1">
          {VIEWS.map((v) => (
            <a
              key={v.id}
              href={v.href}
              aria-current={view === v.id ? "page" : undefined}
              className={cn("border-b-2 px-3 py-2 text-[13px] font-medium whitespace-nowrap", view === v.id ? "border-primary text-primary" : "border-transparent text-fg-muted hover:text-fg")}
            >
              {v.label}
            </a>
          ))}
        </nav>
      </header>

      {view === "logs" ? (
        <div className="min-h-0 flex-1 overflow-auto p-4">
          <PluginLogView />
        </div>
      ) : (
      <div className="min-h-0 flex-1 space-y-4 overflow-auto p-4">
        <p className="max-w-3xl text-[13px] text-fg-muted">
          Plugin menambah endpoint di <span className="font-mono">/api/plugins/&lt;nama&gt;/…</span>, hook, dan pengaturan tanpa mengubah inti KancilBase. Plugin yang gagal dimuat tidak
          menghentikan plugin lain atau server. Kredensial hanya dari variabel lingkungan dan tidak pernah ditampilkan; di sini hanya status sudah atau belum terisi.
        </p>

        {pluginsQ.loading && !pluginsQ.data ? (
          <p className="flex items-center gap-2 text-xs text-fg-muted" role="status">
            <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
            Memuat plugin…
          </p>
        ) : pluginsQ.error && !pluginsQ.data ? (
          <div className="flex flex-wrap items-center gap-3 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="alert">
            <AlertTriangle className="size-3.5 shrink-0" aria-hidden="true" />
            <span className="flex-1">Daftar plugin tidak bisa dimuat: {pluginsQ.error.message}</span>
            <Button size="sm" onClick={pluginsQ.reload}>
              <RefreshCw aria-hidden="true" />
              Coba lagi
            </Button>
          </div>
        ) : plugins.length === 0 ? (
          <section className="rounded-lg border border-dashed border-border bg-surface px-6 py-10 text-center" aria-labelledby="plugins-empty-title">
            <Puzzle className="mx-auto size-8 text-fg-muted" aria-hidden="true" />
            <h2 id="plugins-empty-title" className="mt-3 text-sm font-semibold">
              Belum ada plugin terpasang
            </h2>
            <p className="mx-auto mt-1 max-w-md text-xs text-fg-muted">
              Plugin resmi Indonesia (Midtrans, Xendit, OTP WhatsApp) akan muncul di sini setelah ditambahkan ke konfigurasi server.
            </p>
          </section>
        ) : (
          <>
            <section aria-labelledby="logic-summary-title" className="space-y-2">
              <h2 id="logic-summary-title" className="text-sm font-semibold">
                Logika yang berjalan
              </h2>
              <div className="grid gap-3 md:grid-cols-3">
                {LOGIC_CARDS.map((c) => (
                  <LogicCard
                    key={c.id}
                    label={c.label}
                    icon={c.icon}
                    href={c.href}
                    idleHint={c.idleHint}
                    count={logic[c.id]}
                    extra={c.id === "jobs" && logic.jobs.next ? `berikutnya ${logic.jobs.next.name}, ${relativeIn(logic.jobs.next.at, now)}` : undefined}
                  />
                ))}
              </div>
              {logic.brokenFiles.length > 0 && (
                <p className="flex gap-2 text-xs text-danger" role="status">
                  <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
                  <span>
                    {logic.brokenFiles.length} file hooks gagal dimuat dan tidak ikut terhitung:{" "}
                    <a href="#/hooks" className="font-mono underline-offset-2 hover:underline">
                      {logic.brokenFiles.join(", ")}
                    </a>
                  </span>
                </p>
              )}
            </section>

            <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
              <SummaryCard label="Terpasang" value={plugins.length} tone="text-fg" icon={Puzzle} />
              <SummaryCard label="Aktif" value={active.length} tone="text-primary" icon={CheckCircle2} />
              <SummaryCard label="Nonaktif" value={disabled.length} tone="text-fg" icon={CircleSlash} />
              <SummaryCard label="Perlu perhatian" value={attention.length} tone={attention.length ? "text-danger" : "text-fg"} icon={AlertTriangle} />
            </div>

            {attention.length > 0 && (
              <div className="flex gap-2 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="alert">
                <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
                <div className="space-y-1">
                  <p className="font-semibold">{attention.length} plugin butuh perhatian. Plugin lain tetap berjalan.</p>
                  {attention.map((p) => (
                    <button key={p.name} type="button" onClick={() => setSelectedName(p.name)} className="block text-left underline-offset-2 hover:underline">
                      <span className="font-mono">{p.name}</span> — {!p.loaded ? "kode tidak ada di server" : `${missingSettings(p).length} pengaturan wajib belum terisi`}
                    </button>
                  ))}
                </div>
              </div>
            )}

            <div className="grid gap-4 lg:grid-cols-[20rem_1fr]">
              <section aria-labelledby="plugin-list-title" className="self-start rounded-lg border border-border bg-surface">
                <div className="space-y-2 border-b border-border px-3 py-2.5">
                  <div className="flex items-center gap-2">
                    <h2 id="plugin-list-title" className="text-sm font-semibold">
                      Daftar plugin
                    </h2>
                    <span className="font-mono text-xs text-fg-muted">{visible.length}</span>
                  </div>
                  <div className="flex flex-wrap gap-1" role="group" aria-label="Saring status plugin">
                    {FILTERS.map((f) => (
                      <button
                        key={f.id}
                        type="button"
                        aria-pressed={filter === f.id}
                        onClick={() => setFilter(f.id)}
                        className={cn("rounded-md px-2 py-1 text-xs", filter === f.id ? "bg-sidebar text-white" : "text-fg-muted hover:bg-surface-muted hover:text-fg")}
                      >
                        {f.label}
                      </button>
                    ))}
                  </div>
                  <div className="relative">
                    <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
                    <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Cari nama atau deskripsi…" className="pl-8" aria-label="Cari plugin" />
                  </div>
                </div>
                {visible.length === 0 ? (
                  <p className="px-3 py-6 text-center text-xs text-fg-muted">Tidak ada plugin yang cocok.</p>
                ) : (
                  <ul className="divide-y divide-border" role="listbox" aria-label="Daftar plugin">
                    {visible.map((p) => {
                      const isActive = p.name === selected?.name;
                      return (
                        <li key={p.name} role="option" aria-selected={isActive} className={cn("flex items-start gap-2 hover:bg-surface-muted", isActive && "bg-primary-soft/50 shadow-[inset_3px_0_0_var(--color-primary)]")}>
                          <button type="button" onClick={() => setSelectedName(p.name)} className="min-w-0 flex-1 px-3 py-2.5 text-left">
                            <span className="flex items-center gap-2">
                              <span className="min-w-0 flex-1 truncate text-[13px] font-medium">{p.title}</span>
                              <span className="font-mono text-[11px] text-fg-muted">v{p.version}</span>
                            </span>
                            <span className="mt-1 flex flex-wrap items-center gap-1.5">
                              <StatusBadge plugin={p} />
                              {p.official && (
                                <Badge tone="info">
                                  <ShieldCheck className="size-3" aria-hidden="true" />
                                  Resmi
                                </Badge>
                              )}
                            </span>
                            {failed[p.name] && <span className="mt-1 block text-xs text-danger">{failed[p.name]}</span>}
                          </button>
                          <Switch
                            checked={p.enabled}
                            busy={busy.has(p.name)}
                            onCheckedChange={() => toggle(p)}
                            aria-label={`${p.enabled ? "Nonaktifkan" : "Aktifkan"} plugin ${p.title}`}
                            className="mt-3 mr-3"
                          />
                        </li>
                      );
                    })}
                  </ul>
                )}
              </section>

              {selected && <PluginDetail plugin={selected} busy={busy.has(selected.name)} failure={failed[selected.name]} onToggle={() => toggle(selected)} onConfigure={() => setConfiguring(selected.name)} />}
            </div>
          </>
        )}
      </div>
      )}

      <PluginConfigSheet
        plugin={plugins.find((p) => p.name === configuring) ?? null}
        onClose={() => setConfiguring(null)}
        onSave={async (name, patch) => {
          const res = await savePluginConfig(name, patch);
          replacePlugin(res.plugin);
          onNotice(res.changed.length > 0 ? `Konfigurasi plugin ${name} disimpan (${res.changed.join(", ")}).` : `Konfigurasi plugin ${name} tidak berubah.`);
        }}
      />
      <DisableDialog
        plugin={confirming}
        onClose={() => setConfirming(null)}
        onConfirm={(p) => {
          setConfirming(null);
          void apply(p, false);
        }}
      />
    </main>
  );
}

interface Contribution {
  kind: PluginContributionKind;
  label: string;
  description?: string;
}

/** Endpoint, hook, dan job yang didaftarkan plugin, dari respons server. */
function contributions(p: Plugin): Contribution[] {
  return [
    ...p.routes.map((r): Contribution => ({ kind: "route", label: `${r.method} ${r.path}`, description: r.auth === "public" ? "Publik" : r.auth ? `Auth: ${r.auth}` : undefined })),
    ...p.hooks.map((h): Contribution => ({ kind: "hook", label: `${h.event}(${JSON.stringify(h.collection)})`, description: `Urutan ${h.order}` })),
    ...p.jobs.map((j): Contribution => ({ kind: "job", label: j.fullName, description: `Jadwal ${j.schedule}` })),
  ];
}

function PluginDetail({ plugin: p, busy, failure, onToggle, onConfigure }: { plugin: Plugin; busy: boolean; failure?: string; onToggle: () => void; onConfigure: () => void }) {
  const missing = missingSettings(p);
  return (
    <section aria-labelledby="plugin-detail-title" className="min-w-0 space-y-4">
      <div className="rounded-lg border border-border bg-surface p-4">
        <div className="flex flex-wrap items-center gap-2">
          <h2 id="plugin-detail-title" className="text-base font-semibold">
            {p.title}
          </h2>
          <span className="font-mono text-xs text-fg-muted">
            {p.name} · v{p.version}
          </span>
          <StatusBadge plugin={p} />
          <Badge tone={p.official ? "info" : "neutral"}>{p.official ? "Resmi" : "Komunitas"}</Badge>
          <Button size="sm" variant={p.enabled ? "outline" : "primary"} className="ml-auto" onClick={onToggle} disabled={busy}>
            <Power aria-hidden="true" />
            {p.enabled ? "Nonaktifkan" : "Aktifkan"}
          </Button>
        </div>
        <p className="mt-2 text-[13px] text-fg-muted">{p.description}</p>
        <p className="mt-1 text-xs text-fg-muted">
          Oleh {p.author || "—"}
          {p.installedAt ? ` · terpasang ${fmt.format(new Date(p.installedAt))} UTC` : " · belum terpasang di database"}
        </p>

        {failure && (
          <p className="mt-3 rounded-md border border-danger/30 bg-danger-soft px-3 py-2 text-xs text-danger" role="alert">
            {failure}
          </p>
        )}
        {!p.loaded && (
          <p className="mt-3 rounded-md border border-danger/30 bg-danger-soft px-3 py-2 text-xs text-danger" role="alert">
            Kode plugin ini tidak ada di binary server, jadi tidak berjalan dan tidak bisa diaktifkan atau dikonfigurasi. {p.enabled ? "Nonaktifkan agar tidak muncul sebagai aktif, atau pasang kembali pluginnya." : "Pasang kembali pluginnya di server untuk memakainya."}
          </p>
        )}
        {pendingReload(p) && (
          <p className="mt-3 rounded-md border border-accent/30 bg-accent-soft px-3 py-2 text-xs text-accent" role="status">
            Status tersimpan {p.enabled ? "aktif" : "nonaktif"}, tetapi instance ini masih {p.active ? "menjalankannya" : "menahannya"}. Perubahan dari instance lain dimuat otomatis dalam beberapa detik; muat ulang halaman untuk melihat keadaan terbaru.
          </p>
        )}
        {p.enabled && p.loaded && missing.length > 0 && (
          <p className="mt-3 rounded-md border border-accent/30 bg-accent-soft px-3 py-2 text-xs text-accent" role="status">
            Aktif, tetapi {missing.length} pengaturan wajib belum terisi (<span className="font-mono">{missing.map((s) => s.key).join(", ")}</span>). Endpoint plugin menjawab error sampai
            semuanya terisi.
          </p>
        )}
        {!p.enabled && <p className="mt-3 text-xs text-fg-muted">Nonaktif: endpoint, hook, dan job plugin ini tidak berjalan. Konfigurasinya tetap tersimpan.</p>}
      </div>

      <div className="rounded-lg border border-border bg-surface">
        <div className="flex items-center gap-2 border-b border-border px-4 py-2.5">
          <h3 className="text-[13px] font-semibold">Kontribusi</h3>
          <span className="text-xs text-fg-muted">
            {countContributions(p, "route")} endpoint · {countContributions(p, "hook")} hook · {countContributions(p, "job")} job
          </span>
        </div>
        {p.routes.length + p.hooks.length + p.jobs.length === 0 ? (
          <p className="px-4 py-5 text-xs text-fg-muted">Plugin ini belum mendaftarkan apa pun.</p>
        ) : (
          <ul className="divide-y divide-border">
            {contributions(p).map((c) => {
              const m = KIND_META[c.kind];
              return (
                <li key={`${c.kind}-${c.label}`} className={cn("flex flex-wrap items-start gap-x-3 gap-y-1 px-4 py-2.5", !p.enabled && "opacity-60")}>
                  <Badge tone={c.kind === "route" ? "primary" : c.kind === "hook" ? "info" : "neutral"}>
                    <m.icon className="size-3" aria-hidden="true" />
                    {m.label}
                  </Badge>
                  <span className="min-w-0 flex-1">
                    <span className="block font-mono text-xs break-all">{c.label}</span>
                    {c.description && <span className="block text-xs text-fg-muted">{c.description}</span>}
                  </span>
                </li>
              );
            })}
          </ul>
        )}
      </div>

      <div className="rounded-lg border border-border bg-surface">
        <div className="flex items-center gap-2 border-b border-border px-4 py-2.5">
          <h3 className="text-[13px] font-semibold">Pengaturan</h3>
          <span className="font-mono text-xs text-fg-muted">{p.settings.length}</span>
          {p.settings.length > 0 && (
            <Button size="sm" className="ml-auto" onClick={onConfigure}>
              <Settings2 aria-hidden="true" />
              Atur
            </Button>
          )}
        </div>
        {p.settings.length === 0 ? (
          <p className="px-4 py-5 text-xs text-fg-muted">Plugin ini tidak punya pengaturan.</p>
        ) : (
          <ul className="divide-y divide-border">
            {p.settings.map((s) => (
              <li key={s.key} className="flex flex-wrap items-center gap-2 px-4 py-2.5">
                <span className="min-w-0 flex-1">
                  <span className="block text-[13px]">{s.label}</span>
                  <span className="block font-mono text-xs text-fg-muted">{s.key}</span>
                </span>
                {!s.secret && s.setInDb && s.value !== undefined && (
                  <span className="max-w-40 truncate font-mono text-xs" title={String(s.value)}>
                    {s.type === "boolean" ? (s.value === true ? "nyala" : "mati") : String(s.value)}
                  </span>
                )}
                {s.secret && (
                  <Badge tone="neutral">
                    <KeyRound className="size-3" aria-hidden="true" />
                    Rahasia
                  </Badge>
                )}
                {s.required && <span className="text-xs text-fg-muted">wajib</span>}
                <Badge tone={settingFilled(s) ? "primary" : s.required ? "danger" : "neutral"}>{s.setInEnv ? "Terisi dari env" : s.setInDb ? "Terisi" : "Belum diisi"}</Badge>
              </li>
            ))}
          </ul>
        )}
        <p className="border-t border-border px-4 py-2.5 text-xs text-fg-muted">Nilai rahasia tidak pernah ditampilkan. Isi lewat variabel lingkungan; pengaturan lain bisa diubah lewat tombol Atur.</p>
      </div>
    </section>
  );
}

function DisableDialog({ plugin, onClose, onConfirm }: { plugin: Plugin | null; onClose: () => void; onConfirm: (p: Plugin) => void }) {
  return (
    <Dialog open={!!plugin} onClose={onClose} labelledBy="disable-plugin-title" className="max-w-lg">
      {plugin && <DisableForm plugin={plugin} onCancel={onClose} onConfirm={onConfirm} />}
    </Dialog>
  );
}

function DisableForm({ plugin, onCancel, onConfirm }: { plugin: Plugin; onCancel: () => void; onConfirm: (p: Plugin) => void }) {
  const { routes, hooks, jobs } = disableImpact(plugin);
  const groups = [
    { title: "Endpoint yang berhenti", items: routes },
    { title: "Hook yang berhenti", items: hooks },
    { title: "Job yang berhenti", items: jobs },
  ];
  return (
    <>
      <DialogHeader id="disable-plugin-title" title={<>Nonaktifkan plugin {plugin.title}?</>} description="Konfigurasinya tetap tersimpan dan bisa diaktifkan lagi." onClose={onCancel} />
      <DialogBody>
        <div className="flex gap-2.5 rounded-md border border-accent/30 bg-accent-soft px-3 py-2.5 text-xs text-accent">
          <AlertTriangle className="mt-px size-4 shrink-0" aria-hidden="true" />
          <p>Aplikasi yang masih memanggil endpoint plugin ini akan menerima error 404 sampai plugin diaktifkan kembali. Perubahan ini berlaku di instance yang menerimanya; instance lain menyusul otomatis.</p>
        </div>
        {groups.map(
          (g) =>
            g.items.length > 0 && (
              <div key={g.title} className="space-y-1.5">
                <p className="text-[13px] font-medium">
                  {g.title} ({g.items.length})
                </p>
                <ul className="space-y-1">
                  {g.items.map((label) => (
                    <li key={label} className="font-mono text-xs break-all">
                      {label}
                    </li>
                  ))}
                </ul>
              </div>
            ),
        )}
      </DialogBody>
      <DialogFooter>
        <Button onClick={onCancel}>Batal</Button>
        <Button variant="danger" onClick={() => onConfirm(plugin)}>
          Nonaktifkan
        </Button>
      </DialogFooter>
    </>
  );
}
