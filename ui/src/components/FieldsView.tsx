import { EyeOff, KeyRound } from "lucide-react";
import type { Collection } from "@/data/types";
import { Badge } from "@/components/ui/badge";
import { FieldTypeIcon } from "@/components/FieldTypeIcon";

export function FieldsView({ collection }: { collection: Collection }) {
  return (
    <div className="min-h-0 flex-1 overflow-auto p-4">
      <div className="overflow-x-auto rounded-lg border border-border bg-surface">
        <table className="w-full text-[13px]">
          <thead className="bg-surface-muted text-left text-xs text-fg-muted">
            <tr>
              <th scope="col" className="px-4 py-2 font-medium">Nama</th>
              <th scope="col" className="px-4 py-2 font-medium">Tipe</th>
              <th scope="col" className="px-4 py-2 font-medium">Opsi</th>
              <th scope="col" className="px-4 py-2 font-medium">Atribut</th>
            </tr>
          </thead>
          <tbody>
            {collection.fields.map((f) => (
              <tr key={f.name} className="border-t border-border">
                <td className="px-4 py-2.5">
                  <span className="inline-flex items-center gap-1.5 font-mono text-xs font-semibold">
                    {f.name === "id" && <KeyRound className="size-3.5 text-accent" aria-label="Primary key" />}
                    {f.name}
                  </span>
                </td>
                <td className="px-4 py-2.5">
                  <span className="inline-flex items-center gap-1.5 font-mono text-xs text-fg-muted">
                    <FieldTypeIcon type={f.type} />
                    {f.name === "id" ? "uuid" : f.type}
                  </span>
                </td>
                <td className="px-4 py-2.5 font-mono text-xs text-fg-muted">
                  {f.relationTo && <>→ {f.relationTo}</>}
                  {f.options && f.options.join(" | ")}
                  {!f.relationTo && !f.options && "—"}
                </td>
                <td className="px-4 py-2.5">
                  <div className="flex flex-wrap gap-1">
                    {f.system && <Badge>sistem</Badge>}
                    {f.required && !f.system && <Badge tone="danger">wajib</Badge>}
                    {f.hidden && (
                      <Badge tone="accent">
                        <EyeOff className="size-3" aria-hidden="true" />
                        hidden
                      </Badge>
                    )}
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {collection.fields.some((f) => f.hidden) && (
        <p className="mt-3 text-xs text-fg-muted">
          Field <span className="font-semibold">hidden</span> tidak pernah dikirim lewat REST maupun realtime, termasuk ke superuser.
        </p>
      )}
    </div>
  );
}
