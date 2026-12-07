// `kancil migrate snapshot` versi tiruan: membandingkan metadata saat ini dengan
// keadaan di file migrasi terakhir, lalu menyusun file migrasi baru (DDL + diff metadata).
import type { Collection, RuleOperation } from "@/data/types";
import { addColumnSql, createTableSql, dropColumnSql, renameTableSql } from "@/lib/collection";

const OPS: RuleOperation[] = ["list", "view", "create", "update", "delete"];

export type SnapshotChange =
  | { kind: "rule"; collection: string; op: RuleOperation; before: string | null; after: string | null }
  | { kind: "add_field"; collection: string; field: string }
  | { kind: "drop_field"; collection: string; field: string }
  | { kind: "create_collection"; collection: string }
  | { kind: "drop_collection"; collection: string }
  | { kind: "rename_collection"; collection: string; from: string };

export interface Snapshot {
  file: string;
  changes: SnapshotChange[];
  sql: string;
}

function stamp(d: Date) {
  return Math.floor(d.getTime() / 1000);
}

/** baseline = keadaan menurut file migrasi terakhir; current = isi _collections sekarang. */
export function buildSnapshot(baseline: Collection[], current: Collection[], now = new Date()): Snapshot {
  const changes: SnapshotChange[] = [];
  const ddl: string[] = [];
  const meta: Record<string, { rules?: Record<string, { before: string | null; after: string | null }>; fields?: { added?: string[]; removed?: string[] }; type?: string }> = {};
  const metaFor = (name: string) => (meta[name] ??= {});

  for (const cur of current) {
    if (cur.isSystem) continue;
    const base = baseline.find((b) => b.id === cur.id);
    if (!base) {
      changes.push({ kind: "create_collection", collection: cur.name });
      ddl.push(createTableSql(cur.name, cur.fields));
      metaFor(cur.name).type = cur.type;
      for (const op of OPS) if (cur.rules[op] !== null) (metaFor(cur.name).rules ??= {})[op] = { before: null, after: cur.rules[op] };
      continue;
    }
    if (base.name !== cur.name) {
      changes.push({ kind: "rename_collection", collection: cur.name, from: base.name });
      ddl.push(renameTableSql(base.name, cur.name));
    }
    for (const f of cur.fields) {
      if (!base.fields.some((b) => b.name === f.name)) {
        changes.push({ kind: "add_field", collection: cur.name, field: f.name });
        ddl.push(addColumnSql(cur.name, f));
        ((metaFor(cur.name).fields ??= {}).added ??= []).push(f.name);
      }
    }
    for (const b of base.fields) {
      if (!cur.fields.some((f) => f.name === b.name)) {
        changes.push({ kind: "drop_field", collection: cur.name, field: b.name });
        ddl.push(dropColumnSql(cur.name, b.name));
        ((metaFor(cur.name).fields ??= {}).removed ??= []).push(b.name);
      }
    }
    for (const op of OPS) {
      const before = base.rules[op] ?? null;
      const after = cur.rules[op] ?? null;
      if (before !== after) {
        changes.push({ kind: "rule", collection: cur.name, op, before, after });
        (metaFor(cur.name).rules ??= {})[op] = { before, after };
      }
    }
  }
  for (const base of baseline) {
    if (base.isSystem || current.some((c) => c.id === base.id)) continue;
    changes.push({ kind: "drop_collection", collection: base.name });
    ddl.push(`DROP TABLE "${base.name}";`);
  }

  const metaLines = Object.entries(meta).map(([collection, m]) => `-- ${JSON.stringify({ collection, ...m })}`);
  const sql = [
    `-- Dibuat oleh kancil migrate snapshot pada ${now.toISOString()}`,
    ...ddl.map((s) => (s.trim().endsWith(";") ? s : `${s};`)),
    ...(metaLines.length ? ["", "-- kancil:metadata", ...metaLines] : []),
  ].join("\n");

  return { file: `${stamp(now)}_snapshot.sql`, changes, sql };
}
