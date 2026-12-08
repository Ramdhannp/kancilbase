import { useRef, useState } from "react";
import { AlertTriangle, CheckCircle2, FileCode2, Loader2, Lock, Rocket, ShieldCheck, Wrench } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogFooter, DialogHeader } from "@/components/ui/dialog";
import { saveSchemaSettings, schemaEditable, type SchemaSettings } from "@/lib/schemaMode";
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
  /** Email superuser yang sedang masuk. */
  actor: string;
}

type SaveState = { kind: "idle" } | { kind: "saving" } | { kind: "saved"; at: string } | { kind: "error"; message: string };

export function SchemaModeSettings({ settings, onChange, actor }: SchemaModeSettingsProps) {
  const [confirmAllow, setConfirmAllow] = useState(false);
  const [save, setSave] = useState<SaveState>({ kind: "idle" });
  const latest = useRef(settings);
  latest.current = settings;

  // Tampil seketika (optimistis), disimpan ke server; gagal → kembali ke nilai sebelumnya dengan pesan.
  async function apply(next: SchemaSettings) {
    const prev = latest.current;
    onChange(next);
    setSave({ kind: "saving" });
    let res;
    try {
      res = await saveSchemaSettings(next);
    } catch {
      res = { ok: false as const, message: "Server tidak terjangkau. Perubahan dibatalkan; periksa koneksimu lalu coba lagi." };
    }
    if (res.ok) setSave({ kind: "saved", at: res.savedAt });
    else {
      onChange(prev);
      setSave({ kind: "error", message: res.message });
    }
  }
  const editable = schemaEditable(settings);
  const prod = settings.env === "production";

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
          Mode dibaca dari variabel lingkungan saat <span className="font-mono">kancil serve</span> berjalan dan tidak bisa diubah dari sini. Pilihan di bawah hanya untuk melihat perilaku
          tiap mode di panel ini (tidak disimpan).
        </p>
        <div className="mt-3 grid gap-2 sm:grid-cols-2" role="radiogroup" aria-label="Pratinjau mode">
          {(
            [
              { id: "dev", icon: Wrench, title: "dev", text: "Ubah skema dari admin UI; setiap perubahan ditulis sebagai file migrasi untuk di-commit." },
              { id: "production", icon: Rocket, title: "production", text: "Perubahan skema dari UI mati secara default; migrasi dijalankan lewat CLI dengan advisory lock." },
            ] as const
          ).map((m) => (
            <label
              key={m.id}
              className={cn(
                "flex cursor-pointer gap-3 rounded-md border p-3 has-focus-visible:outline-2 has-focus-visible:outline-primary",
                settings.env === m.id ? "border-primary bg-primary-soft/40" : "border-border hover:border-border-strong",
              )}
            >
              <input type="radio" name="env" className="sr-only" checked={settings.env === m.id} onChange={() => onChange({ ...settings, env: m.id })} />
              <m.icon className={cn("mt-0.5 size-4 shrink-0", settings.env === m.id ? "text-primary" : "text-fg-muted")} aria-hidden="true" />
              <span>
                <span className="block font-mono text-[13px] font-semibold">{m.title}</span>
                <span className="block text-xs text-fg-muted">{m.text}</span>
              </span>
            </label>
          ))}
        </div>
      </section>

      {/* Perubahan skema */}
      <section aria-labelledby="schema-title" className="space-y-4 rounded-lg border border-border bg-surface p-4">
        <h2 id="schema-title" className="text-sm font-semibold">
          Perubahan skema
        </h2>
        <Toggle
          id="write-files"
          label="Tulis file migrasi otomatis"
          description={`Dev: setiap perubahan collection/field/rule menghasilkan file DDL + metadata di ${settings.migrationsDir}.`}
          checked={settings.writeMigrationFiles}
          disabled={prod}
          disabledReason="Hanya berlaku di mode dev; di production migrasi dijalankan lewat CLI."
          onChange={(v) => apply({ ...settings, writeMigrationFiles: v })}
        />
        <Toggle
          id="allow-prod"
          label="Izinkan perubahan skema dari UI di production"
          description="Setting eksplisit di _settings. Perubahan langsung mengubah tabel produksi tanpa file migrasi yang di-review."
          checked={settings.allowSchemaChangesInProduction}
          disabled={!prod}
          disabledReason="Hanya berlaku di mode production; di dev perubahan skema selalu boleh."
          onChange={(v) => (v ? setConfirmAllow(true) : apply({ ...settings, allowSchemaChangesInProduction: false, allowedBy: undefined, allowedAt: undefined }))}
        />
        {prod && settings.allowSchemaChangesInProduction && (
          <p className="flex gap-2 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="status">
            <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
            <span>
              Perubahan skema dari UI aktif di production
              {settings.allowedBy && settings.allowedAt && (
                <>
                  {" "}
                  (dibuka oleh <span className="font-mono">{settings.allowedBy}</span> pada <time dateTime={settings.allowedAt}>{new Date(settings.allowedAt).toISOString().slice(0, 16).replace("T", " ")} UTC</time>)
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
              Tersimpan di _settings pukul {new Date(save.at).toISOString().slice(11, 16)} UTC.
            </p>
          )}
          {save.kind === "error" && (
            <p role="alert" className="flex items-start gap-1.5 text-danger">
              <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
              {save.message}
            </p>
          )}
        </div>
      </section>

      {/* Rule */}
      <section aria-labelledby="rules-mode-title" className="space-y-3 rounded-lg border border-border bg-surface p-4">
        <h2 id="rules-mode-title" className="flex items-center gap-1.5 text-sm font-semibold">
          <ShieldCheck className="size-4 text-fg-muted" aria-hidden="true" />
          Rule akses
        </h2>
        <p className="text-xs text-fg-muted">
          Rule bukan perubahan skema, jadi tetap boleh diedit dari admin UI di semua mode. Setiap perubahan dicatat di <span className="font-mono">_logs</span>.
        </p>
        <Toggle
          id="warn-drift"
          label="Peringatkan drift rule saat startup"
          description="Bandingkan rule di database dengan file migrasi terakhir; perbedaan dilaporkan sebagai peringatan, bukan error."
          checked={settings.warnRuleDrift}
          onChange={(v) => apply({ ...settings, warnRuleDrift: v })}
        />
      </section>

      {/* Lokasi folder */}
      <section aria-labelledby="dir-title" className="rounded-lg border border-border bg-surface p-4">
        <h2 id="dir-title" className="flex items-center gap-1.5 text-sm font-semibold">
          <FileCode2 className="size-4 text-fg-muted" aria-hidden="true" />
          Folder migrasi
        </h2>
        <p className="mt-1 font-mono text-[13px]">{settings.migrationsDir}</p>
        <p className="mt-1 text-xs text-fg-muted">
          Diatur dengan flag <span className="font-mono">--migrations-dir</span> pada <span className="font-mono">kancil serve</span> dan{" "}
          <span className="font-mono">kancil migrate</span>. Folder ini wajib ikut ter-deploy (mis. di-copy ke image Docker).
        </p>
      </section>

      <Dialog open={confirmAllow} onClose={() => setConfirmAllow(false)} labelledBy="allow-prod-title" className="max-w-md">
        {confirmAllow && (
          <>
            <DialogHeader id="allow-prod-title" title="Buka perubahan skema di production?" onClose={() => setConfirmAllow(false)} />
            <DialogBody>
              <ul className="list-disc space-y-1.5 pl-4 text-[13px] text-fg-muted">
                <li>Perubahan langsung mengubah tabel produksi, tanpa file migrasi yang di-review.</li>
                <li>Instance lain dan repositori bisa tertinggal; jalankan <span className="font-mono">kancil migrate snapshot</span> sesudahnya.</li>
                <li>Menghapus field atau collection menghapus data secara permanen.</li>
              </ul>
            </DialogBody>
            <DialogFooter>
              <Button onClick={() => setConfirmAllow(false)}>Batal</Button>
              <Button
                variant="danger"
                onClick={() => {
                  apply({ ...settings, allowSchemaChangesInProduction: true, allowedBy: actor, allowedAt: new Date().toISOString() });
                  setConfirmAllow(false);
                }}
              >
                Ya, izinkan
              </Button>
            </DialogFooter>
          </>
        )}
      </Dialog>
    </div>
  );
}
