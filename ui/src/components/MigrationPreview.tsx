import { useState } from "react";
import { AlertTriangle, CheckCircle2, Play, Columns3, Database, Info, KeyRound, ShieldCheck, Table2, Trash2 } from "lucide-react";
import type { Migration } from "@/data/migrations";
import { CopyButton } from "@/components/CopyButton";
import { Badge } from "@/components/ui/badge";
import { MigrationStatusBadge, STATUS_META } from "@/components/MigrationStatus";
import { Button } from "@/components/ui/button";
import { RiskyChangeDialog, type RiskyChange } from "@/components/RiskyChangeDialog";
import { Dialog, DialogBody, DialogFooter, DialogHeader } from "@/components/ui/dialog";
import { checksumInfo } from "@/lib/migrationChecksum";
import type { Impact, ImpactKind } from "@/lib/migrationImpact";
import { cn } from "@/lib/utils";

const KIND_ICON: Record<ImpactKind, typeof Table2> = {
  create_table: Table2,
  drop_table: Trash2,
  add_column: Columns3,
  drop_column: Trash2,
  alter_column: Columns3,
  index: KeyRound,
  rule: ShieldCheck,
  other: Database,
};

const SEVERITY = {
  safe: "border-border",
  warn: "border-accent/40 bg-accent-soft/40",
  danger: "border-danger/40 bg-danger-soft/40",
};

const fmtRun = new Intl.DateTimeFormat("id-ID", { dateStyle: "long", timeStyle: "short", timeZone: "UTC" });

function HashRow({ label, hash, tone }: { label: string; hash: string | null; tone?: string }) {
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
      <dt className="w-44 shrink-0 text-xs text-fg-muted">{label}</dt>
      <dd className="flex min-w-0 flex-1 items-center gap-1">
        {hash ? (
          <>
            <code className={cn("min-w-0 flex-1 font-mono text-[11px] break-all", tone)}>{hash}</code>
            <CopyButton text={hash} className="shrink-0 text-fg-muted hover:bg-surface-muted hover:text-fg" checkClass="text-primary" />
          </>
        ) : (
          <span className="text-xs text-fg-muted">—</span>
        )}
      </dd>
    </div>
  );
}

/** Riwayat eksekusi + perbandingan checksum untuk satu migrasi. */
function HistoryPanel({ m }: { m: Migration }) {
  const info = checksumInfo(m);
  const bad = info.verdict === "mismatch" || info.verdict === "file-missing";
  return (
    <section aria-labelledby="history-title" className="space-y-3 rounded-md border border-border p-3">
      <h3 id="history-title" className="text-[13px] font-medium">
        Riwayat dan checksum
      </h3>
      <dl className="space-y-1.5">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <dt className="w-44 shrink-0 text-xs text-fg-muted">Dijalankan</dt>
          <dd className="text-xs">
            {m.appliedAt ? (
              <>
                <time dateTime={m.appliedAt}>{fmtRun.format(new Date(m.appliedAt))} UTC</time>
                {m.appliedVia && <> · lewat {m.appliedVia === "cli" ? "CLI (kancil migrate up)" : "admin UI"}</>}
                {m.durationMs != null && <span className="font-mono"> · {m.durationMs} ms</span>}
              </>
            ) : (
              "Belum pernah"
            )}
          </dd>
        </div>
        <HashRow label="Isi file sekarang (sha256)" hash={m.checksum} tone={info.verdict === "mismatch" ? "text-danger" : undefined} />
        <HashRow label="Tercatat di _migrations" hash={m.appliedChecksum} />
      </dl>
      <p className={cn("flex gap-2 rounded-md px-3 py-2 text-xs", info.verdict === "match" ? "bg-primary-soft text-primary" : bad ? "bg-danger-soft text-danger" : "bg-surface-muted text-fg-muted")}>
        {info.verdict === "match" ? <CheckCircle2 className="mt-px size-3.5 shrink-0" aria-hidden="true" /> : <Info className="mt-px size-3.5 shrink-0" aria-hidden="true" />}
        <span>
          <span className="font-semibold">Checksum {info.label.toLowerCase()}.</span> {info.hint}
        </span>
      </p>
    </section>
  );
}

function ImpactRow({ impact }: { impact: Impact }) {
  const Icon = KIND_ICON[impact.kind];
  return (
    <li className={cn("flex gap-3 rounded-md border p-3", SEVERITY[impact.severity])}>
      <Icon className={cn("mt-0.5 size-4 shrink-0", impact.severity === "danger" ? "text-danger" : impact.severity === "warn" ? "text-accent" : "text-fg-muted")} aria-hidden="true" />
      <div className="min-w-0 flex-1">
        <p className="text-[13px] font-medium">{impact.title}</p>
        <p className="text-xs break-words text-fg-muted">{impact.detail}</p>
      </div>
      {impact.rows !== undefined && (
        <p className="shrink-0 text-right text-xs text-fg-muted">
          <span className={cn("block font-mono text-sm font-semibold", impact.severity === "danger" && impact.rows > 0 ? "text-danger" : "text-fg")}>{impact.rows}</span>
          baris
        </p>
      )}
    </li>
  );
}

