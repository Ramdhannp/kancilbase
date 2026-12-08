import { useMemo, useState } from "react";
import { Camera, CheckCircle2, Download, FolderInput, Minus, Plus, ShieldCheck, Table2, Terminal } from "lucide-react";
import type { Collection } from "@/data/types";
import { CopyButton } from "@/components/CopyButton";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { buildSnapshot, type SnapshotChange } from "@/lib/snapshot";
import type { SchemaSettings } from "@/lib/schemaMode";

function ChangeRow({ c }: { c: SnapshotChange }) {
  switch (c.kind) {
    case "rule":
      return (
        <li className="grid gap-1 px-4 py-2.5 sm:grid-cols-[10rem_1fr]">
          <p className="flex items-center gap-1.5 text-xs">
            <ShieldCheck className="size-3.5 text-info" aria-hidden="true" />
            <span className="font-mono font-semibold">
              {c.collection}.{c.op}
            </span>
          </p>
          <p className="min-w-0 space-y-0.5 font-mono text-xs break-all">
            <span className="block text-danger line-through decoration-danger/40">{c.before ?? "kosong"}</span>
            <span className="block text-primary">{c.after ?? "kosong"}</span>
          </p>
        </li>
      );
    case "add_field":
    case "drop_field":
      return (
        <li className="flex items-center gap-1.5 px-4 py-2.5 text-xs">
          {c.kind === "add_field" ? <Plus className="size-3.5 text-primary" aria-hidden="true" /> : <Minus className="size-3.5 text-danger" aria-hidden="true" />}
          <span className="font-mono font-semibold">
            {c.collection}.{c.field}
          </span>
          <span className="text-fg-muted">{c.kind === "add_field" ? "field baru" : "field dihapus"}</span>
        </li>
      );
    default:
      return (
        <li className="flex items-center gap-1.5 px-4 py-2.5 text-xs">
          <Table2 className="size-3.5 text-fg-muted" aria-hidden="true" />
          <span className="font-mono font-semibold">{c.collection}</span>
          <span className="text-fg-muted">
            {c.kind === "create_collection" ? "collection baru" : c.kind === "drop_collection" ? "collection dihapus" : `diganti dari ${c.from}`}
          </span>
        </li>
      );
  }
}

interface SnapshotPanelProps {
  baseline: Collection[];
  collections: Collection[];
  settings: SchemaSettings;
  /** Simpan file ke folder migrasi (hanya dev). */
  onSave: (file: string, sql: string, collections: string[]) => void;
}

export function SnapshotPanel({ baseline, collections, settings, onSave }: SnapshotPanelProps) {
  const snapshot = useMemo(() => buildSnapshot(baseline, collections), [baseline, collections]);
  const [saved, setSaved] = useState<string | null>(null);
  const ruleChanges = snapshot.changes.filter((c) => c.kind === "rule").length;
  const schemaChanges = snapshot.changes.length - ruleChanges;
  const touched = [...new Set(snapshot.changes.map((c) => c.collection))];

  function download() {
    const url = URL.createObjectURL(new Blob([snapshot.sql], { type: "application/sql" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = snapshot.file;
    a.click();
    URL.revokeObjectURL(url);
  }

  return (
    <div className="max-w-4xl space-y-4">
      <section aria-labelledby="snapshot-title" className="rounded-lg border border-border bg-surface p-4">
        <div className="flex flex-wrap items-center gap-2">
          <Camera className="size-4 text-fg-muted" aria-hidden="true" />
          <h2 id="snapshot-title" className="text-sm font-semibold">
            Snapshot metadata
          </h2>
          {snapshot.changes.length ? <Badge tone="accent">{snapshot.changes.length} perbedaan</Badge> : <Badge tone="primary">sinkron</Badge>}
        </div>
        <p className="mt-1.5 text-xs text-fg-muted">
          Membandingkan isi <span className="font-mono">_collections</span> sekarang dengan keadaan menurut file migrasi terakhir. Perubahan rule di production tercatat di sini
          sampai diekspor menjadi file migrasi dan di-commit.
        </p>
        <p className="mt-2 flex items-center gap-2 rounded-md bg-surface-muted px-3 py-2 font-mono text-xs">
          <Terminal className="size-3.5 shrink-0 text-fg-muted" aria-hidden="true" />
          kancil migrate snapshot --migrations-dir {settings.migrationsDir}
        </p>
      </section>

      {snapshot.changes.length === 0 ? (
        <p className="flex items-center gap-2 rounded-lg border border-primary/30 bg-primary-soft px-4 py-6 text-[13px] text-primary">
          <CheckCircle2 className="size-4 shrink-0" aria-hidden="true" />
          Metadata sama dengan file migrasi terakhir. Tidak ada yang perlu diekspor.
        </p>
      ) : (
        <>
          <section aria-labelledby="snapshot-diff" className="rounded-lg border border-border bg-surface">
            <div className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-2.5">
              <h3 id="snapshot-diff" className="text-[13px] font-semibold">
                Perbedaan
              </h3>
              <span className="text-xs text-fg-muted">
                {ruleChanges} rule · {schemaChanges} skema · {touched.length} collection
              </span>
            </div>
            <ul className="divide-y divide-border">
              {snapshot.changes.map((c, i) => (
                <ChangeRow key={i} c={c} />
              ))}
            </ul>
          </section>

          <section aria-labelledby="snapshot-file" className="overflow-hidden rounded-lg bg-sidebar">
            <div className="flex flex-wrap items-center gap-2 border-b border-sidebar-muted px-3 py-1.5">
              <h3 id="snapshot-file" className="font-mono text-xs text-sidebar-text">
                {settings.migrationsDir}/{snapshot.file}
              </h3>
              <CopyButton text={snapshot.sql} className="ml-auto" />
            </div>
            <pre className="max-h-80 overflow-auto px-3 py-2.5 font-mono text-xs leading-relaxed text-sidebar-text">
              <code>{snapshot.sql}</code>
            </pre>
          </section>

          <div className="flex flex-wrap items-center gap-2">
            <Button onClick={download}>
              <Download aria-hidden="true" />
              Unduh .sql
            </Button>
            <Button
              variant="primary"
              disabled={settings.env !== "dev"}
              title={settings.env !== "dev" ? "Di production, unduh file lalu commit ke repositori" : undefined}
              onClick={() => {
                onSave(snapshot.file, snapshot.sql, touched);
                setSaved(snapshot.file);
              }}
            >
              <FolderInput aria-hidden="true" />
              Simpan ke {settings.migrationsDir}
            </Button>
            <p className="text-xs text-fg-muted">
              {settings.env === "dev" ? "File baru langsung tercatat sebagai sudah jalan karena perubahan sudah ada di database." : "Production: unduh, commit, lalu deploy bersama folder migrasi."}
            </p>
          </div>
        </>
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
