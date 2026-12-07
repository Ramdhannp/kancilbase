import { CornerDownRight } from "lucide-react";
import type { Collection } from "@/data/types";
import { Badge } from "@/components/ui/badge";

type Rec = Record<string, unknown> & { id?: string; expand?: Record<string, Rec> };

const LABEL_KEYS = ["name", "title", "email", "slug", "body"];
const SKIP = new Set(["id", "created_at", "updated_at", "expand"]);
const MAX_ITEMS = 10;

function labelKey(r: Rec): string | null {
  return LABEL_KEYS.find((k) => typeof r[k] === "string" && r[k]) ?? null;
}

function short(v: unknown): string {
  if (v === null || v === undefined) return "null";
  if (typeof v === "object") return JSON.stringify(v);
  const s = String(v);
  return s.length > 40 ? `${s.slice(0, 40)}…` : s;
}

function RecordNode({ record, collection, collections, via, depth }: { record: Rec; collection?: Collection; collections: Collection[]; via?: string; depth: number }) {
  const key = labelKey(record);
  const title = key ? String(record[key]) : String(record.id ?? "—");
  const props = Object.entries(record).filter(([k]) => !SKIP.has(k) && k !== key && !(record.expand && k in record.expand));
  return (
    <div className={depth === 0 ? "rounded-lg border border-border bg-surface p-3" : "mt-2 rounded-md border border-border bg-surface-muted/60 p-2.5"}>
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        {via && (
          <span className="inline-flex items-center gap-1 font-mono text-[11px] text-fg-muted">
            <CornerDownRight className="size-3" aria-hidden="true" />
            {via}
          </span>
        )}
        {collection && <Badge tone={depth === 0 ? "neutral" : "info"} className="font-mono">{collection.name}</Badge>}
        <span className="min-w-0 truncate text-[13px] font-medium">{title}</span>
        {record.id && title !== record.id && <span className="font-mono text-[11px] text-fg-muted">{String(record.id).slice(0, 8)}</span>}
      </div>
      {props.length > 0 && (
        <dl className="mt-1.5 flex flex-wrap gap-x-4 gap-y-0.5 text-xs">
          {props.slice(0, 6).map(([k, v]) => (
            <div key={k} className="flex min-w-0 gap-1">
              <dt className="font-mono text-fg-muted">{k}</dt>
              <dd className="min-w-0 truncate font-mono">{short(v)}</dd>
            </div>
          ))}
        </dl>
      )}
      {record.expand &&
        Object.entries(record.expand).map(([field, child]) => {
          const f = collection?.fields.find((x) => x.name === field);
          const target = collections.find((c) => c.name === f?.relationTo);
          return <RecordNode key={field} record={child} collection={target} collections={collections} via={field} depth={depth + 1} />;
        })}
    </div>
  );
}

/** Tampilan relasi: setiap record beserta record yang di-expand, bertingkat. */
export function ExpandPreview({ body, collection, collections }: { body: unknown; collection: Collection; collections: Collection[] }) {
  const items: Rec[] =
    body && typeof body === "object" && Array.isArray((body as { items?: unknown }).items) ? (body as { items: Rec[] }).items : body && typeof body === "object" ? [body as Rec] : [];
  if (items.length === 0) return <p className="rounded-lg border border-border bg-surface px-4 py-3 text-xs text-fg-muted">Tidak ada record di response ini.</p>;
  const expandedCount = items.filter((i) => i.expand && Object.keys(i.expand).length).length;

  return (
    <div className="space-y-2">
      {expandedCount === 0 && (
        <p className="text-xs text-fg-muted">Belum ada relasi yang di-expand. Pilih relasi di bagian expand, lalu kirim ulang.</p>
      )}
      {items.slice(0, MAX_ITEMS).map((r, i) => (
        <RecordNode key={String(r.id ?? i)} record={r} collection={collection} collections={collections} depth={0} />
      ))}
      {items.length > MAX_ITEMS && <p className="text-xs text-fg-muted">+{items.length - MAX_ITEMS} record lain — lihat tampilan JSON.</p>}
    </div>
  );
}
