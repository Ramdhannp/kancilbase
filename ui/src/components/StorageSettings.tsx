import { useId, useMemo, useState, type ReactNode } from "react";
import { AlertTriangle, CheckCircle2, Database, FolderOpen, Loader2, Cloud, Info, XCircle, type LucideIcon } from "lucide-react";
import type { StorageDriver, StoredFile } from "@/data/files";
import { S3_ENV, type StorageSettings as Settings } from "@/data/storage";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { DRIVER_LABEL, fileStats, formatSize } from "@/lib/files";
import { driverBlocked, sameSettings, simulateConnectionTest, validateStorage, type ConnectionResult } from "@/lib/storage";
import { cn } from "@/lib/utils";

const DRIVERS: { id: StorageDriver; icon: LucideIcon; title: string; blurb: string; note: string }[] = [
  { id: "local", icon: FolderOpen, title: "Lokal", blurb: "Folder di server.", note: "Paling sederhana. Hanya untuk satu instance: instance lain tidak melihat berkasnya." },
  { id: "s3", icon: Cloud, title: "S3-compatible", blurb: "AWS S3, MinIO, R2, dan sejenisnya.", note: "Cocok untuk banyak instance dan berkas besar; bisa dialihkan ke presigned URL." },
  { id: "postgres", icon: Database, title: "Postgres", blurb: "Disimpan di database (bytea).", note: "Tanpa layanan tambahan, untuk berkas kecil. Ukuran database dan backup ikut bertambah." },
];

function Field({ id, label, hint, error, warning, children }: { id: string; label: string; hint?: ReactNode; error?: string; warning?: string; children: ReactNode }) {
  return (
    <div>
      <label htmlFor={id} className="mb-1 block text-xs font-medium text-fg-muted">
        {label}
      </label>
      {children}
      {error ? (
        <p id={`${id}-msg`} role="alert" className="mt-1 text-xs text-danger">
          {error}
        </p>
      ) : warning ? (
        <p id={`${id}-msg`} className="mt-1 flex items-start gap-1 text-xs text-accent">
          <AlertTriangle className="mt-0.5 size-3 shrink-0" aria-hidden="true" />
          {warning}
        </p>
      ) : hint ? (
        <p id={`${id}-msg`} className="mt-1 text-xs text-fg-muted">
          {hint}
        </p>
      ) : null}
    </div>
  );
}

interface StorageSettingsProps {
  saved: Settings;
  files: StoredFile[];
  onSave: (s: Settings) => void;
}

