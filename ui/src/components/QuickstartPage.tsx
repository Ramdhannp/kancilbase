import { useEffect, useRef, useState } from "react";
import { AlertTriangle, ArrowRight, CheckCircle2, Circle, Container, Loader2, Menu, RefreshCw, Rocket, Server, ServerCrash, Terminal, TriangleAlert } from "lucide-react";
import type { Collection } from "@/data/types";
import type { Migration } from "@/data/migrations";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { fetchInstanceStatus, type StatusResult } from "@/lib/instanceStatus";
import { CopyButton } from "@/components/CopyButton";
import { CLI_COMMANDS, COMMON_STEPS, COMPOSE_FILE, ENV_VARS, PATHS, PRODUCTION_STEPS, type QuickstartPath, type QuickstartStep } from "@/data/quickstart";
import { cn } from "@/lib/utils";

function CommandBlock({ command, multiline = false }: { command: string; multiline?: boolean }) {
  return (
    <div className="flex items-start gap-2 rounded-md bg-sidebar px-3 py-2">
      <pre className={cn("min-w-0 flex-1 font-mono text-xs text-sidebar-text", multiline ? "overflow-x-auto whitespace-pre" : "break-all whitespace-pre-wrap")}>{command}</pre>
      <CopyButton text={command} className="shrink-0" />
    </div>
  );
}

function StepList({ steps, start = 1 }: { steps: QuickstartStep[]; start?: number }) {
  return (
    <ol className="space-y-4">
      {steps.map((s, i) => (
        <li key={s.title} className="flex gap-3">
          <span className="grid size-6 shrink-0 place-items-center rounded-full bg-primary-soft font-mono text-xs font-semibold text-primary" aria-hidden="true">
            {start + i}
          </span>
          <div className="min-w-0 flex-1 space-y-1.5">
            <p className="text-sm font-medium">{s.title}</p>
            <p className="text-[13px] text-fg-muted">{s.body}</p>
            {s.command && <CommandBlock command={s.command} />}
            {s.link && (
              <a href={s.link.href} className="inline-flex items-center gap-1 text-xs font-medium text-primary hover:underline">
                {s.link.label}
                <ArrowRight className="size-3" aria-hidden="true" />
              </a>
            )}
          </div>
        </li>
      ))}
    </ol>
  );
}

function Section({ title, icon: Icon, children, id }: { title: string; icon: typeof Rocket; children: React.ReactNode; id: string }) {
  return (
    <section aria-labelledby={id} className="space-y-4 rounded-lg border border-border bg-surface p-5">
      <h2 id={id} className="flex items-center gap-2 text-base font-semibold">
        <Icon className="size-4 text-primary" aria-hidden="true" />
        {title}
      </h2>
      {children}
    </section>
  );
}

