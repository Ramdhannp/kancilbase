import { AlertTriangle, Globe } from "lucide-react";
import type { Collection, RuleOperation } from "@/data/types";
import { Badge } from "@/components/ui/badge";
import { publicAccess } from "@/lib/lock";

function describe(c: Collection): { text: string; risky: boolean } | null {
  const p = publicAccess(c);
  const ops: RuleOperation[] = [...p.read, ...p.write, ...(p.signup ? (["create"] as const) : [])];
  if (ops.length === 0) return null;
  const parts = [];
  if (p.read.length) parts.push(`baca (${p.read.join(", ")})`);
  if (p.signup) parts.push("pendaftaran akun (create)");
  if (p.write.length) parts.push(`tulis (${p.write.join(", ")})`);
  return { text: `Terbuka untuk siapa pun tanpa login: ${parts.join(", ")}.`, risky: p.write.length > 0 };
}

/** Ikon kecil di daftar collection: globe = ada rule @public, merah bila operasi tulis ikut publik. */
export function PublicIcon({ collection }: { collection: Collection }) {
  const d = describe(collection);
  if (!d) return null;
  const Icon = d.risky ? AlertTriangle : Globe;
  return (
    <span title={d.text}>
      <Icon className={d.risky ? "size-3.5 text-danger" : "size-3.5 text-primary/70"} aria-hidden="true" />
      <span className="sr-only">{d.text}</span>
    </span>
  );
}

/** Badge di header collection. */
export function PublicBadge({ collection, onClick }: { collection: Collection; onClick?: () => void }) {
  const p = publicAccess(collection);
  const d = describe(collection);
  if (!d) return null;
  const label = p.write.length ? `Tulis publik: ${p.write.join(", ")}` : p.read.length === 2 ? "Baca publik" : p.read.length ? `Publik: ${p.read.join(", ")}` : "Pendaftaran publik";
  return (
    <button type="button" onClick={onClick} title={d.text} aria-label={`${d.text} Buka tab Rules.`} className="rounded-full focus-visible:outline-2 focus-visible:outline-primary">
      <Badge tone={d.risky ? "danger" : "primary"}>
        {d.risky ? <AlertTriangle className="size-3" aria-hidden="true" /> : <Globe className="size-3" aria-hidden="true" />}
        {label}
      </Badge>
    </button>
  );
}

/** Ikon per endpoint (API Preview/Explorer): rule operasi ini @public. */
export function PublicOpIcon({ collection, op }: { collection: Collection; op?: RuleOperation }) {
  if (!op || collection.rules[op]?.trim() !== "@public") return null;
  const p = publicAccess(collection);
  const risky = p.write.includes(op);
  const label = risky ? "Publik — siapa pun bisa mengubah data" : op === "create" && p.signup ? "Publik — pendaftaran akun" : "Publik — tanpa login";
  return risky ? (
    <AlertTriangle className="size-3.5 shrink-0 text-danger" aria-label={label} />
  ) : (
    <Globe className="size-3.5 shrink-0 text-primary/70" aria-label={label} />
  );
}
