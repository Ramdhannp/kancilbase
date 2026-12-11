import { useEffect, useState } from "react";
import { BookOpen, Globe, Lock, LogIn, RotateCcw, Save, ShieldCheck, UserCheck } from "lucide-react";
import type { Collection, RuleLogEntry, RuleOperation, Rules } from "@/data/types";
import { AccessTester } from "@/components/AccessTester";
import { RuleLog } from "@/components/RuleLog";
import { StatusBadge } from "@/components/ApiParts";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogFooter, DialogHeader } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { caretExcerpt, type RuleCheck } from "@/lib/ruleCheck";
import { saveRules, validateRules } from "@/lib/rulesApi";
import { schemaErrorMessage } from "@/lib/schemaApi";

/** Error (memblokir simpan) dan peringatan untuk satu rule. */
function RuleProblems({ id, rule, check }: { id?: string; rule: string | null; check: RuleCheck }) {
  if (!check.error && check.warnings.length === 0) return null;
  return (
    <div id={id} className="space-y-1">
      {check.error && (
        <div role="alert" className="rounded-sm bg-danger-soft px-2 py-1.5 text-xs text-danger">
          <p className="font-medium">
            {check.error.message}
            {check.error.pos !== undefined && <span className="ml-1 font-normal opacity-75">(karakter {check.error.pos + 1})</span>}
          </p>
          {check.error.pos !== undefined && rule && (
            <pre className="mt-1 overflow-x-auto font-mono text-[11px] leading-snug">
              {(() => {
                const { line, caret } = caretExcerpt(rule, check.error.pos);
                return `${line}\n${caret}`;
              })()}
            </pre>
          )}
        </div>
      )}
      {check.warnings.map((w) => (
        <p key={w.message} className="rounded-sm bg-accent-soft px-2 py-1 text-xs text-accent">
          {w.message}
        </p>
      ))}
    </div>
  );
}

export const OPERATIONS: { op: RuleOperation; label: string; hint: string }[] = [
  { op: "list", label: "List", hint: "Gagal → 200, baris yang tidak lolos tersaring diam-diam" },
  { op: "view", label: "View", hint: "Gagal → 404, keberadaan record tidak bocor" },
  { op: "create", label: "Create", hint: "Gagal → 403 dan transaksi di-rollback" },
  { op: "update", label: "Update", hint: "Dinilai pada data sebelum diubah. Tanpa view → 404, ditolak → 403" },
  { op: "delete", label: "Delete", hint: "Tanpa view → 404, ditolak → 403" },
];

type Mode = "locked" | "public" | "login" | "owner" | "custom";

const LOGIN_RULE = '@request.auth.id != ""';

/** Field yang menunjuk pemilik record: relation ke collection auth, atau id untuk collection auth sendiri. */
export function ownerField(c: Collection, collections: Collection[]): string | null {
  if (c.type === "auth") return "id";
  const authNames = new Set(collections.filter((x) => x.type === "auth").map((x) => x.name));
  return c.fields.find((f) => f.type === "relation" && f.relationTo && authNames.has(f.relationTo))?.name ?? null;
}

function modeOf(rule: string | null, owner: string | null): Mode {
  if (rule === null) return "locked";
  const r = rule.trim();
  if (r === "@public") return "public";
  if (/^@request\.auth\.id\s*!=\s*""$/.test(r)) return "login";
  if (owner && new RegExp(`^(@request\\.auth\\.id\\s*=\\s*${owner}|${owner}\\s*=\\s*@request\\.auth\\.id)$`).test(r)) return "owner";
  return "custom";
}

const MODES: { id: Mode; label: string; icon: typeof Lock }[] = [
  { id: "locked", label: "Terkunci", icon: Lock },
  { id: "public", label: "Publik", icon: Globe },
  { id: "login", label: "Harus login", icon: LogIn },
  { id: "owner", label: "Pemilik", icon: UserCheck },
  { id: "custom", label: "Kustom", icon: ShieldCheck },
];

