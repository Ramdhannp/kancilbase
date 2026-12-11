import { useEffect, useState } from "react";
import { Input } from "@/components/ui/input";
import { Field, LoadFailed, LoadingBlock, Panel, SaveBar } from "@/components/settings/shared";
import { isApiError } from "@/lib/http";
import { fetchLogSettings, saveLogSettings, type LogSettings } from "@/lib/settingsApi";
import { useQuery } from "@/lib/useApi";

export function LogSettingsForm({ onNotice }: { onNotice: (m: string) => void }) {
  const q = useQuery((signal) => fetchLogSettings(signal), []);
  if (!q.data) return q.error ? <LoadFailed what="Pengaturan log" error={q.error} onRetry={q.reload} /> : <LoadingBlock label="Memuat pengaturan log…" />;
  return (
    <Form
      saved={q.data}
      onSaved={(s) => {
        q.setData(s);
        onNotice(s.retentionDays === 0 ? "Log disimpan selamanya." : `Log disimpan ${s.retentionDays} hari.`);
      }}
    />
  );
}

function Form({ saved, onSaved }: { saved: LogSettings; onSaved: (s: LogSettings) => void }) {
  const [days, setDays] = useState(String(saved.retentionDays));
  const [error, setError] = useState<string | undefined>();
  const [failure, setFailure] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);
  useEffect(() => setDays(String(saved.retentionDays)), [saved.retentionDays]);
  const dirty = days.trim() !== String(saved.retentionDays);

  async function save() {
    if (saving || !dirty) return;
    const v = days.trim();
    if (!/^\d+$/.test(v)) {
      setError("Isi bilangan bulat: 0 untuk selamanya atau jumlah hari.");
      return;
    }
    setSaving(true);
    setError(undefined);
    setFailure(null);
    try {
      const next = await saveLogSettings(Number(v));
      setJustSaved(true);
      onSaved(next);
    } catch (e) {
      if (isApiError(e) && e.fieldErrors.retentionDays) setError(e.fieldErrors.retentionDays);
      else setFailure(e instanceof Error ? e.message : "Pengaturan belum tersimpan.");
    } finally {
      setSaving(false);
    }
  }

  return (
    <Panel id="set-logs" title="Retensi log" description="Job pembersihan menghapus baris log yang lebih tua dari batas ini. Aksi admin dan peringatan keamanan ikut terhapus.">
      <Field label="Simpan log selama (hari)" error={error} hint={`0 = simpan selamanya; selain itu ${saved.min}–${saved.max} hari. Bawaan ${saved.default} hari.`}>
        {(id, db) => (
          <Input
            id={id}
            aria-describedby={db}
            aria-invalid={error ? true : undefined}
            inputMode="numeric"
            value={days}
            onChange={(e) => {
              setDays(e.target.value);
              setError(undefined);
              setJustSaved(false);
            }}
            disabled={saving}
            className="max-w-40 font-mono"
          />
        )}
      </Field>
      <SaveBar dirty={dirty} saving={saving} failure={failure} savedAt={justSaved} onSave={() => void save()} onReset={() => { setDays(String(saved.retentionDays)); setError(undefined); setFailure(null); }} />
    </Panel>
  );
}
