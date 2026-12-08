import { useState } from "react";
import { ArrowDownWideNarrow, ArrowUpNarrowWide, Code2, ListFilter, Plus, X } from "lucide-react";
import type { Collection, Field } from "@/data/types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import { recordLabel } from "@/lib/records";

// --- filter -----------------------------------------------------------------------------

type Op = "=" | "!=" | ">" | ">=" | "<" | "<=" | "~" | "!~" | "empty" | "filled";

/** Operator tanpa nilai: dikirim sebagai `= null` / `!= null`. */
const NO_VALUE: Op[] = ["empty", "filled"];

const OP_LABEL: Record<Op, string> = {
  "=": "sama dengan",
  "!=": "tidak sama",
  ">": "lebih dari",
  ">=": "minimal",
  "<": "kurang dari",
  "<=": "maksimal",
  "~": "mengandung",
  "!~": "tidak mengandung",
  empty: "kosong",
  filled: "terisi",
};

const OP_SYMBOL: Partial<Record<Op, string>> = { empty: "∅", filled: "≠∅" };

function opsFor(f: Field | undefined): Op[] {
  switch (f?.type) {
    case "bool":
      return ["=", "!="];
    case "select":
    case "relation":
      return ["=", "!=", "empty", "filled"];
    case "number":
    case "date":
      return ["=", "!=", ">", ">=", "<", "<=", "empty", "filled"];
    default:
      return ["=", "!=", "~", "!~", "empty", "filled"];
  }
}

interface Condition {
  key: number;
  field: string;
  op: Op;
  value: string;
}

let condKey = 1;

function quote(f: Field | undefined, v: string): string {
  if (f?.type === "number" && v.trim() !== "" && Number.isFinite(Number(v))) return v.trim();
  if (f?.type === "bool") return v === "true" ? "true" : "false";
  return v.includes("'") ? `"${v.replace(/"/g, "")}"` : `'${v}'`;
}

/** Pesan bila nilai kondisi tidak cocok dengan tipe field (kondisi itu tidak ikut dikirim). */
function valueError(f: Field | undefined, c: Condition): string | null {
  if (NO_VALUE.includes(c.op) || c.value.trim() === "") return null;
  if (f?.type === "number" && !Number.isFinite(Number(c.value))) return "Harus angka.";
  if (f?.type === "date" && Number.isNaN(Date.parse(c.value))) return "Tanggal tidak valid.";
  return null;
}

function toFilter(fields: Field[], conds: Condition[], join: "&&" | "||"): string {
  const parts = conds
    .filter((c) => {
      const f = fields.find((x) => x.name === c.field);
      if (!c.field || valueError(f, c)) return false;
      return NO_VALUE.includes(c.op) || c.value !== "" || f?.type === "bool";
    })
    .map((c) => {
      const f = fields.find((x) => x.name === c.field);
      if (c.op === "empty") return `${c.field} = null`;
      if (c.op === "filled") return `${c.field} != null`;
      return `${c.field} ${c.op} ${quote(f, c.value)}`;
    });
  if (parts.length === 0) return "";
  return parts.length === 1 ? parts[0] : `(${parts.join(` ${join} `)})`;
}

/** Membaca filter sederhana kembali menjadi kondisi; null bila terlalu rumit untuk builder. */
function fromFilter(fields: Field[], filter: string): { conds: Condition[]; join: "&&" | "||" } | null {
  let s = filter.trim();
  if (!s) return { conds: [], join: "&&" };
  while (s.startsWith("(") && s.endsWith(")")) s = s.slice(1, -1).trim();
  const hasAnd = s.includes("&&");
  const hasOr = s.includes("||");
  if (hasAnd && hasOr) return null;
  const join = hasOr ? "||" : "&&";
  const conds: Condition[] = [];
  for (const part of s.split(join)) {
    const m = part.trim().match(/^([a-zA-Z_]\w*)\s*(!=|>=|<=|!~|=|>|<|~)\s*(.+)$/);
    if (!m || !fields.some((f) => f.name === m[1])) return null;
    const raw = m[3].trim();
    if (raw === "null" && (m[2] === "=" || m[2] === "!=")) {
      conds.push({ key: condKey++, field: m[1], op: m[2] === "=" ? "empty" : "filled", value: "" });
      continue;
    }
    const value = /^'.*'$|^".*"$/.test(raw) ? raw.slice(1, -1) : raw;
    conds.push({ key: condKey++, field: m[1], op: m[2] as Op, value });
  }
  return { conds, join };
}

