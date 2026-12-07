import { Globe, Lock, ShieldCheck } from "lucide-react";
import type { Collection, RuleOperation } from "@/data/types";
import { Badge } from "@/components/ui/badge";

const operations: { op: RuleOperation; label: string; hint: string }[] = [
  { op: "list", label: "List", hint: "Gagal → 200, baris tersaring" },
  { op: "view", label: "View", hint: "Gagal → 404" },
  { op: "create", label: "Create", hint: "Gagal → 403 + rollback" },
  { op: "update", label: "Update", hint: "Tanpa view → 404, ditolak → 403" },
  { op: "delete", label: "Delete", hint: "Tanpa view → 404, ditolak → 403" },
];

export function RulesView({ collection }: { collection: Collection }) {
  return (
    <div className="min-h-0 flex-1 overflow-auto p-4">
      <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
        {operations.map(({ op, label, hint }) => {
          const rule = collection.rules[op];
          return (
            <article key={op} className="flex flex-col gap-2 rounded-lg border border-border bg-surface p-4">
              <header className="flex items-center justify-between gap-2">
                <h3 className="text-sm font-semibold">{label}</h3>
                {rule === null ? (
                  <Badge tone="accent">
                    <Lock className="size-3" aria-hidden="true" />
                    Terkunci
                  </Badge>
                ) : rule === "@public" ? (
                  <Badge tone="primary">
                    <Globe className="size-3" aria-hidden="true" />
                    Publik
                  </Badge>
                ) : (
                  <Badge tone="info">
                    <ShieldCheck className="size-3" aria-hidden="true" />
                    Bersyarat
                  </Badge>
                )}
              </header>
              <code className="block rounded-md bg-surface-muted px-3 py-2 font-mono text-xs break-all text-fg">
                {rule ?? <span className="text-fg-muted italic">kosong — hanya superuser</span>}
              </code>
              <p className="text-xs text-fg-muted">{hint}</p>
            </article>
          );
        })}
      </div>
      <p className="mt-4 text-xs text-fg-muted">Belum login atau token tidak valid selalu dibalas 401.</p>
    </div>
  );
}
