import { useEffect, useMemo, useState } from "react";
import { CheckCircle2, KeyRound } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { CopyButton } from "@/components/CopyButton";
import { Field, LoadFailed, LoadingBlock, Panel, SaveBar } from "@/components/settings/shared";
import { isApiError } from "@/lib/http";
import { fetchOAuthSettings, saveOAuthSettings, type OAuthPatch, type OAuthProvider, type OAuthSettings } from "@/lib/settingsApi";
import { useQuery } from "@/lib/useApi";

interface ProviderDraft {
  enabled: boolean;
  clientId: string;
  /** Kosong = tetap memakai secret tersimpan. */
  clientSecret: string;
}

type Draft = Record<string, ProviderDraft>;

const toDraft = (s: OAuthSettings): Draft => Object.fromEntries(s.providers.map((p) => [p.name, { enabled: p.enabled, clientId: p.clientId, clientSecret: "" }]));

function toPatch(d: Draft, base: Draft): OAuthPatch {
  const p: OAuthPatch = {};
  for (const [name, v] of Object.entries(d)) {
    const b = base[name];
    const one: OAuthPatch[string] = {};
    if (v.enabled !== b.enabled) one.enabled = v.enabled;
    if (v.clientId !== b.clientId) one.clientId = v.clientId;
    if (v.clientSecret !== "") one.clientSecret = v.clientSecret;
    if (Object.keys(one).length > 0) p[name] = one;
  }
  return p;
}

export function OAuthSettingsForm({ onNotice }: { onNotice: (m: string) => void }) {
  const q = useQuery((signal) => fetchOAuthSettings(signal), []);
  if (!q.data) return q.error ? <LoadFailed what="Pengaturan OAuth2" error={q.error} onRetry={q.reload} /> : <LoadingBlock label="Memuat pengaturan OAuth2…" />;
  return (
    <Form
      saved={q.data}
      onSaved={(s) => {
        q.setData(s);
        onNotice("Pengaturan OAuth2 disimpan.");
      }}
    />
  );
}

function Form({ saved, onSaved }: { saved: OAuthSettings; onSaved: (s: OAuthSettings) => void }) {
  const base = useMemo(() => toDraft(saved), [saved]);
  const [d, setD] = useState<Draft>(base);
  const [saving, setSaving] = useState(false);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [failure, setFailure] = useState<string | null>(null);
  const [justSaved, setJustSaved] = useState(false);
  useEffect(() => setD(base), [base]);

  const patch = toPatch(d, base);
  const dirty = Object.keys(patch).length > 0;
  const set = (name: string, p: Partial<ProviderDraft>) => {
    setD((cur) => ({ ...cur, [name]: { ...cur[name], ...p } }));
    setErrors(({ [name]: _drop, ...rest }) => rest);
    setFailure(null);
    setJustSaved(false);
  };

  async function save() {
    if (saving || !dirty) return;
    setSaving(true);
    setErrors({});
    setFailure(null);
    try {
      const next = await saveOAuthSettings(patch);
      setJustSaved(true);
      onSaved(next);
    } catch (e) {
      if (isApiError(e) && Object.keys(e.fieldErrors).length > 0) {
        setErrors(e.fieldErrors);
        setFailure("Server menolak isian. Perbaiki provider yang ditandai.");
      } else setFailure(e instanceof Error ? e.message : "Pengaturan belum tersimpan.");
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="space-y-4">
      <Panel id="set-oauth-redirect" title="Alamat redirect" description="Daftarkan alamat ini sebagai Authorized redirect URI di konsol tiap provider.">
        <div className="flex items-center gap-2 rounded-md bg-sidebar px-3 py-2">
          <code className="min-w-0 flex-1 truncate font-mono text-xs text-sidebar-text">{saved.redirectUrl}</code>
          <CopyButton text={saved.redirectUrl} className="shrink-0" />
        </div>
      </Panel>
      {saved.providers.map((p) => (
        <ProviderPanel key={p.name} provider={p} draft={d[p.name] ?? { enabled: false, clientId: "", clientSecret: "" }} error={errors[p.name]} disabled={saving} onChange={(patch) => set(p.name, patch)} />
      ))}
      <div className="rounded-lg border border-border bg-surface p-4">
        <SaveBar dirty={dirty} saving={saving} failure={failure} savedAt={justSaved} onSave={() => void save()} onReset={() => { setD(base); setErrors({}); setFailure(null); }} />
      </div>
    </div>
  );
}

function ProviderPanel({ provider: p, draft, error, disabled, onChange }: { provider: OAuthProvider; draft: ProviderDraft; error?: string; disabled: boolean; onChange: (p: Partial<ProviderDraft>) => void }) {
  return (
    <Panel id={`set-oauth-${p.name}`} title={p.label} description={undefined}>
      <div className="flex flex-wrap items-center gap-3">
        <Switch checked={draft.enabled} onCheckedChange={(on) => onChange({ enabled: on })} disabled={disabled} aria-label={`Aktifkan ${p.label}`} />
        <span className="text-[13px]">{draft.enabled ? "Aktif di halaman login" : "Nonaktif"}</span>
        {p.configured ? (
          <Badge tone="primary">
            <CheckCircle2 className="size-3" aria-hidden="true" />
            Lengkap
          </Badge>
        ) : (
          <Badge tone="neutral">Belum lengkap</Badge>
        )}
      </div>
      {error && (
        <p role="alert" className="text-xs text-danger">
          {error}
        </p>
      )}
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Client ID">{(id) => <Input id={id} value={draft.clientId} onChange={(e) => onChange({ clientId: e.target.value })} disabled={disabled} autoComplete="off" spellCheck={false} className="font-mono" />}</Field>
        <Field label="Client secret" hint={p.hasSecret ? "Sudah tersimpan. Kosongkan untuk tetap memakainya; isi untuk menggantinya." : "Belum diisi."}>
          {(id, db) => (
            <div className="relative">
              <Input id={id} aria-describedby={db} type="password" value={draft.clientSecret} onChange={(e) => onChange({ clientSecret: e.target.value })} disabled={disabled} autoComplete="new-password" spellCheck={false} placeholder={p.hasSecret ? "•••••••• (tersimpan)" : ""} className="pr-9 font-mono" />
              <KeyRound className="pointer-events-none absolute top-1/2 right-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
            </div>
          )}
        </Field>
      </div>
    </Panel>
  );
}
