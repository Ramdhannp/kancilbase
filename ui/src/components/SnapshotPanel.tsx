import { Fragment, useState } from "react";
import { Camera, CheckCircle2, Download, FolderInput, Loader2, Minus, Plus, RefreshCw, ShieldCheck, Table2, Terminal } from "lucide-react";
import { CopyButton } from "@/components/CopyButton";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { downloadMigration, exportMigration, type MetaChange, type MetaState } from "@/lib/migrationsApi";
import { ApiError } from "@/lib/http";
import { useQuery } from "@/lib/useApi";
import type { SchemaSettings } from "@/lib/schemaMode";

const OPS = ["list", "view", "create", "update", "delete"] as const;
const names = (s?: MetaState) => new Set((s?.fields ?? []).map((f) => f.name));

/** Satu perubahan metadata dari server dipecah jadi baris yang mudah dibaca: rule, field, atau collection. */
function describe(c: MetaChange): { key: string; node: React.ReactNode }[] {
  const rows: { key: string; node: React.ReactNode }[] = [];
  const base = `${c.collection}:${c.op}`;
  if (c.op === "create" || c.op === "delete") {
    rows.push({
      key: base,
      node: (
        <li className="flex items-center gap-1.5 px-4 py-2.5 text-xs">
          <Table2 className="size-3.5 text-fg-muted" aria-hidden="true" />
          <span className="font-mono font-semibold">{c.collection}</span>
          <span className="text-fg-muted">{c.op === "create" ? "collection baru" : "collection dihapus"}</span>
        </li>
      ),
    });
    return rows;
  }
  const b = c.before;
  const a = c.after;
  if (b?.name && a?.name && b.name !== a.name) {
    rows.push({
      key: `${base}:rename`,
      node: (
        <li className="flex items-center gap-1.5 px-4 py-2.5 text-xs">
          <Table2 className="size-3.5 text-fg-muted" aria-hidden="true" />
          <span className="font-mono font-semibold">{c.collection}</span>
          <span className="text-fg-muted">diganti dari {b.name}</span>
        </li>
      ),
    });
  }
  const bf = names(b);
  const af = names(a);
  for (const f of af)
    if (!bf.has(f))
      rows.push({
        key: `${base}:+${f}`,
        node: (
          <li className="flex items-center gap-1.5 px-4 py-2.5 text-xs">
            <Plus className="size-3.5 text-primary" aria-hidden="true" />
            <span className="font-mono font-semibold">{c.collection}.{f}</span>
            <span className="text-fg-muted">field baru</span>
          </li>
        ),
      });
  for (const f of bf)
    if (!af.has(f))
      rows.push({
        key: `${base}:-${f}`,
        node: (
          <li className="flex items-center gap-1.5 px-4 py-2.5 text-xs">
            <Minus className="size-3.5 text-danger" aria-hidden="true" />
            <span className="font-mono font-semibold">{c.collection}.{f}</span>
            <span className="text-fg-muted">field dihapus</span>
          </li>
        ),
      });
  for (const op of OPS) {
    const before = b?.rules?.[op] ?? null;
    const after = a?.rules?.[op] ?? null;
    if (before === after) continue;
    rows.push({
      key: `${base}:rule:${op}`,
      node: (
        <li className="grid gap-1 px-4 py-2.5 sm:grid-cols-[10rem_1fr]">
          <p className="flex items-center gap-1.5 text-xs">
            <ShieldCheck className="size-3.5 text-info" aria-hidden="true" />
            <span className="font-mono font-semibold">
              {c.collection}.{op}
            </span>
          </p>
          <p className="min-w-0 space-y-0.5 font-mono text-xs break-all">
            <span className="block text-danger line-through decoration-danger/40">{before ?? "kosong"}</span>
            <span className="block text-primary">{after ?? "kosong"}</span>
          </p>
        </li>
      ),
    });
  }
  return rows;
}

interface SnapshotPanelProps {
  settings: SchemaSettings;
  /** File snapshot ditulis ke folder migrasi atau dicatat sebagai sudah jalan: segarkan daftar migrasi. */
  onSaved: (file: string) => void;
}

