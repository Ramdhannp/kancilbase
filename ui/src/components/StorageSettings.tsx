import { useEffect, useId, useMemo, useState, type ReactNode } from "react";
import { AlertTriangle, CheckCircle2, Cloud, Database, FolderOpen, Info, Loader2, RefreshCw, XCircle, type LucideIcon } from "lucide-react";
import type { FileSummary, StorageDriver } from "@/data/files";
import { S3_ENV, type StorageSettings as Settings } from "@/data/storage";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { DRIVER_LABEL, formatSize } from "@/lib/files";
import { fetchStorageSettings, saveStorageSettings, type StoragePatch } from "@/lib/filesApi";
import { isApiError } from "@/lib/http";
import { validateStorage, type StorageDraft } from "@/lib/storage";
import { useQuery } from "@/lib/useApi";
import { cn } from "@/lib/utils";

const DRIVERS: { id: StorageDriver; icon: LucideIcon; title: string; blurb: string; note: string }[] = [
  { id: "local", icon: FolderOpen, title: "Lokal", blurb: "Folder di server.", note: "Paling sederhana. Folder ditentukan saat server dijalankan (bukan dari admin UI). Hanya untuk satu instance: instance lain tidak melihat berkasnya." },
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

const toDraft = (s: Settings): StorageDraft => ({
  driver: s.driver,
  maxSizeMB: String(s.maxSizeMB),
  postgresMaxSizeMB: String(s.postgresMaxSizeMB),
  endpoint: s.s3.endpoint,
  region: s.s3.region,
  bucket: s.s3.bucket,
  prefix: s.s3.prefix,
  pathStyle: s.s3.pathStyle,
});

function toPatch(d: StorageDraft, base: StorageDraft): StoragePatch {
  const p: StoragePatch = {};
  if (d.driver !== base.driver) p.driver = d.driver;
  if (d.maxSizeMB !== base.maxSizeMB) p.maxSizeMB = Number(d.maxSizeMB);
  if (d.postgresMaxSizeMB !== base.postgresMaxSizeMB) p.postgresMaxSizeMB = Number(d.postgresMaxSizeMB);
  const s3: NonNullable<StoragePatch["s3"]> = {};
  if (d.endpoint !== base.endpoint) s3.endpoint = d.endpoint;
  if (d.region !== base.region) s3.region = d.region;
  if (d.bucket !== base.bucket) s3.bucket = d.bucket;
  if (d.prefix !== base.prefix) s3.prefix = d.prefix;
  if (d.pathStyle !== base.pathStyle) s3.pathStyle = d.pathStyle;
  if (Object.keys(s3).length > 0) p.s3 = s3;
  return p;
}

/** Kunci galat server (`s3.endpoint`, `maxSizeMB`, …) → kunci isian form. */
const SERVER_KEY: Record<string, string> = { "s3.endpoint": "endpoint", "s3.region": "region", "s3.bucket": "bucket", "s3.prefix": "prefix" };

interface StorageSettingsProps {
  /** Ringkasan berkas per driver (dari daftar berkas); opsional. */
  summary?: FileSummary;
  /** Dipanggil setelah pengaturan tersimpan (mis. memuat ulang daftar berkas). */
  onSaved: () => void;
  onNotice: (message: string) => void;
}

export function StorageSettings({ summary, onSaved, onNotice }: StorageSettingsProps) {
  const q = useQuery((signal) => fetchStorageSettings(signal), []);
  if (!q.data) {
    if (q.error) {
      return (
        <div className="mx-auto flex max-w-4xl flex-wrap items-center gap-3 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="alert">
          <AlertTriangle className="size-3.5 shrink-0" aria-hidden="true" />
          <span className="flex-1">Pengaturan penyimpanan tidak bisa dimuat: {q.error.message}</span>
          <Button size="sm" onClick={q.reload}>
            <RefreshCw aria-hidden="true" />
            Coba lagi
          </Button>
        </div>
      );
    }
    return (
      <p className="mx-auto flex max-w-4xl items-center gap-2 text-xs text-fg-muted" role="status">
        <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
        Memuat pengaturan penyimpanan…
      </p>
    );
  }
  return (
    <StorageForm
      saved={q.data}
      summary={summary}
      onSaved={(next) => {
        q.setData(next);
        onSaved();
      }}
      onNotice={onNotice}
    />
  );
}

function StorageForm({ saved, summary, onSaved, onNotice }: { saved: Settings; summary?: FileSummary; onSaved: (s: Settings) => void; onNotice: (m: string) => void }) {
  const uid = useId();
  const base = useMemo(() => toDraft(saved), [saved]);
  const [draft, setDraft] = useState<StorageDraft>(base);
  const [saving, setSaving] = useState(false);
  const [serverErrors, setServerErrors] = useState<Record<string, string>>({});
  const [failure, setFailure] = useState<string | null>(null);

  useEffect(() => setDraft(base), [base]);

  const issues = useMemo(() => validateStorage(draft), [draft]);
  const errors = { ...issues.errors, ...serverErrors };
  const dirty = Object.keys(toPatch(draft, base)).length > 0;
  const hasErrors = Object.keys(issues.errors).length > 0;
  const changedDriver = draft.driver !== saved.driver;

  const patch = (fn: (d: StorageDraft) => StorageDraft, key?: string) => {
    setDraft(fn);
    setFailure(null);
    if (key) setServerErrors(({ [key]: _drop, ...rest }) => rest);
  };
  const id = (k: string) => `${uid}-${k}`;
  const inv = (k: string) => ({ id: id(k), "aria-invalid": errors[k] ? true : undefined, "aria-describedby": errors[k] || issues.warnings[k] ? `${id(k)}-msg` : undefined });

  async function save() {
    if (hasErrors || saving || !dirty) return;
    setSaving(true);
    setFailure(null);
    setServerErrors({});
    try {
      const next = await saveStorageSettings(toPatch(draft, base));
      onSaved(next);
      onNotice("Pengaturan penyimpanan disimpan. Berlaku untuk unggahan berikutnya.");
    } catch (e) {
      if (isApiError(e)) {
        const mapped: Record<string, string> = {};
        for (const [k, m] of Object.entries(e.fieldErrors)) mapped[SERVER_KEY[k] ?? k] = m;
        setServerErrors(mapped);
        setFailure(Object.keys(mapped).length > 0 ? null : e.message);
      } else setFailure(e instanceof Error ? e.message : "Pengaturan belum tersimpan.");
    } finally {
      setSaving(false);
    }
  }

  const count = (d: StorageDriver) => summary?.byDriver[d];

  return (
    <div className="mx-auto max-w-4xl space-y-5">
      <p className="max-w-3xl text-[13px] text-fg-muted">
        Pilih tempat berkas baru disimpan. Setiap berkas mencatat driver-nya sendiri, jadi mengganti driver <strong className="font-semibold text-fg">hanya berlaku untuk unggahan berikutnya</strong>; berkas lama tetap dibaca dari
        tempat asalnya.
      </p>

      {saved.warnings.length > 0 && (
        <ul className="space-y-2" aria-label="Peringatan penyimpanan">
          {saved.warnings.map((w, i) => (
            <li key={`${w.code}-${i}`} className="flex gap-2 rounded-md border border-accent/30 bg-accent-soft px-3 py-2 text-xs text-accent" role="status">
              <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
              <span>{w.message}</span>
            </li>
          ))}
        </ul>
      )}

      <fieldset>
        <legend className="mb-2 text-sm font-semibold">Driver untuk unggahan baru</legend>
        <div className="grid gap-3 md:grid-cols-3">
          {DRIVERS.map((d) => {
            const selected = draft.driver === d.id;
            const available = saved.available.includes(d.id);
            const c = count(d.id);
            return (
              <label
                key={d.id}
                className={cn(
                  "flex cursor-pointer flex-col gap-1.5 rounded-lg border bg-surface p-3 transition-colors hover:border-border-strong has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-primary",
                  selected ? "border-primary ring-2 ring-primary/20" : "border-border",
                )}
              >
                <span className="flex items-center gap-2">
                  <input type="radio" name={id("driver")} value={d.id} checked={selected} disabled={saving} onChange={() => patch((s) => ({ ...s, driver: d.id }), "driver")} className="accent-primary" />
                  <d.icon className="size-4 text-fg-muted" aria-hidden="true" />
                  <span className="text-sm font-medium">{d.title}</span>
                  {saved.driver === d.id && <Badge tone="primary">aktif</Badge>}
                </span>
                <span className="text-xs text-fg-muted">{d.blurb}</span>
                <span className="text-[11px] text-fg-muted">{d.note}</span>
                <span className="mt-auto pt-1 text-[11px] text-fg-muted">
                  Sekarang: <span className="font-mono text-fg">{c ? c.count : "—"}</span> berkas ({c ? formatSize(c.bytes) : "…"})
                </span>
                {!available && (
                  <span className="flex items-center gap-1 text-[11px] text-accent">
                    <XCircle className="size-3" aria-hidden="true" /> {DRIVER_LABEL[d.id]} belum tersedia di server ini
                  </span>
                )}
              </label>
            );
          })}
        </div>
        {errors.driver && (
          <p role="alert" className="mt-2 text-xs text-danger">
            {errors.driver}
          </p>
        )}
        {errors.s3 && (
          <p role="alert" className="mt-2 text-xs text-danger">
            {errors.s3}
          </p>
        )}
        {changedDriver && (
          <p role="status" className="mt-2 flex items-start gap-1.5 rounded-md bg-info-soft px-3 py-2 text-xs text-info">
            <Info className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
            Unggahan baru akan disimpan di {DRIVER_LABEL[draft.driver]}.{summary ? ` ${summary.total.count} berkas yang sudah ada tidak dipindahkan.` : " Berkas yang sudah ada tidak dipindahkan."}
            {draft.driver === "s3" && " Server menguji koneksi dan bucket S3 saat menyimpan."}
          </p>
        )}
      </fieldset>

      <section aria-labelledby={id("lim-h")} className="space-y-3 rounded-lg border border-border bg-surface p-4">
        <h2 id={id("lim-h")} className="text-sm font-semibold">
          Batas ukuran
        </h2>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field id={id("maxSizeMB")} label="Ukuran maksimal per berkas (MB)" error={errors.maxSizeMB} hint={`Berlaku untuk semua field; field yang mengizinkan lebih besar dipotong ke batas ini. Batas efektif sekarang: ${saved.effectiveMB} MB.`}>
            <Input {...inv("maxSizeMB")} inputMode="numeric" value={draft.maxSizeMB} onChange={(e) => patch((s) => ({ ...s, maxSizeMB: e.target.value }), "maxSizeMB")} className="max-w-40 font-mono" />
          </Field>
          <Field id={id("postgresMaxSizeMB")} label="Maksimal per berkas di Postgres (MB)" error={errors.postgresMaxSizeMB} warning={issues.warnings.postgresMaxSizeMB} hint="Bawaan 5 MB. Berkas lebih besar ditolak untuk driver Postgres.">
            <Input {...inv("postgresMaxSizeMB")} inputMode="numeric" value={draft.postgresMaxSizeMB} onChange={(e) => patch((s) => ({ ...s, postgresMaxSizeMB: e.target.value }), "postgresMaxSizeMB")} className="max-w-40 font-mono" />
          </Field>
        </div>
      </section>

      <section aria-labelledby={id("s3-h")} className="space-y-3 rounded-lg border border-border bg-surface p-4">
        <h2 id={id("s3-h")} className="flex items-center gap-2 text-sm font-semibold">
          <Cloud className="size-4 text-fg-muted" aria-hidden="true" /> S3-compatible
        </h2>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field id={id("endpoint")} label="Endpoint" error={errors.endpoint} warning={issues.warnings.endpoint}>
            <Input {...inv("endpoint")} value={draft.endpoint} onChange={(e) => patch((s) => ({ ...s, endpoint: e.target.value }), "endpoint")} className="font-mono" inputMode="url" />
          </Field>
          <Field id={id("region")} label="Region" error={errors.region}>
            <Input {...inv("region")} value={draft.region} onChange={(e) => patch((s) => ({ ...s, region: e.target.value }), "region")} className="font-mono" />
          </Field>
          <Field id={id("bucket")} label="Bucket" error={errors.bucket}>
            <Input {...inv("bucket")} value={draft.bucket} onChange={(e) => patch((s) => ({ ...s, bucket: e.target.value }), "bucket")} className="font-mono" />
          </Field>
          <Field id={id("prefix")} label="Prefix (opsional)" error={errors.prefix} hint="Semua objek ditaruh di bawah awalan ini, mis. uploads/.">
            <Input {...inv("prefix")} value={draft.prefix} onChange={(e) => patch((s) => ({ ...s, prefix: e.target.value }), "prefix")} className="font-mono" />
          </Field>
        </div>
        <label className="flex items-center gap-2 text-[13px]">
          <input type="checkbox" checked={draft.pathStyle} onChange={(e) => patch((s) => ({ ...s, pathStyle: e.target.checked }))} className="accent-primary" />
          Path-style (diperlukan MinIO)
        </label>
        <div className="rounded-md bg-surface-muted p-3 text-xs">
          <p className="flex items-center gap-1.5 font-medium">
            {saved.s3.credentialsConfigured ? <CheckCircle2 className="size-3.5 text-primary" aria-hidden="true" /> : <XCircle className="size-3.5 text-danger" aria-hidden="true" />}
            Kredensial {saved.s3.credentialsConfigured ? "terbaca dari environment server" : "belum diatur"}
          </p>
          <p className="mt-1 text-fg-muted">
            Kunci akses tidak disimpan di sini. Atur <span className="font-mono">{S3_ENV.accessKey}</span> dan <span className="font-mono">{S3_ENV.secretKey}</span> di environment server.
          </p>
        </div>
      </section>

      <div className="sticky bottom-0 -mx-4 flex flex-wrap items-center gap-3 border-t border-border bg-surface/95 px-4 py-3 backdrop-blur">
        <p className="min-w-0 flex-1 text-xs" role="status">
          {failure ? (
            <span className="text-danger">{failure}</span>
          ) : Object.keys(errors).length > 0 ? (
            <span className="text-danger">{Object.keys(errors).length} isian perlu diperbaiki sebelum disimpan.</span>
          ) : dirty ? (
            <span className="text-fg-muted">Ada perubahan yang belum disimpan.</span>
          ) : (
            <span className="text-fg-muted">Tidak ada perubahan.</span>
          )}
        </p>
        <Button
          variant="ghost"
          disabled={!dirty || saving}
          onClick={() => {
            setDraft(base);
            setServerErrors({});
            setFailure(null);
          }}
        >
          Batalkan perubahan
        </Button>
        <Button variant="primary" disabled={!dirty || hasErrors || saving} onClick={() => void save()}>
          {saving && <Loader2 className="animate-spin" aria-hidden="true" />}
          {saving ? "Menyimpan…" : "Simpan pengaturan"}
        </Button>
      </div>
    </div>
  );
}
