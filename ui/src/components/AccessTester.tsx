import { useMemo, useState } from "react";
import { CheckCircle2, FlaskConical, XCircle } from "lucide-react";
import type { Collection, CollectionRecord, RuleOperation, Rules } from "@/data/types";
import { StatusBadge } from "@/components/ApiParts";
import { evalRule, parseRule, RuleSyntaxError, usesAuth, type EvalContext } from "@/lib/ruleEval";
import { recordLabel } from "@/lib/records";
import { cn } from "@/lib/utils";

interface Step {
  label: string;
  ok: boolean;
  detail?: string;
}

export interface Verdict {
  status: number;
  summary: string;
  steps: Step[];
}

type Caller = { kind: "anon" } | { kind: "superuser" } | { kind: "user"; record: CollectionRecord };

const OK_STATUS: Record<RuleOperation, number> = { list: 200, view: 200, create: 200, update: 200, delete: 204 };

function check(rule: string | null, ctx: EvalContext, label: string): { pass: boolean; step: Step; needsLogin: boolean } {
  if (rule === null) return { pass: false, needsLogin: false, step: { label, ok: false, detail: "rule kosong — hanya superuser" } };
  try {
    const ast = parseRule(rule);
    const pass = evalRule(ast, ctx);
    return { pass, needsLogin: !pass && !ctx.auth && usesAuth(ast), step: { label, ok: pass, detail: rule } };
  } catch (e) {
    const msg = e instanceof RuleSyntaxError ? e.message : String(e);
    return { pass: false, needsLogin: false, step: { label, ok: false, detail: `rule tidak valid: ${msg}` } };
  }
}

/** Meniru keputusan server (PRD 2.3) untuk satu request. */
export function simulate(
  collections: Collection[],
  collection: Collection,
  rules: Rules,
  op: RuleOperation,
  caller: Caller,
  record: CollectionRecord | null,
  body: Record<string, unknown>,
): Verdict {
  if (caller.kind === "superuser") {
    return { status: OK_STATUS[op], summary: "Superuser melewati semua rule.", steps: [{ label: "Sesi superuser", ok: true }] };
  }
  const auth = caller.kind === "user" ? caller.record : null;
  const base = { collections, collection, auth, body };
  const steps: Step[] = [{ label: auth ? `Login sebagai ${recordLabel(auth)}` : "Tanpa token", ok: true }];

  if (op === "list") {
    const total = collection.records.length;
    if (rules.list === null) {
      steps.push({ label: "rule list", ok: false, detail: "rule kosong — hanya superuser" });
      return { status: 200, summary: `0 dari ${total} record terlihat (rule terkunci, list tetap 200).`, steps };
    }
    let pass = 0;
    let firstErr: Step | null = null;
    let needsLogin = false;
    for (const r of collection.records) {
      const c = check(rules.list, { ...base, record: r }, "rule list");
      if (c.pass) pass++;
      needsLogin ||= c.needsLogin;
      if (!c.pass && c.step.detail?.startsWith("rule tidak valid")) firstErr = c.step;
    }
    if (firstErr) {
      steps.push(firstErr);
      return { status: 400, summary: "Rule list tidak valid.", steps };
    }
    if (needsLogin && pass === 0) {
      steps.push({ label: "Pre-check: harus login", ok: false, detail: rules.list });
      return { status: 401, summary: "Rule butuh pengguna yang login.", steps };
    }
    steps.push({ label: "rule list per baris", ok: pass > 0, detail: `${pass} dari ${total} baris lolos` });
    return { status: 200, summary: `${pass} dari ${total} record terlihat; sisanya tersaring diam-diam.`, steps };
  }

  if (op === "create") {
    const c = check(rules.create, { ...base, record: body as CollectionRecord }, "rule create (pada data baru)");
    steps.push(c.step);
    if (c.needsLogin) return { status: 401, summary: "Rule butuh pengguna yang login.", steps };
    return c.pass ? { status: 200, summary: "Record dibuat.", steps } : { status: 403, summary: "Rule create menolak; transaksi di-rollback.", steps };
  }

  if (!record) return { status: 404, summary: "Record tidak ada.", steps };
  const view = check(rules.view, { ...base, record }, "rule view");
  if (op === "view") {
    steps.push(view.step);
    if (view.needsLogin) return { status: 401, summary: "Rule butuh pengguna yang login.", steps };
    if (!view.pass) return { status: 404, summary: "Tidak lolos rule view, jadi dibalas 404 supaya keberadaan record tidak bocor.", steps };
    return { status: 200, summary: "Record boleh dilihat.", steps };
  }

  // update/delete: rule operasi dinilai dulu (WHERE id = $1 AND rule); view hanya
  // menentukan jenis penolakan — sama dengan server.
  const c = check(rules[op], { ...base, record }, `rule ${op}${op === "update" ? " (pada data sebelum diubah)" : ""}`);
  steps.push(c.step);
  if (c.needsLogin) return { status: 401, summary: "Rule butuh pengguna yang login.", steps };
  if (c.pass) return { status: OK_STATUS[op], summary: op === "update" ? "Record diperbarui." : "Record dihapus.", steps };
  steps.push(view.step);
  if (!view.pass) return { status: 404, summary: `Tidak lolos rule ${op} dan rule view, jadi dibalas 404 supaya keberadaan record tidak bocor.`, steps };
  return { status: 403, summary: `Record terlihat, tapi rule ${op} menolak.`, steps };
}