export function SnapshotPanel({ settings, onSaved }: SnapshotPanelProps) {
  // Selisih metadata (collection & rule) terhadap file migrasi, dihitung server (kancil migrate snapshot).
  const snap = useQuery((signal) => exportMigration("preview", signal), []);
  const [busy, setBusy] = useState<"download" | "write" | null>(null);
  const [saved, setSaved] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const data = snap.data;
  const rows = (data?.changes ?? []).flatMap(describe);
  const ruleChanges = rows.filter((r) => r.key.includes(":rule:")).length;
  const touched = [...new Set((data?.changes ?? []).map((c) => c.collection))];
  const sql = data?.content ?? (data?.sql ?? []).join(";\n");

  async function download() {
    setBusy("download");
    setError(null);
    try {
      // mode=download: file dicatat sudah jalan di database ini; isinya diunduh untuk di-commit.
      const r = await downloadMigration();
      const url = URL.createObjectURL(new Blob([r.content], { type: "application/sql" }));
      const a = document.createElement("a");
      a.href = url;
      a.download = r.file.split("/").pop() ?? "snapshot.sql";
      a.click();
      URL.revokeObjectURL(url);
      setSaved(r.file);
      onSaved(r.file);
      snap.reload();
    } catch (e) {
      setError((e instanceof ApiError ? e.message : "Terjadi kesalahan tak terduga."));
    } finally {
      setBusy(null);
    }
  }

  async function write() {
    setBusy("write");
    setError(null);
    try {
      const r = await exportMigration("write");
      setSaved(r.migration ?? r.file ?? "snapshot");
      onSaved(r.migration ?? r.file ?? "");
      snap.reload();
    } catch (e) {
      setError((e instanceof ApiError ? e.message : "Terjadi kesalahan tak terduga."));
    } finally {
      setBusy(null);
    }
  }

  return (
    <div className="max-w-4xl space-y-4">
      <section aria-labelledby="snapshot-title" className="rounded-lg border border-border bg-surface p-4">
        <div className="flex flex-wrap items-center gap-2">
          <Camera className="size-4 text-fg-muted" aria-hidden="true" />
          <h2 id="snapshot-title" className="text-sm font-semibold">
            Snapshot metadata
          </h2>
          {data && (data.empty ? <Badge tone="primary">sinkron</Badge> : <Badge tone="accent">{data.changes.length} perbedaan</Badge>)}
          <Button size="sm" variant="ghost" className="ml-auto" onClick={() => snap.reload()} disabled={snap.loading}>
            {snap.loading ? <Loader2 className="animate-spin" aria-hidden="true" /> : <RefreshCw aria-hidden="true" />}
            Periksa ulang
          </Button>
        </div>
        <p className="mt-1.5 text-xs text-fg-muted">
          Membandingkan isi <span className="font-mono">_collections</span> sekarang dengan keadaan menurut file migrasi terakhir. Perubahan rule di production tercatat di sini sampai
          diekspor menjadi file migrasi dan di-commit.
        </p>
        <p className="mt-2 flex items-center gap-2 rounded-md bg-surface-muted px-3 py-2 font-mono text-xs">
          <Terminal className="size-3.5 shrink-0 text-fg-muted" aria-hidden="true" />
          kancil migrate snapshot --migrations-dir {settings.migrationsDir}
        </p>
      </section>

      {snap.error && (
        <p role="alert" className="rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger">
          Snapshot tidak bisa dihitung: {snap.error.message}
        </p>
      )}
      {snap.loading && !data && <p className="text-xs text-fg-muted">Menghitung selisih…</p>}

      {data && data.empty ? (
        <p className="flex items-center gap-2 rounded-lg border border-primary/30 bg-primary-soft px-4 py-6 text-[13px] text-primary">
          <CheckCircle2 className="size-4 shrink-0" aria-hidden="true" />
          Metadata sama dengan file migrasi terakhir. Tidak ada yang perlu diekspor.
        </p>
      ) : data ? (
        <>
          <section aria-labelledby="snapshot-diff" className="rounded-lg border border-border bg-surface">
            <div className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-2.5">
              <h3 id="snapshot-diff" className="text-[13px] font-semibold">
                Perbedaan
              </h3>
              <span className="text-xs text-fg-muted">
                {ruleChanges} rule · {rows.length - ruleChanges} skema · {touched.length} collection
              </span>
            </div>
            <ul className="divide-y divide-border">
              {rows.map((r) => (
                <Fragment key={r.key}>{r.node}</Fragment>
              ))}
            </ul>
          </section>

          {data.warnings?.map((w) => (
            <p key={w} className="rounded-md bg-accent-soft px-3 py-2 text-xs text-accent">
              {w}
            </p>
          ))}

          <section aria-labelledby="snapshot-file" className="overflow-hidden rounded-lg bg-sidebar">
            <div className="flex flex-wrap items-center gap-2 border-b border-sidebar-muted px-3 py-1.5">
              <h3 id="snapshot-file" className="font-mono text-xs text-sidebar-text">
                {settings.migrationsDir}/{(data.file ?? "snapshot.sql").split("/").pop()}
              </h3>
              <CopyButton text={sql} className="ml-auto" />
            </div>
            <pre className="max-h-80 overflow-auto px-3 py-2.5 font-mono text-xs leading-relaxed text-sidebar-text">
              <code>{sql}</code>
            </pre>
          </section>

          <div className="flex flex-wrap items-center gap-2">
            <Button onClick={download} disabled={busy !== null}>
              {busy === "download" ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Download aria-hidden="true" />}
              Unduh .sql
            </Button>
            <Button
              variant="primary"
              disabled={settings.env !== "dev" || busy !== null}
              title={settings.env !== "dev" ? "Di production, unduh file lalu commit ke repositori" : undefined}
              onClick={write}
            >
              {busy === "write" ? <Loader2 className="animate-spin" aria-hidden="true" /> : <FolderInput aria-hidden="true" />}
              Simpan ke {settings.migrationsDir}
            </Button>
            <p className="text-xs text-fg-muted">
              {settings.env === "dev" ? "File baru langsung tercatat sebagai sudah jalan karena perubahan sudah ada di database." : "Production: unduh, commit, lalu deploy bersama folder migrasi."}
            </p>
          </div>
        </>
      ) : null}

      {error && (
        <p role="alert" className="rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger">
          {error}
        </p>
      )}
      {saved && (
        <p className="flex items-center gap-2 rounded-md border border-primary/30 bg-primary-soft px-3 py-2.5 text-xs text-primary" role="status">
          <CheckCircle2 className="size-3.5 shrink-0" aria-hidden="true" />
          <span>
            <span className="font-mono">{saved}</span> disimpan. Commit file ini supaya instance lain ikut sinkron.{" "}
            <a href="#/migrations/audit" className="font-medium underline underline-offset-2">
              Lihat di log audit
            </a>
          </span>
        </p>
      )}
    </div>
  );
}