// --- sort -------------------------------------------------------------------------------

interface SortItem {
  key: number;
  field: string;
  desc: boolean;
}

function fromSort(sort: string): SortItem[] {
  return sort
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean)
    .map((s) => ({ key: condKey++, field: s.replace(/^[-+]/, ""), desc: s.startsWith("-") }));
}

const toSort = (items: SortItem[]) =>
  items
    .filter((i) => i.field)
    .map((i) => (i.desc ? `-${i.field}` : i.field))
    .join(",");

/** Label arah urutan sesuai tipe field: A→Z untuk teks, terkecil/terlama dulu untuk angka/tanggal. */
function directionLabel(f: Field | undefined, desc: boolean): string {
  switch (f?.type) {
    case "number":
      return desc ? "terbesar dulu" : "terkecil dulu";
    case "date":
      return desc ? "terbaru dulu" : "terlama dulu";
    case "bool":
      return desc ? "true dulu" : "false dulu";
    default:
      return desc ? "Z→A" : "A→Z";
  }
}

// --- komponen ---------------------------------------------------------------------------

const selectClass = "h-8 rounded-md border border-border bg-surface px-2 font-mono text-[13px]";

function ValueInput({
  field,
  value,
  onChange,
  id,
  collections,
  error,
}: {
  field: Field | undefined;
  value: string;
  onChange: (v: string) => void;
  id: string;
  collections?: Collection[];
  error?: string | null;
}) {
  const target = field?.type === "relation" ? collections?.find((c) => c.name === field.relationTo) : undefined;
  if (target) {
    // Pilih record tujuan, bukan mengetik id; id yang tidak dikenal (filter manual) tetap ditampilkan.
    const known = target.records.some((r) => r.id === value);
    return (
      <select id={id} value={value} onChange={(e) => onChange(e.target.value)} className={cn(selectClass, "min-w-0 flex-1")} aria-label="Nilai">
        <option value="">— pilih {target.name} —</option>
        {!known && value && <option value={value}>{value}</option>}
        {target.records.map((r) => (
          <option key={r.id} value={r.id}>
            {recordLabel(r)}
            {recordLabel(r) !== r.id ? ` · ${r.id}` : ""}
          </option>
        ))}
      </select>
    );
  }
  if (field?.type === "date") {
    // Nilai disimpan sebagai YYYY-MM-DD; filter manual dengan jam tetap dibiarkan apa adanya.
    const dateOnly = /^\d{4}-\d{2}-\d{2}$/.test(value) || value === "";
    if (dateOnly)
      return <Input id={id} type="date" value={value} onChange={(e) => onChange(e.target.value)} className="min-w-0 flex-1 font-mono" aria-label="Nilai" />;
  }
  if (field?.type === "bool") {
    return (
      <select id={id} value={value || "true"} onChange={(e) => onChange(e.target.value)} className={cn(selectClass, "min-w-0 flex-1")} aria-label="Nilai">
        <option value="true">true</option>
        <option value="false">false</option>
      </select>
    );
  }
  if (field?.type === "select" && field.options?.length) {
    return (
      <select id={id} value={value} onChange={(e) => onChange(e.target.value)} className={cn(selectClass, "min-w-0 flex-1")} aria-label="Nilai">
        <option value="">— pilih —</option>
        {field.options.map((o) => (
          <option key={o}>{o}</option>
        ))}
      </select>
    );
  }
  return (
    <Input
      id={id}
      value={value}
      onChange={(e) => onChange(e.target.value)}
      placeholder={field?.type === "date" ? "2026-01-01" : field?.type === "number" ? "0" : "nilai"}
      inputMode={field?.type === "number" ? "decimal" : undefined}
      className={cn("min-w-0 flex-1 font-mono", error && "border-danger")}
      aria-label="Nilai"
      aria-invalid={error ? true : undefined}
      title={error ?? undefined}
    />
  );
}

interface FilterSortControlsProps {
  collection: Collection;
  filter: string;
  sort: string;
  onFilterChange: (v: string) => void;
  onSortChange: (v: string) => void;
  /** Untuk memilih record tujuan pada kondisi field relation. */
  collections?: Collection[];
  /** Sembunyikan bagian sort (mis. di grid record yang mengurutkan lewat header kolom). */
  showSort?: boolean;
}

