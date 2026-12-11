import { useMemo, useState } from "react";
import { CheckCircle2, FlaskConical, Loader2, XCircle } from "lucide-react";
import type { Collection, RuleOperation, Rules } from "@/data/types";
import { StatusBadge } from "@/components/ApiParts";
import { listSampleRecords, simulateAccess, type SimCaller } from "@/lib/previewApi";
import { recordLabel } from "@/lib/records";
import { useQuery } from "@/lib/useApi";
import { cn } from "@/lib/utils";

interface AccessTesterProps {
  collection: Collection;
  collections: Collection[];
  rules: Rules;
  dirty: boolean;
}

export function AccessTester({ collection, collections, rules, dirty }: AccessTesterProps) {
  // Pengguna & record contoh dibaca dari server (sesi admin); simulasi memakai data asli di database.
  const hasUsers = collections.some((c) => c.name === "users" && c.type === "auth");
  const usersQ = useQuery((signal) => listSampleRecords("users", 50, signal), [], { enabled: hasUsers });
  const recordsQ = useQuery((signal) => listSampleRecords(collection.name, 50, signal), [collection.name]);
  const users = usersQ.data ?? [];
  const sample = recordsQ.data ?? [];
  const [callerId, setCallerId] = useState<string>("anon");
  const [op, setOp] = useState<RuleOperation>("view");
  const [recordId, setRecordId] = useState("");
  const activeRecordId = sample.some((r) => r.id === recordId) ? recordId : (sample[0]?.id ?? "");

  const user = callerId.startsWith("user:") ? users.find((u) => `user:${u.id}` === callerId) : undefined;
  const caller: SimCaller = callerId === "superuser" ? { kind: "superuser" } : user ? { kind: "user", id: user.id, collection: "users" } : { kind: "anon" };

  // Body create: relation ke pengguna diisi id pemanggil, supaya rule pemilik bisa diuji.
  const body = useMemo(() => {
    const out: Record<string, unknown> = {};
    for (const f of collection.fields) {
      if (f.type === "relation" && f.relationTo === "users" && caller.kind === "user") out[f.name] = caller.id;
    }
    return out;
  }, [collection, caller]);

  const needsRecord = op !== "list" && op !== "create";
  const key = JSON.stringify([collection.id, op, caller, needsRecord ? activeRecordId : "", body, dirty ? rules : null]);
  const verdictQ = useQuery(
    (signal) => simulateAccess(collection.id, { op, caller, recordId: needsRecord ? activeRecordId : undefined, body, rules: dirty ? rules : undefined }, signal),
    [key],
    { enabled: !needsRecord || activeRecordId !== "" },
  );
  const verdict = verdictQ.data;
  const selectClass = "h-8 w-full rounded-md border border-border bg-surface px-2 text-[13px]";
  const ownerFieldName = collection.fields.find((f) => f.type === "relation" && f.relationTo === "users")?.name;
  const callerRecordId = caller.kind === "user" ? caller.id : null;

  return (
    <section aria-labelledby="tester-title" className="rounded-lg border border-border bg-surface">
      <header className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-3">
        <FlaskConical className="size-4 text-fg-muted" aria-hidden="true" />
        <h3 id="tester-title" className="text-sm font-semibold">
          Uji akses
        </h3>
        <span className="text-xs text-fg-muted">{dirty ? "memakai rule yang belum disimpan" : "memakai rule tersimpan"} · data asli, tanpa mengubah apa pun</span>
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
            value={activeRecordId}
            onChange={(e) => setRecordId(e.target.value)}
            disabled={op === "list" || op === "create" || sample.length === 0}
            className={cn(selectClass, "disabled:opacity-50")}
          >
            {op === "list" || op === "create" ? (
              <option>{op === "list" ? "semua record" : "record baru"}</option>
            ) : (
              sample.map((r) => {
                const ownedBy = ownerFieldName && callerRecordId !== null && r[ownerFieldName] === callerRecordId;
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

      <div className="border-t border-border px-4 py-3" aria-live="polite" aria-busy={verdictQ.loading}>
        {verdictQ.error ? (
          <p role="alert" className="text-xs text-danger">
            Simulasi gagal: {verdictQ.error.message}
          </p>
        ) : !verdict ? (
          <p className="flex items-center gap-2 text-xs text-fg-muted">
            {verdictQ.loading ? <Loader2 className="size-3.5 animate-spin" aria-hidden="true" /> : null}
            {needsRecord && activeRecordId === "" ? "Pilih record untuk disimulasikan." : "Menghitung…"}
          </p>
        ) : (
          <>
            <p className="flex flex-wrap items-center gap-2">
              <StatusBadge code={verdict.status} size="lg" />
              <span className="text-[13px]">{verdict.summary}</span>
              {verdictQ.loading && <Loader2 className="size-3.5 animate-spin text-fg-muted" aria-hidden="true" />}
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
          </>
        )}
        {op === "create" && Object.keys(body).length > 0 && (
          <p className="mt-2 text-xs text-fg-muted">
            Data baru diuji dengan <code className="font-mono">{JSON.stringify(body)}</code>.
          </p>
        )}
      </div>
    </section>
  );
}
