import { useState } from "react";
import { AlertTriangle, CheckCircle2, FileCode2, Loader2, Lock, ShieldCheck, Wrench } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogFooter, DialogHeader } from "@/components/ui/dialog";
import { saveSchemaLock, schemaEditable, type SchemaSettings } from "@/lib/schemaMode";
import { ApiError } from "@/lib/http";
import { cn } from "@/lib/utils";

function Toggle({ id, checked, onChange, disabled, label, description, disabledReason }: { id: string; checked: boolean; onChange: (v: boolean) => void; disabled?: boolean; label: string; description: string; disabledReason?: string }) {
  return (
    <div className="flex items-start justify-between gap-4">
      <div className={cn(disabled && "opacity-60")}>
        <label htmlFor={id} className="text-[13px] font-medium">
          {label}
        </label>
        <p id={`${id}-desc`} className="text-xs text-fg-muted">
          {description}
        </p>
        {disabled && disabledReason && (
          <p id={`${id}-why`} className="mt-0.5 flex items-center gap-1 text-xs font-medium text-fg-muted">
            <Lock className="size-3" aria-hidden="true" />
            {disabledReason}
          </p>
        )}
      </div>
      <button
        id={id}
        type="button"
        role="switch"
        aria-checked={checked}
        aria-describedby={disabled && disabledReason ? `${id}-desc ${id}-why` : `${id}-desc`}
        disabled={disabled}
        onClick={() => onChange(!checked)}
        className={cn(
          "relative h-5 w-9 shrink-0 rounded-full transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary disabled:cursor-not-allowed disabled:opacity-50",
          checked ? "bg-primary" : "bg-border-strong",
        )}
      >
        <span className={cn("absolute top-0.5 left-0.5 size-4 rounded-full bg-white shadow transition-transform", checked && "translate-x-4")} />
      </button>
    </div>
  );
}

interface SchemaModeSettingsProps {
  settings: SchemaSettings;
  onChange: (s: SchemaSettings) => void;
  /** Dipanggil setelah izin berubah di server (mis. untuk memuat ulang daftar collection). */
  onSaved?: () => void;
}

type SaveState = { kind: "idle" } | { kind: "saving" } | { kind: "saved" } | { kind: "error"; message: string };

const fmtTime = (iso: string) => new Date(iso).toISOString().slice(0, 16).replace("T", " ");

