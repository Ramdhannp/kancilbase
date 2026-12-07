import type { Field, RecordValue } from "@/data/types";
import { Badge } from "@/components/ui/badge";

const dateFormat = new Intl.DateTimeFormat("id-ID", {
  dateStyle: "medium",
  timeStyle: "short",
  timeZone: "UTC",
});

const numberFormat = new Intl.NumberFormat("id-ID");

const selectTone: Record<string, "primary" | "accent" | "neutral" | "info" | "danger"> = {
  published: "primary",
  paid: "primary",
  draft: "accent",
  pending: "accent",
  archived: "neutral",
  expired: "danger",
};

function shortId(id: string) {
  return id.length > 12 ? `${id.slice(0, 8)}…` : id;
}

export function RecordCell({ field, value }: { field: Field; value: RecordValue | undefined }) {
  if (value === null || value === undefined || value === "") {
    return <span className="font-mono text-xs text-fg-muted/70 italic">NULL</span>;
  }

  switch (field.type) {
    case "bool":
      return value ? <Badge tone="primary">true</Badge> : <Badge>false</Badge>;
    case "number":
      return <span className="block text-right font-mono tabular-nums">{numberFormat.format(Number(value))}</span>;
    case "date":
      return (
        <time dateTime={String(value)} className="font-mono text-xs text-fg-muted">
          {dateFormat.format(new Date(String(value)))}
        </time>
      );
    case "relation":
      return (
        <span className="inline-flex items-center rounded-sm bg-info-soft px-1.5 py-0.5 font-mono text-xs text-info" title={String(value)}>
          {shortId(String(value))}
        </span>
      );
    case "select":
      return <Badge tone={selectTone[String(value)] ?? "info"}>{String(value)}</Badge>;
    case "json":
      return (
        <span className="block max-w-56 truncate font-mono text-xs text-fg-muted" title={JSON.stringify(value)}>
          {JSON.stringify(value)}
        </span>
      );
    default:
      if (field.name === "id") {
        return (
          <span className="font-mono text-xs text-fg-muted" title={String(value)}>
            {shortId(String(value))}
          </span>
        );
      }
      return (
        <span className="block max-w-80 truncate" title={String(value)}>
          {String(value)}
        </span>
      );
  }
}