export function StorageSettings({ saved, files, onSave }: StorageSettingsProps) {
  const uid = useId();
  const [draft, setDraft] = useState<Settings>(saved);
  const [justSaved, setJustSaved] = useState(false);
  const [testing, setTesting] = useState(false);
  const [test, setTest] = useState<ConnectionResult | null>(null);

  const issues = useMemo(() => validateStorage(draft), [draft]);
  const dirty = !sameSettings(draft, saved);
  const hasErrors = Object.keys(issues.errors).length > 0;
  const defaultBlocked = driverBlocked(draft.defaultDriver, issues);
  const stats = useMemo(() => fileStats(files), [files]);
  const changedDriver = draft.defaultDriver !== saved.defaultDriver;

  const patch = (fn: (d: Settings) => Settings) => {
    setDraft(fn);
    setJustSaved(false);
    setTest(null);
  };
  const id = (k: string) => `${uid}-${k}`;
  const inv = (k: string) => ({ id: id(k), "aria-invalid": issues.errors[k] ? true : undefined, "aria-describedby": issues.errors[k] || issues.warnings[k] ? `${id(k)}-msg` : undefined });
  const num = (v: string) => (v.trim() === "" ? NaN : Number(v));

  function runTest() {
    setTesting(true);
    setTest(null);
    window.setTimeout(() => {
      setTest(simulateConnectionTest(draft, S3_ENV.configured));
      setTesting(false);
    }, 800);
  }

  function save() {
    if (hasErrors) return;
    onSave(draft);
    setJustSaved(true);
  }

  return (
    <div className="mx-auto max-w-4xl space-y-5">
      <p className="max-w-3xl text-[13px] text-fg-muted">
        Pilih tempat berkas baru disimpan. Setiap berkas mencatat driver-nya sendiri, jadi mengganti driver <strong className="font-semibold text-fg">hanya berlaku untuk unggahan berikutnya</strong>; berkas lama tetap dibaca dari
        tempat asalnya.
      </p>

      <fieldset>
        <legend className="mb-2 text-sm font-semibold">Driver untuk unggahan baru</legend>
        <div className="grid gap-3 md:grid-cols-3">
          {DRIVERS.map((d) => {
            const selected = draft.defaultDriver === d.id;
            const blocked = driverBlocked(d.id, issues);
            return (
              <label
                key={d.id}
                className={cn(
                  "flex cursor-pointer flex-col gap-1.5 rounded-lg border bg-surface p-3 transition-colors hover:border-border-strong has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-primary",
                  selected ? "border-primary ring-2 ring-primary/20" : "border-border",
                )}
              >
                <span className="flex items-center gap-2">
                  <input type="radio" name={id("driver")} value={d.id} checked={selected} onChange={() => patch((s) => ({ ...s, defaultDriver: d.id }))} className="accent-primary" />
                  <d.icon className="size-4 text-fg-muted" aria-hidden="true" />
                  <span className="text-sm font-medium">{d.title}</span>
                  {saved.defaultDriver === d.id && <Badge tone="primary">aktif</Badge>}
                </span>
                <span className="text-xs text-fg-muted">{d.blurb}</span>
                <span className="text-[11px] text-fg-muted">{d.note}</span>
                <span className="mt-auto pt-1 text-[11px] text-fg-muted">
                  Sekarang: <span className="font-mono text-fg">{stats.byDriver[d.id].count}</span> berkas ({formatSize(stats.byDriver[d.id].bytes)})
                </span>
                {blocked && (
                  <span className="flex items-center gap-1 text-[11px] text-danger">
                    <XCircle className="size-3" aria-hidden="true" /> Pengaturan {DRIVER_LABEL[d.id]} belum valid
                  </span>
                )}
              </label>
            );
          })}
        </div>
        {changedDriver && (
          <p role="status" className="mt-2 flex items-start gap-1.5 rounded-md bg-info-soft px-3 py-2 text-xs text-info">
            <Info className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
            Unggahan baru akan disimpan di {DRIVER_LABEL[draft.defaultDriver]}. {stats.count} berkas yang sudah ada tidak dipindahkan.
          </p>
        )}
        {draft.defaultDriver === "local" && (
          <p className="mt-2 flex items-start gap-1.5 text-xs text-accent">
            <AlertTriangle className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
            Driver lokal tidak cocok bila server dijalankan lebih dari satu instance atau di platform dengan disk sementara.
          </p>
        )}
      </fieldset>

      <section aria-labelledby={id("local-h")} className="space-y-3 rounded-lg border border-border bg-surface p-4">
        <h2 id={id("local-h")} className="flex items-center gap-2 text-sm font-semibold">
          <FolderOpen className="size-4 text-fg-muted" aria-hidden="true" /> Lokal
        </h2>
        <Field id={id("local.path")} label="Folder penyimpanan" error={issues.errors["local.path"]} hint="Dibuat otomatis bila belum ada. Nama berkas di dalamnya diacak.">
          <Input {...inv("local.path")} value={draft.local.path} onChange={(e) => patch((s) => ({ ...s, local: { path: e.target.value } }))} className="font-mono" />
        </Field>
      </section>

      <section aria-labelledby={id("s3-h")} className="space-y-3 rounded-lg border border-border bg-surface p-4">
        <h2 id={id("s3-h")} className="flex items-center gap-2 text-sm font-semibold">
          <Cloud className="size-4 text-fg-muted" aria-hidden="true" /> S3-compatible
        </h2>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field id={id("s3.endpoint")} label="Endpoint" error={issues.errors["s3.endpoint"]} warning={issues.warnings["s3.endpoint"]}>
            <Input {...inv("s3.endpoint")} value={draft.s3.endpoint} onChange={(e) => patch((s) => ({ ...s, s3: { ...s.s3, endpoint: e.target.value } }))} className="font-mono" inputMode="url" />
          </Field>
          <Field id={id("s3.region")} label="Region" error={issues.errors["s3.region"]}>
            <Input {...inv("s3.region")} value={draft.s3.region} onChange={(e) => patch((s) => ({ ...s, s3: { ...s.s3, region: e.target.value } }))} className="font-mono" />
          </Field>
          <Field id={id("s3.bucket")} label="Bucket" error={issues.errors["s3.bucket"]}>
            <Input {...inv("s3.bucket")} value={draft.s3.bucket} onChange={(e) => patch((s) => ({ ...s, s3: { ...s.s3, bucket: e.target.value } }))} className="font-mono" />
          </Field>
          <Field id={id("s3.prefix")} label="Prefix (opsional)" error={issues.errors["s3.prefix"]} hint="Semua objek ditaruh di bawah awalan ini, mis. uploads/.">
            <Input {...inv("s3.prefix")} value={draft.s3.prefix} onChange={(e) => patch((s) => ({ ...s, s3: { ...s.s3, prefix: e.target.value } }))} className="font-mono" />
          </Field>
        </div>
        <div className="flex flex-wrap gap-x-6 gap-y-2 text-[13px]">
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={draft.s3.pathStyle} onChange={(e) => patch((s) => ({ ...s, s3: { ...s.s3, pathStyle: e.target.checked } }))} className="accent-primary" />
            Path-style (diperlukan MinIO)
          </label>
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={draft.s3.presignedRedirect} onChange={(e) => patch((s) => ({ ...s, s3: { ...s.s3, presignedRedirect: e.target.checked } }))} className="accent-primary" />
            Alihkan unduhan ke presigned URL
          </label>
        </div>
        <div className="rounded-md bg-surface-muted p-3 text-xs">
          <p className="flex items-center gap-1.5 font-medium">
            {S3_ENV.configured ? <CheckCircle2 className="size-3.5 text-primary" aria-hidden="true" /> : <XCircle className="size-3.5 text-danger" aria-hidden="true" />}
            Kredensial {S3_ENV.configured ? "terbaca dari environment server" : "belum diatur"}
          </p>
          <p className="mt-1 text-fg-muted">
            Kunci akses tidak disimpan di sini. Atur <span className="font-mono">{S3_ENV.accessKey}</span> dan <span className="font-mono">{S3_ENV.secretKey}</span> di environment server.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <Button onClick={runTest} disabled={testing || driverBlocked("s3", issues)}>
            {testing ? <Loader2 className="animate-spin" /> : <Cloud />} Uji koneksi
          </Button>
          <p role="status" className={cn("text-xs", test && (test.ok ? "text-primary" : "text-danger"))}>
            {testing ? "Menghubungi bucket…" : test?.message}
          </p>
        </div>
      </section>

      <section aria-labelledby={id("pg-h")} className="space-y-3 rounded-lg border border-border bg-surface p-4">
        <h2 id={id("pg-h")} className="flex items-center gap-2 text-sm font-semibold">
          <Database className="size-4 text-fg-muted" aria-hidden="true" /> Postgres
        </h2>
        <Field id={id("postgres.maxSizeMB")} label="Ukuran maksimal per berkas (MB)" error={issues.errors["postgres.maxSizeMB"]} warning={issues.warnings["postgres.maxSizeMB"]} hint="Bawaan 5 MB (storage.postgres.max_size_mb). Berkas lebih besar ditolak untuk driver ini.">
          <Input
            {...inv("postgres.maxSizeMB")}
            type="number"
            min={1}
            max={100}
            value={Number.isNaN(draft.postgres.maxSizeMB) ? "" : draft.postgres.maxSizeMB}
            onChange={(e) => patch((s) => ({ ...s, postgres: { maxSizeMB: num(e.target.value) } }))}
            className="max-w-40 font-mono"
          />
        </Field>
      </section>

      <section aria-labelledby={id("lim-h")} className="space-y-3 rounded-lg border border-border bg-surface p-4">
        <h2 id={id("lim-h")} className="text-sm font-semibold">
          Batas unggahan
        </h2>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field id={id("limits.pendingQuota")} label="Kuota berkas belum dipasang per pengguna" error={issues.errors["limits.pendingQuota"]} hint="Mencegah unggahan yang tidak pernah dipasang menumpuk.">
            <Input {...inv("limits.pendingQuota")} type="number" min={1} value={Number.isNaN(draft.limits.pendingQuota) ? "" : draft.limits.pendingQuota} onChange={(e) => patch((s) => ({ ...s, limits: { ...s.limits, pendingQuota: num(e.target.value) } }))} className="max-w-40 font-mono" />
          </Field>
          <Field id={id("limits.pendingTtlHours")} label="Masa berkas belum dipasang (jam)" error={issues.errors["limits.pendingTtlHours"]} hint="Setelah ini berkas yang belum dipasang dibersihkan otomatis.">
            <Input {...inv("limits.pendingTtlHours")} type="number" min={1} value={Number.isNaN(draft.limits.pendingTtlHours) ? "" : draft.limits.pendingTtlHours} onChange={(e) => patch((s) => ({ ...s, limits: { ...s.limits, pendingTtlHours: num(e.target.value) } }))} className="max-w-40 font-mono" />
          </Field>
        </div>
      </section>

      <div className="sticky bottom-0 -mx-4 flex flex-wrap items-center gap-3 border-t border-border bg-surface/95 px-4 py-3 backdrop-blur">
        <p className="min-w-0 flex-1 text-xs" role="status">
          {justSaved ? (
            <span className="flex items-center gap-1.5 text-primary">
              <CheckCircle2 className="size-3.5" aria-hidden="true" /> Pengaturan disimpan. Berlaku untuk unggahan berikutnya.
            </span>
          ) : hasErrors ? (
            <span className="text-danger">{Object.keys(issues.errors).length} isian perlu diperbaiki sebelum disimpan.</span>
          ) : defaultBlocked ? (
            <span className="text-danger">Driver bawaan belum valid.</span>
          ) : dirty ? (
            <span className="text-fg-muted">Ada perubahan yang belum disimpan.</span>
          ) : (
            <span className="text-fg-muted">Tidak ada perubahan.</span>
          )}
        </p>
        <Button
          variant="ghost"
          disabled={!dirty}
          onClick={() => {
            setDraft(saved);
            setJustSaved(false);
            setTest(null);
          }}
        >
          Batalkan perubahan
        </Button>
        <Button variant="primary" disabled={!dirty || hasErrors} onClick={save}>
          Simpan pengaturan
        </Button>
      </div>
    </div>
  );
}