const VARIABLES = [
  { name: "@request.auth.id", text: "id pengguna yang login (kosong bila anonim)" },
  { name: "@request.auth.<field>", text: "field lain milik pengguna yang login" },
  { name: "@request.body.<field>", text: "nilai baru yang dikirim (create/update)" },
  { name: "@request.query.<param>", text: "parameter query URL" },
  { name: "@now", text: "waktu sekarang; bisa @now-7d" },
  { name: "@todayStart", text: "awal hari ini" },
  { name: "@public", text: "siapa pun boleh (gula sintaks untuk TRUE)" },
];

const OPERATORS = ["=", "!=", ">", ">=", "<", "<=", "~", "!~", "?=", "&&", "||", "( )"];

interface RulesEditorProps {
  collection: Collection;
  collections: Collection[];
  logs: RuleLogEntry[];
  env: "dev" | "production";
  /** Rule tersimpan di server: collection terbaru; induk memuat ulang riwayat. */
  onSaved: (c: Collection) => void;
  onNotice: (msg: string) => void;
}

const NO_CHECK: RuleCheck = { error: null, warnings: [] };

export function RulesEditor({ collection, collections, logs, env, onSaved, onNotice }: RulesEditorProps) {
  const [draft, setDraft] = useState<Rules>(collection.rules);
  // Teks kustom diingat per operasi supaya tidak hilang saat berpindah mode.
  const [customText, setCustomText] = useState<Record<RuleOperation, string>>(() => {
    const out = {} as Record<RuleOperation, string>;
    for (const { op } of OPERATIONS) out[op] = collection.rules[op] ?? "";
    return out;
  });
  const [confirming, setConfirming] = useState(false);
  const [reason, setReason] = useState("");
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<string | null>(null);
  // Mode "Kustom" yang dipilih eksplisit tetap kustom walau teksnya kebetulan sama dengan preset.
  const [forcedCustom, setForcedCustom] = useState<Partial<Record<RuleOperation, boolean>>>({});
  const owner = ownerField(collection, collections);
  // Ringkas: empat isian (baca = list + view). Lengkap: lima kartu terpisah.
  const [layout, setLayout] = useState<"ringkas" | "lengkap">(() =>
    (collection.rules.list ?? null) === (collection.rules.view ?? null) ? "ringkas" : "lengkap",
  );

  const changed = OPERATIONS.filter(({ op }) => (draft[op] ?? null) !== (collection.rules[op] ?? null));
  // Validasi di server (debounce): sintaks, field/relasi yang dirujuk, dan peringatan, lengkap dengan posisi galat.
  const draftKey = JSON.stringify(OPERATIONS.map(({ op }) => draft[op] ?? null));
  const [checked, setChecked] = useState<{ key: string; checks: Partial<Record<RuleOperation, RuleCheck>>; failed?: string }>({ key: "", checks: {} });
  useEffect(() => {
    const rules: Partial<Record<RuleOperation, string | null>> = {};
    for (const { op } of OPERATIONS) if ((draft[op] ?? "").trim() !== "") rules[op] = draft[op];
    if (Object.keys(rules).length === 0) {
      setChecked({ key: draftKey, checks: {} });
      return;
    }
    const ctrl = new AbortController();
    const t = window.setTimeout(() => {
      validateRules(collection.id, rules, ctrl.signal).then(
        (checks) => !ctrl.signal.aborted && setChecked({ key: draftKey, checks }),
        (e: unknown) => {
          if (ctrl.signal.aborted || (e instanceof DOMException && e.name === "AbortError")) return;
          setChecked({ key: draftKey, checks: {}, failed: schemaErrorMessage(e) });
        },
      );
    }, 400);
    return () => {
      window.clearTimeout(t);
      ctrl.abort();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [draftKey, collection.id]);
  const checking = checked.key !== draftKey;
  const checks = Object.fromEntries(OPERATIONS.map(({ op }) => [op, checked.checks[op] ?? NO_CHECK])) as Record<RuleOperation, RuleCheck>;
  const invalid = OPERATIONS.filter(({ op }) => checks[op].error);

  function setMode(op: RuleOperation, mode: Mode) {
    const value: string | null =
      mode === "locked"
        ? null
        : mode === "public"
          ? "@public"
          : mode === "login"
            ? LOGIN_RULE
            : mode === "owner"
              ? `@request.auth.id = ${owner}`
              : customText[op].trim() || draft[op] || LOGIN_RULE;
    setDraft((d) => ({ ...d, [op]: value }));
    setForcedCustom((f) => ({ ...f, [op]: mode === "custom" }));
    if (mode === "custom") setCustomText((t) => ({ ...t, [op]: value ?? "" }));
  }

  function setCustom(op: RuleOperation, text: string) {
    setCustomText((t) => ({ ...t, [op]: text }));
    // Teks kosong berarti kembali terkunci (rule kosong = hanya superuser).
    setDraft((d) => ({ ...d, [op]: text.trim() === "" ? null : text }));
  }

  function reset() {
    setDraft(collection.rules);
    const out = {} as Record<RuleOperation, string>;
    for (const { op } of OPERATIONS) out[op] = collection.rules[op] ?? "";
    setCustomText(out);
    setForcedCustom({});
  }

  async function save() {
    if (saving) return;
    const rules: Partial<Record<RuleOperation, string | null>> = {};
    for (const { op } of changed) {
      const v = draft[op];
      rules[op] = typeof v === "string" ? (v.trim() === "" ? null : v.trim()) : null;
    }
    setSaving(true);
    setSaveError(null);
    try {
      const res = await saveRules(collection.id, rules, reason);
      setReason("");
      setConfirming(false);
      onSaved(res.collection);
      setDraft(res.collection.rules);
      onNotice(`${changed.length} rule ${collection.name} disimpan.`);
    } catch (e) {
      setSaveError(schemaErrorMessage(e));
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="min-h-0 flex-1 overflow-auto">
      {/* Bar aksi */}
      <div className="sticky top-0 z-10 flex flex-wrap items-center gap-2 border-b border-border bg-bg/95 px-4 py-2.5 backdrop-blur">
        <p className="text-[13px] text-fg-muted">
          {invalid.length ? (
            <span className="font-medium text-danger">
              {invalid.length} rule tidak valid ({invalid.map((o) => o.op).join(", ")}) — perbaiki dulu sebelum menyimpan
            </span>
          ) : changed.length ? (
            <>
              <span className="font-medium text-accent">{changed.length} rule berubah</span> — belum disimpan
            </>
          ) : (
            "Rule kosong = hanya superuser. Belum login atau token tidak valid selalu dibalas 401."
          )}
        </p>
        <div className="ml-auto flex gap-2">
          <Button onClick={reset} disabled={!changed.length}>
            <RotateCcw aria-hidden="true" />
            Batalkan
          </Button>
          <Button variant="primary" onClick={() => setConfirming(true)} disabled={!changed.length || invalid.length > 0 || checking}>
            <Save aria-hidden="true" />
            Simpan rule
          </Button>
        </div>
      </div>

      {checked.failed && !checking && (
        <p role="alert" className="mx-4 mt-3 rounded-md bg-danger-soft px-3 py-2 text-xs text-danger">
          Validasi rule di server gagal: {checked.failed}
        </p>
      )}
      <div className="grid gap-4 p-4 xl:grid-cols-[1fr_18rem]">
        <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <div className="inline-flex rounded-md border border-border bg-surface p-0.5 text-xs" role="group" aria-label="Tampilan form rule">
              {(["ringkas", "lengkap"] as const).map((l) => (
                <button
                  key={l}
                  type="button"
                  aria-pressed={layout === l}
                  onClick={() => setLayout(l)}
                  className={cn("rounded-sm px-2.5 py-1", layout === l ? "bg-sidebar text-white" : "text-fg-muted hover:text-fg")}
                >
                  {l === "ringkas" ? "Ringkas · 4 isian" : "Lengkap · per operasi"}
                </button>
              ))}
            </div>
            <p className="text-xs text-fg-muted">
              {layout === "ringkas" ? "Rule baca dipakai untuk list sekaligus view." : "Atur list dan view secara terpisah."}
            </p>
          </div>

          {layout === "ringkas" && (
            <RuleForm
              draft={draft}
              saved={collection.rules}
              owner={owner}
              checks={checks}
              onChange={(op, value) => {
                setCustomText((t) => ({ ...t, [op]: value ?? "" }));
                setForcedCustom((f) => ({ ...f, [op]: false }));
                setDraft((d) => (op === "list" ? { ...d, list: value, view: value } : { ...d, [op]: value }));
              }}
            />
          )}

          {layout === "lengkap" && OPERATIONS.map(({ op, label, hint }) => {
            const rule = draft[op];
            const mode = forcedCustom[op] ? "custom" : modeOf(rule, owner);
            const dirty = (rule ?? null) !== (collection.rules[op] ?? null);
            return (
              <article
                key={op}
                aria-labelledby={`rule-${op}-title`}
                className={cn("rounded-lg border bg-surface p-4", dirty ? "border-accent/50 shadow-[inset_3px_0_0_var(--color-accent)]" : "border-border")}
              >
                <header className="flex flex-wrap items-center gap-2">
                  <h3 id={`rule-${op}-title`} className="text-sm font-semibold">
                    {label}
                  </h3>
                  <span className="font-mono text-[11px] text-fg-muted">{op}Rule</span>
                  {dirty && <Badge tone="accent">diubah</Badge>}
                  <p className="w-full text-xs text-fg-muted sm:ml-auto sm:w-auto">{hint}</p>
                </header>
                <div className="mt-2">
                  <RuleOutcomes op={op} rule={rule} />
                </div>

                <div role="radiogroup" aria-label={`Akses ${label}`} className="mt-3 flex flex-wrap gap-1.5">
                  {MODES.map((m) => {
                    const disabled = m.id === "owner" && !owner;
                    return (
                      <label
                        key={m.id}
                        title={disabled ? "Collection ini tidak punya relation ke collection auth" : undefined}
                        className={cn(
                          "inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1.5 text-[13px] transition-colors has-focus-visible:outline-2 has-focus-visible:outline-primary",
                          mode === m.id ? "border-primary bg-primary-soft font-medium text-primary" : "border-border text-fg-muted hover:text-fg",
                          disabled ? "cursor-not-allowed opacity-50" : "cursor-pointer",
                        )}
                      >
                        <input
                          type="radio"
                          name={`mode-${op}`}
                          className="sr-only"
                          checked={mode === m.id}
                          disabled={disabled}
                          onChange={() => setMode(op, m.id)}
                        />
                        <m.icon className="size-3.5" aria-hidden="true" />
                        {m.label}
                      </label>
                    );
                  })}
                </div>

                {mode === "custom" ? (
                  <div className="mt-3">
                    <label htmlFor={`rule-${op}`} className="sr-only">
                      Rule {label}
                    </label>
                    <textarea
                      id={`rule-${op}`}
                      value={customText[op]}
                      onChange={(e) => setCustom(op, e.target.value)}
                      rows={Math.max(2, customText[op].split("\n").length)}
                      spellCheck={false}
                      placeholder='@request.auth.id != "" && status = "published"'
                      aria-invalid={checks[op].error ? true : undefined}
                      aria-describedby={`rule-${op}-problems`}
                      className={cn(
                        "w-full rounded-md border bg-surface px-3 py-2 font-mono text-[13px] leading-relaxed focus-visible:border-primary focus-visible:outline-2 focus-visible:outline-primary-soft",
                        checks[op].error ? "border-danger" : "border-border",
                      )}
                    />
                    <RuleProblems id={`rule-${op}-problems`} rule={customText[op]} check={checks[op]} />
                    <p className="mt-1 text-xs text-fg-muted">Kosongkan untuk mengunci kembali (hanya superuser).</p>
                  </div>
                ) : (
                  <>
                    <code className="mt-3 block rounded-md bg-surface-muted px-3 py-2 font-mono text-xs break-all">
                      {rule ?? <span className="text-fg-muted italic">kosong — hanya superuser</span>}
                    </code>
                    <div className="mt-1.5">
                      <RuleProblems rule={rule} check={checks[op]} />
                    </div>
                  </>
                )}
              </article>
            );
          })}

          <AccessTester collection={collection} collections={collections} rules={draft} dirty={changed.length > 0} />

          <RuleLog
            entries={logs}
            historyHref={`#/rules/riwayat/${encodeURIComponent(collection.name)}`}
            onRestore={(op, rule) => {
              setDraft((d) => (layout === "ringkas" && (op === "list" || op === "view") && d.list === d.view ? { ...d, list: rule, view: rule } : { ...d, [op]: rule }));
              setCustomText((t) => ({ ...t, [op]: rule ?? "" }));
              setForcedCustom((f) => ({ ...f, [op]: false }));
              onNotice(`Rule ${op} dikembalikan ke draf — tekan Simpan rule untuk menerapkan.`);
            }}
          />
        </div>

        {/* Contekan sintaks */}
        <aside aria-labelledby="cheatsheet-title" className="space-y-4 self-start rounded-lg border border-border bg-surface p-4 xl:sticky xl:top-16">
          <h3 id="cheatsheet-title" className="flex items-center gap-1.5 text-sm font-semibold">
            <BookOpen className="size-4 text-fg-muted" aria-hidden="true" />
            Sintaks rule
          </h3>
          <div>
            <p className="mb-1.5 text-xs font-medium text-fg-muted">Variabel</p>
            <dl className="space-y-1.5">
              {VARIABLES.map((v) => (
                <div key={v.name}>
                  <dt className="font-mono text-xs text-info">{v.name}</dt>
                  <dd className="text-xs text-fg-muted">{v.text}</dd>
                </div>
              ))}
            </dl>
          </div>
          <div>
            <p className="mb-1.5 text-xs font-medium text-fg-muted">Operator</p>
            <div className="flex flex-wrap gap-1">
              {OPERATORS.map((o) => (
                <code key={o} className="rounded-sm bg-surface-muted px-1.5 py-0.5 font-mono text-xs">
                  {o}
                </code>
              ))}
            </div>
            <p className="mt-1.5 text-xs text-fg-muted">
              <code className="font-mono">~</code> mengandung, <code className="font-mono">?=</code> ada elemen yang cocok.
            </p>
          </div>
          <div>
            <p className="mb-1.5 text-xs font-medium text-fg-muted">Field {collection.name}</p>
            <div className="flex flex-wrap gap-1">
              {collection.fields
                .filter((f) => !f.hidden)
                .map((f) => (
                  <code key={f.name} className="rounded-sm bg-surface-muted px-1.5 py-0.5 font-mono text-xs" title={f.relationTo ? `→ ${f.relationTo}` : f.type}>
                    {f.name}
                    {f.relationTo && <span className="text-fg-muted">.*</span>}
                  </code>
                ))}
            </div>
            <p className="mt-1.5 text-xs text-fg-muted">
              Relasi bisa ditelusuri dengan titik, mis. <code className="font-mono">owner.name</code>.
            </p>
          </div>
        </aside>
      </div>

      <Dialog open={confirming} onClose={() => setConfirming(false)} labelledBy="save-rules-title" className="max-w-lg">
        {confirming && (
          <>
            <DialogHeader
              id="save-rules-title"
              title={`Simpan ${changed.length} rule?`}
              description={
                <>
                  Rule <span className="font-mono">{collection.name}</span> langsung berlaku untuk semua request berikutnya.
                </>
              }
              onClose={() => setConfirming(false)}
            />
            <DialogBody>
              <ul className="space-y-3">
                {changed.map(({ op, label }) => (
                  <li key={op} className="space-y-1">
                    <p className="text-xs font-semibold">{label}</p>
                    <code className="block rounded-sm bg-danger-soft px-2 py-1 font-mono text-xs break-all text-danger line-through decoration-danger/50">
                      {collection.rules[op] ?? "kosong — hanya superuser"}
                    </code>
                    <code className="block rounded-sm bg-primary-soft px-2 py-1 font-mono text-xs break-all text-primary">
                      {draft[op]?.trim() || "kosong — hanya superuser"}
                    </code>
                  </li>
                ))}
              </ul>
              <div className="mt-4 space-y-1.5">
                <label htmlFor="rules-reason" className="text-[13px] font-medium">
                  Alasan perubahan {env === "production" ? <span className="text-danger">(wajib di production)</span> : <span className="text-fg-muted">(opsional)</span>}
                </label>
                <textarea
                  id="rules-reason"
                  value={reason}
                  onChange={(e) => setReason(e.target.value)}
                  rows={2}
                  maxLength={500}
                  placeholder="mis. buka baca publik untuk halaman katalog"
                  className="w-full rounded-md border border-border bg-surface px-3 py-2 text-[13px]"
                />
              </div>
              {saveError && (
                <p role="alert" className="mt-3 rounded-md bg-danger-soft px-3 py-2 text-xs text-danger">
                  {saveError}
                </p>
              )}
              <p className="mt-4 text-xs text-fg-muted">
                Perubahan dicatat ke <span className="font-mono">_logs</span>. Di production, jalankan <span className="font-mono">kancil migrate snapshot</span>{" "}
                supaya file migrasi ikut terbarui.
              </p>
            </DialogBody>
            <DialogFooter>
              <Button onClick={() => setConfirming(false)}>Kembali</Button>
              <Button variant="primary" onClick={save} disabled={saving || (env === "production" && reason.trim() === "")}>
                <Save aria-hidden="true" />
                {saving ? "Menyimpan…" : "Simpan"}
              </Button>
            </DialogFooter>
          </>
        )}
      </Dialog>
    </div>
  );
}

// --- form ringkas: empat isian ---------------------------------------------------------

const FORM_ROWS: { op: RuleOperation; label: string; hint: string; ops: RuleOperation[] }[] = [
  { op: "list", label: "Baca", hint: "list & view — list gagal tetap 200 (tersaring), view gagal 404", ops: ["list", "view"] },
  { op: "create", label: "Buat", hint: "Gagal → 403 dan rollback", ops: ["create"] },
  { op: "update", label: "Ubah", hint: "Dinilai pada data sebelum diubah", ops: ["update"] },
  { op: "delete", label: "Hapus", hint: "Tanpa view → 404, ditolak → 403", ops: ["delete"] },
];

function RuleForm({
  draft,
  saved,
  owner,
  checks,
  onChange,
}: {
  draft: Rules;
  saved: Rules;
  owner: string | null;
  checks: Record<RuleOperation, RuleCheck>;
  onChange: (op: RuleOperation, value: string | null) => void;
}) {
  const presets: { label: string; value: string | null; icon: typeof Lock }[] = [
    { label: "Terkunci", value: null, icon: Lock },
    { label: "Publik", value: "@public", icon: Globe },
    { label: "Harus login", value: LOGIN_RULE, icon: LogIn },
    ...(owner ? [{ label: "Pemilik", value: `@request.auth.id = ${owner}`, icon: UserCheck }] : []),
  ];
  const splitRead = (draft.list ?? null) !== (draft.view ?? null);

  return (
    <form onSubmit={(e) => e.preventDefault()} className="divide-y divide-border rounded-lg border border-border bg-surface" aria-label="Rule akses">
      {FORM_ROWS.map(({ op, label, hint, ops }) => {
        const value = draft[op];
        const dirty = ops.some((o) => (draft[o] ?? null) !== (saved[o] ?? null));
        const access = modeOf(value, owner);
        return (
          <div key={op} className={cn("grid gap-2 p-4 sm:grid-cols-[8rem_1fr]", dirty && "shadow-[inset_3px_0_0_var(--color-accent)]")}>
            <div>
              <label htmlFor={`form-rule-${op}`} className="text-sm font-semibold">
                {label}
              </label>
              <p className="font-mono text-[11px] text-fg-muted">{ops.join(" + ")}</p>
            </div>
            <div className="min-w-0 space-y-1.5">
              <div className="relative">
                <input
                  id={`form-rule-${op}`}
                  value={value ?? ""}
                  onChange={(e) => onChange(op, e.target.value.trim() === "" ? null : e.target.value)}
                  placeholder="kosong — hanya superuser"
                  spellCheck={false}
                  aria-describedby={`form-rule-${op}-hint form-rule-${op}-problems`}
                  aria-invalid={checks[op].error ? true : undefined}
                  className={cn(
                    "h-9 w-full rounded-md border bg-surface pr-24 pl-3 font-mono text-[13px] placeholder:font-sans placeholder:text-fg-muted focus-visible:border-primary focus-visible:outline-2 focus-visible:outline-primary-soft",
                    checks[op].error ? "border-danger" : "border-border",
                  )}
                />
                <span className="pointer-events-none absolute top-1/2 right-2 -translate-y-1/2">
                  {dirty ? <Badge tone="accent">diubah</Badge> : <ModeBadge mode={access} />}
                </span>
              </div>
              <div className="flex flex-wrap items-center gap-1">
                {presets.map((p) => (
                  <button
                    key={p.label}
                    type="button"
                    onClick={() => onChange(op, p.value)}
                    aria-pressed={(value ?? null) === p.value}
                    className={cn(
                      "inline-flex items-center gap-1 rounded-sm px-1.5 py-0.5 text-xs",
                      (value ?? null) === p.value ? "bg-primary-soft font-medium text-primary" : "text-fg-muted hover:bg-surface-muted hover:text-fg",
                    )}
                  >
                    <p.icon className="size-3" aria-hidden="true" />
                    {p.label}
                  </button>
                ))}
                <span id={`form-rule-${op}-hint`} className="ml-auto text-[11px] text-fg-muted">
                  {hint}
                </span>
              </div>
              <RuleProblems id={`form-rule-${op}-problems`} rule={value} check={checks[op]} />
              <div className="space-y-1">
                {ops.map((o) => (
                  <RuleOutcomes key={o} op={o} rule={draft[o]} prefix={ops.length > 1 ? o : undefined} />
                ))}
              </div>
              {op === "list" && splitRead && (
                <p className="rounded-sm bg-accent-soft px-2 py-1 text-xs text-accent">
                  Rule view saat ini berbeda (<code className="font-mono">{draft.view ?? "kosong"}</code>). Mengisi kolom ini menyamakan keduanya; pakai tampilan
                  Lengkap untuk mengatur terpisah.
                </p>
              )}
            </div>
          </div>
        );
      })}
    </form>
  );
}

function ModeBadge({ mode }: { mode: Mode }) {
  const m = MODES.find((x) => x.id === mode)!;
  const tone = mode === "locked" ? "accent" : mode === "public" ? "primary" : "info";
  return (
    <Badge tone={tone}>
      <m.icon className="size-3" aria-hidden="true" />
      {m.label}
    </Badge>
  );
}

// --- badge status respons per operasi ----------------------------------------------------

const OUTCOMES: Record<RuleOperation, { when: string; code: number; note?: string }[]> = {
  list: [
    { when: "lolos", code: 200 },
    { when: "gagal", code: 200, note: "tersaring" },
  ],
  view: [
    { when: "lolos", code: 200 },
    { when: "gagal", code: 404 },
  ],
  create: [
    { when: "lolos", code: 200 },
    { when: "gagal", code: 403, note: "rollback" },
  ],
  update: [
    { when: "lolos", code: 200 },
    { when: "tanpa view", code: 404 },
    { when: "ditolak", code: 403 },
  ],
  delete: [
    { when: "lolos", code: 204 },
    { when: "tanpa view", code: 404 },
    { when: "ditolak", code: 403 },
  ],
};

/** Status yang akan diterima client untuk operasi ini; rule yang memakai @request.auth juga bisa 401. */
export function RuleOutcomes({ op, rule, prefix }: { op: RuleOperation; rule: string | null; prefix?: string }) {
  const needsLogin = rule !== null && rule.includes("@request.auth");
  return (
    <ul className="flex flex-wrap items-center gap-x-2.5 gap-y-1" aria-label={`Status respons ${op}`}>
      {prefix && <li className="font-mono text-[11px] text-fg-muted">{prefix}</li>}
      {rule === null && (
        <li className="flex items-center gap-1 text-[11px] text-fg-muted">
          bukan superuser
          <StatusBadge code={op === "list" ? 200 : op === "create" ? 403 : 404} note={op === "list" ? "kosong" : undefined} />
        </li>
      )}
      {rule !== null &&
        OUTCOMES[op].map((o) => (
          <li key={o.when} className="flex items-center gap-1 text-[11px] text-fg-muted">
            {o.when}
            <StatusBadge code={o.code} note={o.note} />
          </li>
        ))}
      {needsLogin && (
        <li className="flex items-center gap-1 text-[11px] text-fg-muted">
          belum login
          <StatusBadge code={401} />
        </li>
      )}
    </ul>
  );
}