interface AccessTesterProps {
  collection: Collection;
  collections: Collection[];
  rules: Rules;
  dirty: boolean;
}

export function AccessTester({ collection, collections, rules, dirty }: AccessTesterProps) {
  const users = collections.find((c) => c.name === "users")?.records ?? [];
  const [callerId, setCallerId] = useState<string>(users[0] ? `user:${users[0].id}` : "anon");
  const [op, setOp] = useState<RuleOperation>("view");
  const [recordId, setRecordId] = useState(collection.records[0]?.id ?? "");

  const caller: Caller =
    callerId === "anon"
      ? { kind: "anon" }
      : callerId === "superuser"
        ? { kind: "superuser" }
        : { kind: "user", record: users.find((u) => `user:${u.id}` === callerId) ?? users[0] };

  // Body create: relation ke pengguna diisi id pemanggil, supaya rule pemilik bisa diuji.
  const body = useMemo(() => {
    const out: Record<string, unknown> = {};
    for (const f of collection.fields) {
      if (f.type === "relation" && f.relationTo === "users" && caller.kind === "user") out[f.name] = caller.record.id;
    }
    return out;
  }, [collection, caller]);

  const record = collection.records.find((r) => r.id === recordId) ?? null;
  const verdict = simulate(collections, collection, rules, op, caller, record, body);
  const selectClass = "h-8 w-full rounded-md border border-border bg-surface px-2 text-[13px]";
  const ownerFieldName = collection.fields.find((f) => f.type === "relation" && f.relationTo === "users")?.name;

  return (
    <section aria-labelledby="tester-title" className="rounded-lg border border-border bg-surface">
      <header className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-3">
        <FlaskConical className="size-4 text-fg-muted" aria-hidden="true" />
        <h3 id="tester-title" className="text-sm font-semibold">
          Uji akses
        </h3>
        <span className="text-xs text-fg-muted">{dirty ? "memakai rule yang belum disimpan" : "memakai rule tersimpan"} · data tiruan</span>
      </header>
      <div className="grid gap-3 p-4 sm:grid-cols-3">
        <div>
          <label htmlFor="tester-caller" className="mb-1 block text-xs font-medium text-fg-muted">
            Pemanggil
          </label>
          <select id="tester-caller" value={callerId} onChange={(e) => setCallerId(e.target.value)} className={selectClass}>
            <option value="anon">Anonim (tanpa token)</option>
            <option value="superuser">Superuser</option>
            {users.length > 0 && (
              <optgroup label="Pengguna">
                {users.map((u) => (
                  <option key={u.id} value={`user:${u.id}`}>
                    {recordLabel(u)}
                  </option>
                ))}
              </optgroup>
            )}
          </select>
        </div>
        <div>
          <label htmlFor="tester-op" className="mb-1 block text-xs font-medium text-fg-muted">
            Operasi
          </label>
          <select id="tester-op" value={op} onChange={(e) => setOp(e.target.value as RuleOperation)} className={cn(selectClass, "font-mono")}>
            {(["list", "view", "create", "update", "delete"] as const).map((o) => (
              <option key={o}>{o}</option>
            ))}
          </select>
        </div>
        <div>
          <label htmlFor="tester-record" className="mb-1 block text-xs font-medium text-fg-muted">
            Record
          </label>
          <select
            id="tester-record"
            value={recordId}
            onChange={(e) => setRecordId(e.target.value)}
            disabled={op === "list" || op === "create" || collection.records.length === 0}
            className={cn(selectClass, "disabled:opacity-50")}
          >
            {op === "list" || op === "create" ? (
              <option>{op === "list" ? "semua record" : "record baru"}</option>
            ) : (
              collection.records.map((r) => {
                const ownedBy = ownerFieldName && caller.kind === "user" && r[ownerFieldName] === caller.record.id;
                return (
                  <option key={r.id} value={r.id}>
                    {recordLabel(r)}
                    {ownedBy ? " (milik pemanggil)" : ""}
                  </option>
                );
              })
            )}
          </select>
        </div>
      </div>

      <div className="border-t border-border px-4 py-3" aria-live="polite">
        <p className="flex flex-wrap items-center gap-2">
          <StatusBadge code={verdict.status} size="lg" />
          <span className="text-[13px]">{verdict.summary}</span>
        </p>
        <ol className="mt-2 space-y-1">
          {verdict.steps.map((s, i) => (
            <li key={i} className="flex gap-2 text-xs">
              {s.ok ? (
                <CheckCircle2 className="mt-px size-3.5 shrink-0 text-primary" aria-label="lolos" />
              ) : (
                <XCircle className="mt-px size-3.5 shrink-0 text-danger" aria-label="gagal" />
              )}
              <span className="font-medium">{s.label}</span>
              {s.detail && <code className="min-w-0 font-mono break-all text-fg-muted">{s.detail}</code>}
            </li>
          ))}
        </ol>
        {op === "create" && Object.keys(body).length > 0 && (
          <p className="mt-2 text-xs text-fg-muted">
            Data baru diuji dengan <code className="font-mono">{JSON.stringify(body)}</code>.
          </p>
        )}
      </div>
    </section>
  );
}