export function SchemaModeSettings({ settings, onChange, onSaved }: SchemaModeSettingsProps) {
  const [confirmAllow, setConfirmAllow] = useState(false);
  const [reason, setReason] = useState("");
  const [save, setSave] = useState<SaveState>({ kind: "idle" });
  // Peringatan yang harus diakui server (409 confirmation_required); kosong sampai percobaan membuka pertama.
  const [warnings, setWarnings] = useState<string[]>(settings.unlockWarnings);
  const editable = schemaEditable(settings);
  const prod = settings.env === "production";

  async function apply(allow: boolean) {
    setSave({ kind: "saving" });
    try {
      const next = await saveSchemaLock({ allow, confirm: allow ? true : undefined, reason });
      onChange(next);
      setSave({ kind: "saved" });
      setConfirmAllow(false);
      setReason("");
      onSaved?.();
    } catch (e) {
      if (e instanceof ApiError && e.data.code === "confirmation_required" && Array.isArray(e.data.warnings)) setWarnings(e.data.warnings as string[]);
      setSave({ kind: "error", message: e instanceof ApiError ? e.message : "Tidak bisa menyimpan." });
    }
  }

  return (
    <div className="max-w-3xl space-y-4">
      {/* Mode aktif */}
      <section aria-labelledby="env-title" className="rounded-lg border border-border bg-surface p-4">
        <div className="flex flex-wrap items-center gap-2">
          <h2 id="env-title" className="text-sm font-semibold">
            Mode aktif
          </h2>
          <Badge tone={prod ? "danger" : "accent"} className="font-mono">
            KANCIL_ENV={settings.env}
          </Badge>
          <Badge tone={editable ? "primary" : "neutral"}>
            {editable ? <Wrench className="size-3" aria-hidden="true" /> : <Lock className="size-3" aria-hidden="true" />}
            {editable ? "Skema bisa diubah dari UI" : "Skema terkunci"}
          </Badge>
        </div>
        <p className="mt-2 text-xs text-fg-muted">
          Mode dibaca dari variabel lingkungan saat <span className="font-mono">kancil serve</span> berjalan dan tidak bisa diubah dari sini.{" "}
          {prod ? "Di production, perubahan skema dari UI mati kecuali dibuka secara eksplisit di bawah; migrasi dijalankan lewat CLI dengan advisory lock." : "Di dev, setiap perubahan skema dari admin UI ditulis sebagai file migrasi untuk di-commit."}
        </p>
      </section>

      {/* Perubahan skema */}
      <section aria-labelledby="schema-title" className="space-y-4 rounded-lg border border-border bg-surface p-4">
        <h2 id="schema-title" className="text-sm font-semibold">
          Perubahan skema
        </h2>
        <Toggle
          id="write-files"
          label="Tulis file migrasi otomatis"
          description={`Dev: setiap perubahan collection/field/rule menghasilkan file DDL + metadata di ${settings.migrationsDir}. Diatur lewat kancil.json atau flag server, bukan dari sini.`}
          checked={settings.writeMigrationFiles}
          disabled
          disabledReason={prod ? "Hanya berlaku di mode dev; di production migrasi dijalankan lewat CLI." : "Dibaca dari konfigurasi server."}
          onChange={() => {}}
        />
        <Toggle
          id="allow-prod"
          label="Izinkan perubahan skema dari UI di production"
          description="Setting eksplisit di _settings. Perubahan langsung mengubah tabel produksi tanpa file migrasi yang di-review. Pembukaan dan penguncian dicatat di _logs dengan pelaku dan alasan."
          checked={settings.allowSchemaChangesInProduction}
          disabled={!prod || save.kind === "saving"}
          disabledReason={prod ? undefined : "Hanya berlaku di mode production; di dev perubahan skema selalu boleh."}
          onChange={(v) => (v ? (setSave({ kind: "idle" }), setConfirmAllow(true)) : apply(false))}
        />
        {prod && settings.allowSchemaChangesInProduction && (
          <p className="flex gap-2 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="status">
            <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
            <span>
              Perubahan skema dari UI aktif di production
              {settings.changedBy && settings.changedAt && (
                <>
                  {" "}
                  (dibuka oleh <span className="font-mono">{settings.changedBy}</span> pada <time dateTime={settings.changedAt}>{fmtTime(settings.changedAt)} UTC</time>
                  {settings.reason ? <> · alasan: “{settings.reason}”</> : null})
                </>
              )}
              . Matikan lagi setelah selesai, lalu ekspor dengan <span className="font-mono">kancil migrate snapshot</span>.
            </span>
          </p>
        )}
        <div aria-live="polite" className="min-h-4 text-xs">
          {save.kind === "saving" && (
            <p className="flex items-center gap-1.5 text-fg-muted">
              <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
              Menyimpan…
            </p>
          )}
          {save.kind === "saved" && (
            <p className="flex items-center gap-1.5 text-primary">
              <CheckCircle2 className="size-3.5" aria-hidden="true" />
              Tersimpan di _settings.
            </p>
          )}
          {save.kind === "error" && !confirmAllow && (
            <p role="alert" className="flex items-start gap-1.5 text-danger">
              <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
              {save.message}
            </p>
          )}
        </div>
      </section>

      {/* Rule */}
      <section aria-labelledby="rules-mode-title" className="space-y-2 rounded-lg border border-border bg-surface p-4">
        <h2 id="rules-mode-title" className="flex items-center gap-1.5 text-sm font-semibold">
          <ShieldCheck className="size-4 text-fg-muted" aria-hidden="true" />
          Rule akses
        </h2>
        <p className="text-xs text-fg-muted">
          Rule bukan perubahan skema, jadi tetap boleh diedit dari admin UI di semua mode. Setiap perubahan dicatat di <span className="font-mono">_logs</span>; drift terhadap file migrasi
          dilaporkan sebagai peringatan saat startup dan di banner.
        </p>
      </section>

      {/* Lokasi folder */}
      <section aria-labelledby="dir-title" className="rounded-lg border border-border bg-surface p-4">
        <h2 id="dir-title" className="flex items-center gap-1.5 text-sm font-semibold">
          <FileCode2 className="size-4 text-fg-muted" aria-hidden="true" />
          Folder migrasi
        </h2>
        <p className="mt-1 font-mono text-[13px] break-all">{settings.migrationsDir}</p>
        <p className="mt-1 text-xs text-fg-muted">
          Sumber: <span className="font-mono">{settings.migrationsDirSource}</span>
          {settings.configFile ? (
            <>
              {" "}
              (<span className="font-mono">{settings.configFile}</span>)
            </>
          ) : null}{" "}
          · {settings.migrationsDirExists ? `${settings.migrationFiles} file ditemukan` : "folder belum ada"}. Diatur dengan flag <span className="font-mono">--migrations-dir</span>, variabel{" "}
          <span className="font-mono">KANCIL_MIGRATIONS_DIR</span>, atau <span className="font-mono">kancil.json</span>; folder ini wajib ikut ter-deploy.
        </p>
      </section>

      <Dialog open={confirmAllow} onClose={() => setConfirmAllow(false)} labelledBy="allow-prod-title" className="max-w-md">
        {confirmAllow && (
          <>
            <DialogHeader id="allow-prod-title" title="Buka perubahan skema di production?" onClose={() => setConfirmAllow(false)} />
            <DialogBody>
              <ul className="list-disc space-y-1.5 pl-4 text-[13px] text-fg-muted">
                {(warnings.length ? warnings : ["Perubahan langsung mengubah tabel produksi, tanpa file migrasi yang di-review.", "Menghapus field atau collection menghapus data secara permanen."]).map((w) => (
                  <li key={w}>{w}</li>
                ))}
              </ul>
              <div className="space-y-1.5">
                <label htmlFor="unlock-reason" className="text-[13px] font-medium">
                  Alasan <span className="font-normal text-fg-muted">(dicatat di audit)</span>
                </label>
                <textarea
                  id="unlock-reason"
                  value={reason}
                  onChange={(e) => setReason(e.target.value)}
                  rows={2}
                  maxLength={500}
                  className="w-full rounded-md border border-border bg-surface px-3 py-2 text-[13px]"
                  placeholder="mis. tambah kolom darurat untuk insiden #123"
                />
              </div>
              {save.kind === "error" && (
                <p role="alert" className="rounded-md bg-danger-soft px-3 py-2 text-xs text-danger">
                  {save.message}
                </p>
              )}
            </DialogBody>
            <DialogFooter>
              <Button onClick={() => setConfirmAllow(false)}>Batal</Button>
              <Button variant="danger" disabled={save.kind === "saving"} onClick={() => apply(true)}>
                {save.kind === "saving" ? "Menyimpan…" : "Ya, izinkan"}
              </Button>
            </DialogFooter>
          </>
        )}
      </Dialog>
    </div>
  );
}