export function FilterSortControls({ collection, collections, filter, sort, onFilterChange, onSortChange, showSort = true }: FilterSortControlsProps) {
  const fields = collection.fields.filter((f) => !f.hidden);
  const parsed = fromFilter(fields, filter);
  const [manual, setManual] = useState(parsed === null);
  const [conds, setConds] = useState<Condition[]>(parsed?.conds ?? []);
  const [join, setJoin] = useState<"&&" | "||">(parsed?.join ?? "&&");
  const [sortItems, setSortItems] = useState<SortItem[]>(() => fromSort(sort));

  function updateConds(next: Condition[], nextJoin = join) {
    setConds(next);
    setJoin(nextJoin);
    onFilterChange(toFilter(fields, next, nextJoin));
  }

  function updateSort(next: SortItem[]) {
    setSortItems(next);
    onSortChange(toSort(next));
  }

  function toggleManual() {
    if (manual) {
      const p = fromFilter(fields, filter);
      if (!p) return; // tetap manual: filter terlalu rumit untuk builder
      setConds(p.conds);
      setJoin(p.join);
    }
    setManual(!manual);
  }

  const canUseBuilder = !manual || fromFilter(fields, filter) !== null;
  const defaultField = fields.find((f) => !f.system) ?? fields[0];

  return (
    <div className="space-y-4">
      {/* Filter */}
      <section aria-labelledby="filter-heading" className="space-y-2">
        <div className="flex items-center gap-2">
          <ListFilter className="size-4 text-fg-muted" aria-hidden="true" />
          <h3 id="filter-heading" className="font-mono text-xs font-semibold">
            filter
          </h3>
          {!manual && conds.length > 1 && (
            <div className="inline-flex rounded-md border border-border p-0.5 text-xs" role="group" aria-label="Gabungan kondisi">
              {(["&&", "||"] as const).map((j) => (
                <button
                  key={j}
                  type="button"
                  aria-pressed={join === j}
                  onClick={() => updateConds(conds, j)}
                  className={cn("rounded-sm px-2 py-0.5", join === j ? "bg-sidebar text-white" : "text-fg-muted hover:text-fg")}
                >
                  {j === "&&" ? "semua cocok" : "salah satu cocok"}
                </button>
              ))}
            </div>
          )}
          <button
            type="button"
            onClick={toggleManual}
            disabled={!canUseBuilder}
            title={!canUseBuilder ? "Filter ini terlalu rumit untuk builder (campuran && dan ||)" : undefined}
            className="ml-auto inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs text-fg-muted hover:bg-surface-muted hover:text-fg disabled:opacity-50"
          >
            <Code2 className="size-3.5" aria-hidden="true" />
            {manual ? "Pakai builder" : "Tulis manual"}
          </button>
        </div>

        {manual ? (
          <Input
            id="q-filter"
            value={filter}
            onChange={(e) => onFilterChange(e.target.value)}
            placeholder="(status='published' && created_at>='2026-01-01')"
            className="font-mono"
            aria-label="Filter"
          />
        ) : (
          <>
            {conds.length === 0 && <p className="text-xs text-fg-muted">Tanpa filter — semua record yang lolos rule list ikut.</p>}
            <ul className="space-y-2">
              {conds.map((c, i) => {
                const f = fields.find((x) => x.name === c.field);
                const err = valueError(f, c);
                const set = (patch: Partial<Condition>) => updateConds(conds.map((x) => (x.key === c.key ? { ...x, ...patch } : x)));
                return (
                  <li key={c.key} className="flex flex-wrap items-center gap-2 sm:flex-nowrap">
                    <span className="w-14 shrink-0 text-right font-mono text-[11px] whitespace-nowrap text-fg-muted">{i === 0 ? "di mana" : join}</span>
                    <select
                      value={c.field}
                      onChange={(e) => {
                        const nf = fields.find((x) => x.name === e.target.value);
                        const op = opsFor(nf).includes(c.op) ? c.op : "=";
                        set({ field: e.target.value, op, value: nf?.type === "bool" ? "true" : "" });
                      }}
                      className={cn(selectClass, "min-w-0 flex-1 sm:max-w-44")}
                      aria-label={`Field kondisi ${i + 1}`}
                    >
                      {fields.map((x) => (
                        <option key={x.name}>{x.name}</option>
                      ))}
                    </select>
                    <select value={c.op} onChange={(e) => set({ op: e.target.value as Op, ...(NO_VALUE.includes(e.target.value as Op) ? { value: "" } : {}) })} className={cn(selectClass, "font-sans")} aria-label={`Operator kondisi ${i + 1}`}>
                      {opsFor(f).map((op) => (
                        <option key={op} value={op}>
                          {OP_SYMBOL[op] ?? op} {OP_LABEL[op]}
                        </option>
                      ))}
                    </select>
                    {NO_VALUE.includes(c.op) ? (
                      <span className="min-w-0 flex-1 font-mono text-xs text-fg-muted">{c.op === "empty" ? "= null" : "!= null"}</span>
                    ) : (
                      <ValueInput id={`cond-${c.key}`} field={f} value={c.value} onChange={(value) => set({ value })} collections={collections} error={err} />
                    )}
                    <Button size="icon" variant="ghost" onClick={() => updateConds(conds.filter((x) => x.key !== c.key))} aria-label={`Hapus kondisi ${i + 1}`}>
                      <X />
                    </Button>
                    {err && (
                      <span role="alert" className="w-full text-xs text-danger sm:w-auto sm:shrink-0">
                        {err}
                      </span>
                    )}
                  </li>
                );
              })}
            </ul>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                variant="ghost"
                onClick={() =>
                  updateConds([...conds, { key: condKey++, field: defaultField.name, op: "=", value: defaultField.type === "bool" ? "true" : "" }])
                }
              >
                <Plus aria-hidden="true" />
                Tambah kondisi
              </Button>
              {filter && (
                <code className="min-w-0 rounded-sm bg-surface-muted px-1.5 py-0.5 font-mono text-[11px] break-all text-fg-muted" aria-label="Filter yang dikirim">
                  {filter}
                </code>
              )}
            </div>
          </>
        )}
      </section>

      {/* Sort */}
      {showSort && (
      <section aria-labelledby="sort-heading" className="space-y-2">
        <div className="flex items-center gap-2">
          <ArrowDownWideNarrow className="size-4 text-fg-muted" aria-hidden="true" />
          <h3 id="sort-heading" className="font-mono text-xs font-semibold">
            sort
          </h3>
          {sortItems.length === 0 && <span className="text-xs text-fg-muted">bawaan: terbaru dulu (-created_at)</span>}
        </div>
        <ul className="flex flex-wrap items-center gap-2">
          {sortItems.map((s, i) => (
            <li key={s.key} className="flex items-center gap-1 rounded-md border border-border bg-surface-muted p-0.5 pl-1">
              {i > 0 && <span className="px-1 text-[11px] text-fg-muted">lalu</span>}
              <select
                value={s.field}
                onChange={(e) => updateSort(sortItems.map((x) => (x.key === s.key ? { ...x, field: e.target.value } : x)))}
                className="h-7 rounded-sm border-0 bg-transparent px-1 font-mono text-[13px]"
                aria-label={`Field urutan ${i + 1}`}
              >
                {fields.map((f) => (
                  <option key={f.name}>{f.name}</option>
                ))}
              </select>
              <button
                type="button"
                onClick={() => updateSort(sortItems.map((x) => (x.key === s.key ? { ...x, desc: !x.desc } : x)))}
                className="inline-flex h-7 items-center gap-1 rounded-sm px-1.5 text-xs text-fg-muted hover:bg-surface hover:text-fg"
                aria-label={`Arah urutan ${s.field}: ${directionLabel(fields.find((f) => f.name === s.field), s.desc)}. Klik untuk membalik.`}
              >
                {s.desc ? <ArrowDownWideNarrow className="size-3.5" aria-hidden="true" /> : <ArrowUpNarrowWide className="size-3.5" aria-hidden="true" />}
                {directionLabel(fields.find((f) => f.name === s.field), s.desc)}
              </button>
              <button
                type="button"
                onClick={() => updateSort(sortItems.filter((x) => x.key !== s.key))}
                className="grid size-7 place-items-center rounded-sm text-fg-muted hover:bg-surface hover:text-fg"
                aria-label={`Hapus urutan ${s.field}`}
              >
                <X className="size-3.5" />
              </button>
            </li>
          ))}
          <li>
            <Button
              variant="ghost"
              onClick={() => updateSort([...sortItems, { key: condKey++, field: fields.find((f) => !sortItems.some((s) => s.field === f.name))?.name ?? fields[0].name, desc: false }])}
            >
              <Plus aria-hidden="true" />
              Tambah urutan
            </Button>
          </li>
        </ul>
      </section>
      )}
    </div>
  );
}