function StatusSection({ collections, migrations }: { collections: Collection[]; migrations: Migration[] }) {
  const [result, setResult] = useState<StatusResult | "loading">("loading");
  const [attempt, setAttempt] = useState(0);
  const latest = useRef({ collections, migrations });
  latest.current = { collections, migrations };

  useEffect(() => {
    let alive = true;
    setResult("loading");
    fetchInstanceStatus(latest.current)
      .catch((): StatusResult => ({ ok: false, message: "Server tidak terjangkau.", detail: "Status instance tidak bisa dimuat. Periksa koneksimu, lalu coba lagi." }))
      .then((r) => alive && setResult(r));
    return () => {
      alive = false;
    };
  }, [attempt]);

  const checks = result !== "loading" && result.ok ? result.status.checks : [];
  const done = checks.filter((c) => c.state === "ok").length;
  const next = checks.find((c) => c.state === "todo")?.id;

  return (
    <section aria-labelledby="qs-status" className="space-y-4 rounded-lg border border-border bg-surface p-5">
      <div className="flex flex-wrap items-center gap-2">
        <h2 id="qs-status" className="flex items-center gap-2 text-base font-semibold">
          <CheckCircle2 className="size-4 text-primary" aria-hidden="true" />
          Status instance
        </h2>
        {checks.length > 0 && (
          <span className="font-mono text-xs text-fg-muted" role="status">
            {done}/{checks.length} langkah selesai
          </span>
        )}
        <Button size="sm" className="ml-auto" onClick={() => setAttempt((n) => n + 1)} disabled={result === "loading"}>
          {result === "loading" ? <Loader2 className="animate-spin" aria-hidden="true" /> : <RefreshCw aria-hidden="true" />}
          Periksa ulang
        </Button>
      </div>

      {result === "loading" ? (
        <div role="status" aria-busy="true" aria-label="Memeriksa status instance" className="space-y-2">
          {[0, 1, 2, 3, 4, 5].map((i) => (
            <div key={i} className="h-10 animate-pulse rounded-md bg-surface-muted" />
          ))}
        </div>
      ) : !result.ok ? (
        <div role="alert" className="flex gap-3 rounded-md border border-danger/30 bg-danger-soft px-3 py-3 text-xs text-danger">
          <ServerCrash className="mt-px size-4 shrink-0" aria-hidden="true" />
          <div className="space-y-1">
            <p className="font-semibold">{result.message}</p>
            <p>{result.detail}</p>
            <p className="text-fg-muted">Langkah-langkah di bawah tetap bisa diikuti.</p>
          </div>
        </div>
      ) : (
        <>
          <div className="h-1.5 overflow-hidden rounded-full bg-surface-muted" role="progressbar" aria-label="Kemajuan" aria-valuemin={0} aria-valuemax={checks.length} aria-valuenow={done}>
            <div className="h-full rounded-full bg-primary transition-[width]" style={{ width: `${(done / checks.length) * 100}%` }} />
          </div>
          <ul className="divide-y divide-border">
            {checks.map((c) => (
              <li key={c.id} className="flex items-start gap-3 py-2.5" data-state={c.state}>
                {c.state === "ok" ? (
                  <CheckCircle2 className="mt-0.5 size-4 shrink-0 text-primary" aria-label="Selesai" />
                ) : c.state === "problem" ? (
                  <AlertTriangle className="mt-0.5 size-4 shrink-0 text-danger" aria-label="Bermasalah" />
                ) : (
                  <Circle className="mt-0.5 size-4 shrink-0 text-fg-muted" aria-label="Belum" />
                )}
                <div className="min-w-0 flex-1">
                  <p className="flex flex-wrap items-center gap-2 text-[13px] font-medium">
                    {c.label}
                    {c.state === "problem" && <Badge tone="danger">Perlu dicek</Badge>}
                    {c.id === next && c.state === "todo" && <Badge tone="primary">Berikutnya</Badge>}
                  </p>
                  <p className={cn("text-xs", c.state === "problem" ? "text-danger" : "text-fg-muted")}>{c.detail}</p>
                </div>
                {c.action && (
                  <a href={c.action.href} className="inline-flex shrink-0 items-center gap-1 text-xs font-medium text-primary hover:underline">
                    {c.action.label}
                    <ArrowRight className="size-3" aria-hidden="true" />
                  </a>
                )}
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
  );
}

export function QuickstartPage({ onOpenMenu, collections, migrations }: { onOpenMenu: () => void; collections: Collection[]; migrations: Migration[] }) {
  const [path, setPath] = useState<QuickstartPath>("docker");
  const current = PATHS[path];

  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <header className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-4 py-3">
        <button type="button" onClick={onOpenMenu} className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg lg:hidden" aria-label="Buka menu">
          <Menu className="size-5" />
        </button>
        <div className="min-w-0 flex-1">
          <h1 className="text-xl font-semibold">Mulai cepat</h1>
          <p className="text-xs text-fg-muted">Dari nol sampai CRUD pertama dalam kurang dari 5 menit, lalu ke production.</p>
        </div>
      </header>

      <div className="flex-1 overflow-y-auto">
        <div className="mx-auto max-w-3xl space-y-5 px-4 py-6">
          <StatusSection collections={collections} migrations={migrations} />
          <Section title="Jalankan KancilBase" icon={Rocket} id="qs-run">
            <div role="tablist" aria-label="Pilih jalur" className="inline-flex rounded-md border border-border bg-surface-muted p-0.5">
              {(Object.keys(PATHS) as QuickstartPath[]).map((p) => (
                <button
                  key={p}
                  type="button"
                  role="tab"
                  aria-selected={path === p}
                  aria-controls="qs-path-panel"
                  onClick={() => setPath(p)}
                  className={cn(
                    "inline-flex items-center gap-1.5 rounded px-3 py-1.5 text-xs font-medium",
                    path === p ? "bg-surface text-fg shadow-sm" : "text-fg-muted hover:text-fg",
                  )}
                >
                  {p === "docker" ? <Container className="size-3.5" aria-hidden="true" /> : <Terminal className="size-3.5" aria-hidden="true" />}
                  {PATHS[p].label}
                </button>
              ))}
            </div>
            <div id="qs-path-panel" role="tabpanel" className="space-y-4">
              <p className="text-[13px] text-fg-muted">{current.tagline}</p>
              <StepList steps={current.steps} />
              <StepList steps={COMMON_STEPS} start={current.steps.length + 1} />
              {path === "dev" && (
                <p className="rounded-md bg-surface-muted px-3 py-2 text-xs text-fg-muted">Tidak ingin mengunduh apa pun? Pakai jalur A (docker compose up).</p>
              )}
            </div>
          </Section>

          {path === "docker" && (
            <Section title="docker-compose.yml contoh" icon={Container} id="qs-compose">
              <p className="text-[13px] text-fg-muted">
                Folder <code className="font-mono">migrations/</code> dan <code className="font-mono">kb_hooks/</code> di-mount supaya file migrasi yang dibuat admin UI langsung muncul di repo.
              </p>
              <CommandBlock command={COMPOSE_FILE} multiline />
              <p className="flex items-start gap-1.5 text-xs text-accent">
                <TriangleAlert className="mt-px size-3.5 shrink-0" aria-hidden="true" />
                Ganti password contoh sebelum dipakai di mana pun selain laptop sendiri.
              </p>
            </Section>
          )}

          <Section title="Ke production" icon={Server} id="qs-prod">
            <div className="overflow-x-auto">
              <table className="w-full text-left text-xs">
                <thead className="text-fg-muted">
                  <tr className="border-b border-border">
                    <th className="py-1.5 pr-3 font-medium">Variabel / flag</th>
                    <th className="py-1.5 pr-3 font-medium">Contoh</th>
                    <th className="py-1.5 font-medium">Kegunaan</th>
                  </tr>
                </thead>
                <tbody>
                  {ENV_VARS.map((v) => (
                    <tr key={v.name} className="border-b border-border last:border-0 align-top">
                      <td className="py-2 pr-3 font-mono font-medium">{v.name}</td>
                      <td className="py-2 pr-3 font-mono text-fg-muted">{v.example}</td>
                      <td className="py-2 text-fg-muted">{v.description}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <StepList steps={PRODUCTION_STEPS} />
          </Section>

          <Section title="Perintah CLI" icon={Terminal} id="qs-cli">
            <dl className="divide-y divide-border text-xs">
              {CLI_COMMANDS.map((c) => (
                <div key={c.command} className="flex flex-col gap-0.5 py-2 sm:flex-row sm:gap-4">
                  <dt className="w-48 shrink-0 font-mono font-medium">{c.command}</dt>
                  <dd className="text-fg-muted">{c.description}</dd>
                </div>
              ))}
            </dl>
            <p className="text-xs text-fg-muted">
              Semua perintah punya <code className="font-mono">--help</code>.
            </p>
          </Section>
        </div>
      </div>
    </main>
  );
}