interface MigrationPreviewProps {
  /** Satu migrasi, atau beberapa (pratinjau migrate up untuk semua yang belum jalan). */
  migrations: Migration[] | null;
  onClose: () => void;
  /** Menjalankan migrasi yang belum jalan di pratinjau ini; tanpa ini tombol tidak tampil. */
  onRun?: (files: string[], opts: { force: boolean }) => void;
  /** Galat dari server saat menjalankan (mis. 409 butuh konfirmasi). */
  runError?: string | null;
  running?: boolean;
}

export function MigrationPreview({ migrations, onClose, onRun, runError, running }: MigrationPreviewProps) {
  const [risky, setRisky] = useState<RiskyChange | null>(null);
  const open = !!migrations && migrations.length > 0;
  const single = migrations?.length === 1 ? migrations[0] : null;
  // Urutan eksekusi = urutan nama file (awalan timestamp).
  const ordered = [...(migrations ?? [])].sort((a, b) => a.file.localeCompare(b.file));
  // Dampak dihitung server (dry-run terhadap data saat ini); file yang sudah jalan tidak punya pratinjau.
  const groups = ordered.map((m) => ({ m, impacts: m.impacts ?? [] }));
  const all = groups.flatMap((g) => g.impacts);
  const danger = all.filter((i) => i.severity === "danger");
  const warn = all.filter((i) => i.severity === "warn");
  const runnable = ordered.filter((m) => m.status === "pending");
  const runImpacts = groups.filter((g) => g.m.status === "pending").flatMap((g) => g.impacts);
  // Konflik metadata dari server: nilai di database berbeda dari yang diharapkan file (butuh --force).
  const conflicts: Impact[] = runnable.flatMap((m) =>
    (m.conflicts ?? []).map((c) => ({ kind: "rule" as const, table: c.collection, column: c.key, title: `${c.collection}.${c.key}`, detail: c.message ?? "Nilai di database berbeda dari yang diharapkan file migrasi.", severity: "warn" as const })),
  );
  const failed = runnable.filter((m) => m.dryRun === "failed");

  function run() {
    const risks = runImpacts.filter((i) => i.severity === "danger");
    if (risks.length === 0 && conflicts.length === 0) {
      onRun?.(runnable.map((m) => m.file), { force: false });
      return;
    }
    setRisky({
      title: "Jalankan migrasi berisiko?",
      description: `${runnable.length} file akan dijalankan berurutan dengan advisory lock, satu transaksi per file.`,
      confirmWord: runnable.length === 1 ? runnable[0].file.replace(/\.sql$/, "") : "migrate up",
      risks,
      ruleConflicts: conflicts,
      actionLabel: "Jalankan migrasi",
    });
  }

  const attention = [...danger, ...warn];

  return (
    <Dialog open={open} onClose={onClose} labelledBy="migration-preview-title" variant="sheet" className="max-w-2xl">
      {open && (
        <>
          <DialogHeader
            id="migration-preview-title"
            title={single ? <span className="font-mono text-base break-all">{single.file}</span> : `Pratinjau migrate up · ${migrations!.length} file`}
            description={single ? single.summary : "Dry-run: urutan dan dampak bila semua migrasi yang belum jalan dieksekusi sekarang."}
            onClose={onClose}
          />
          <DialogBody>
            {single && (
              <div className="flex flex-wrap items-center gap-2 text-xs text-fg-muted">
                <MigrationStatusBadge status={single.status} />
                <span>{STATUS_META[single.status].text}</span>
              </div>
            )}

            {single && <HistoryPanel m={single} />}

            <div className="grid grid-cols-3 gap-2 text-center">
              <div className="rounded-md border border-border p-2">
                <p className="font-mono text-lg font-semibold">{all.length}</p>
                <p className="text-xs text-fg-muted">perubahan</p>
              </div>
              <div className={cn("rounded-md border p-2", warn.length ? "border-accent/40 bg-accent-soft/50" : "border-border")}>
                <p className={cn("font-mono text-lg font-semibold", warn.length > 0 && "text-accent")}>{warn.length}</p>
                <p className="text-xs text-fg-muted">perlu dicek</p>
              </div>
              <div className={cn("rounded-md border p-2", danger.length ? "border-danger/40 bg-danger-soft/50" : "border-border")}>
                <p className={cn("font-mono text-lg font-semibold", danger.length > 0 && "text-danger")}>{danger.length}</p>
                <p className="text-xs text-fg-muted">destruktif</p>
              </div>
            </div>

            {danger.length > 0 ? (
              <p role="alert" className="flex gap-2 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger">
                <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
                <span>
                  <span className="font-semibold">Migrasi ini menghapus data.</span> Struktur bisa dikembalikan dengan migrasi baru, tapi data yang sudah terhapus tidak. Backup
                  dulu sebelum menjalankan di production.
                </span>
              </p>
            ) : (
              all.length > 0 && (
                <p className="flex gap-2 rounded-md border border-primary/30 bg-primary-soft px-3 py-2.5 text-xs text-primary">
                  <CheckCircle2 className="mt-px size-3.5 shrink-0" aria-hidden="true" />
                  Tidak ada data yang hilang.
                </p>
              )
            )}

            {attention.length > 0 && (
              <section aria-labelledby="attention-title" className="space-y-1.5">
                <h3 id="attention-title" className="text-[13px] font-medium">
                  Perlu perhatian <span className="font-mono text-xs font-normal text-fg-muted">{attention.length}</span>
                </h3>
                <ul className="divide-y divide-border rounded-md border border-border text-xs">
                  {attention.map((i, idx) => (
                    <li key={idx} className="flex items-center gap-2 px-3 py-1.5">
                      <Badge tone={i.severity === "danger" ? "danger" : "accent"}>{i.severity === "danger" ? "Hapus data" : "Cek dulu"}</Badge>
                      <span className="min-w-0 flex-1 break-words">{i.kind === "rule" ? `Rule ${i.table}.${i.column}` : i.title}</span>
                      {i.rows !== undefined && <span className="shrink-0 font-mono text-fg-muted">{i.rows} baris</span>}
                    </li>
                  ))}
                </ul>
              </section>
            )}

            {single?.status === "missing" && (
              <p className="flex gap-2 rounded-md border border-accent/30 bg-accent-soft px-3 py-2.5 text-xs text-accent">
                <Info className="mt-px size-3.5 shrink-0" aria-hidden="true" />
                Isi file tidak tersedia karena file tidak ada di folder migrasi; dampaknya tidak bisa dihitung ulang.
              </p>
            )}

            {groups.map(({ m, impacts }, n) => (
              <section key={m.file} aria-label={`Dampak ${m.file}`} className="space-y-2">
                {!single && (
                  <h3 className="flex flex-wrap items-center gap-2 font-mono text-xs font-semibold break-all">
                    <span className="grid size-5 shrink-0 place-items-center rounded-full bg-surface-muted text-[11px] text-fg-muted" aria-label={`Langkah ${n + 1} dari ${groups.length}`}>
                      {n + 1}
                    </span>
                    {m.file}
                    {impacts.some((i) => i.severity === "danger") && <Badge tone="danger">destruktif</Badge>}
                    {!impacts.some((i) => i.severity === "danger") && impacts.some((i) => i.severity === "warn") && <Badge tone="accent">perlu dicek</Badge>}
                  </h3>
                )}
                {impacts.length > 0 ? (
                  <ul className="space-y-2">
                    {impacts.map((i, idx) => (
                      <ImpactRow key={idx} impact={i} />
                    ))}
                  </ul>
                ) : (
                  <p className="text-xs text-fg-muted">{m.status === "applied" ? "Sudah dijalankan; dampaknya tidak dihitung ulang." : m.status === "missing" ? "File tidak ada di folder." : "Tidak ada perubahan yang terbaca."}</p>
                )}
              </section>
            ))}

            {failed.length > 0 && (
              <p role="alert" className="flex gap-2 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger">
                <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
                <span>
                  <span className="font-semibold">Dry-run gagal.</span> {failed.map((m) => `${m.file}: ${m.error ?? "galat tidak diketahui"}`).join(" · ")}
                </span>
              </p>
            )}
            {runError && (
              <p role="alert" className="rounded-md bg-danger-soft px-3 py-2 text-xs text-danger">
                {runError}
              </p>
            )}
            <p className="text-xs text-fg-muted">
              Jumlah baris dihitung dari data saat ini. Saat dijalankan, migrasi memakai advisory lock dan satu transaksi per file.
            </p>
          </DialogBody>
          <DialogFooter>
            <Button onClick={onClose}>Tutup</Button>
            {onRun && runnable.length > 0 && (
              <Button variant={danger.length || conflicts.length ? "danger" : "primary"} onClick={run} disabled={running || failed.length > 0}>
                <Play aria-hidden="true" />
                {running ? "Menjalankan…" : `Jalankan ${runnable.length} migrasi`}
              </Button>
            )}
          </DialogFooter>
          <RiskyChangeDialog
            change={risky}
            onCancel={() => setRisky(null)}
            onConfirm={(opts) => {
              setRisky(null);
              onRun?.(runnable.map((m) => m.file), opts);
            }}
          />
        </>
      )}
    </Dialog>
  );
}
