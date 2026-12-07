import { useMemo, useState } from "react";
import { ArrowDown, ArrowUp, ChevronLeft, ChevronRight, KeyRound, Plus, Search } from "lucide-react";
import type { Collection, CollectionRecord, Field, RecordValue } from "@/data/types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { FieldTypeIcon } from "@/components/FieldTypeIcon";
import { RecordCell } from "@/components/RecordCell";
import { cn } from "@/lib/utils";

const PER_PAGE_OPTIONS = [10, 25, 50];

type SortState = { field: string; dir: "asc" | "desc" };

function compareValues(a: RecordValue | undefined, b: RecordValue | undefined): number {
  if (a === b) return 0;
  // NULL selalu di akhir untuk urutan naik.
  if (a === null || a === undefined) return 1;
  if (b === null || b === undefined) return -1;
  if (typeof a === "number" && typeof b === "number") return a - b;
  if (typeof a === "boolean" && typeof b === "boolean") return Number(a) - Number(b);
  return String(typeof a === "object" ? JSON.stringify(a) : a).localeCompare(
    String(typeof b === "object" ? JSON.stringify(b) : b),
    "id",
  );
}

function matchesQuery(record: CollectionRecord, fields: Field[], q: string): boolean {
  return fields.some((f) => {
    const v = record[f.name];
    if (v === null || v === undefined) return false;
    return (typeof v === "object" ? JSON.stringify(v) : String(v)).toLowerCase().includes(q);
  });
}

export function RecordsTable({ collection }: { collection: Collection }) {
  // Field hidden (mis. password_hash) tidak pernah dikirim API, jadi tidak ditampilkan.
  const columns = useMemo(() => collection.fields.filter((f) => !f.hidden), [collection.fields]);

  const [query, setQuery] = useState("");
  const [sort, setSort] = useState<SortState>({ field: "created_at", dir: "desc" });
  const [page, setPage] = useState(1);
  const [perPage, setPerPage] = useState(PER_PAGE_OPTIONS[0]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    const rows = q ? collection.records.filter((r) => matchesQuery(r, columns, q)) : [...collection.records];
    rows.sort((a, b) => {
      const result = compareValues(a[sort.field], b[sort.field]);
      return sort.dir === "asc" ? result : -result;
    });
    return rows;
  }, [collection.records, columns, query, sort]);

  const totalPages = Math.max(1, Math.ceil(filtered.length / perPage));
  const currentPage = Math.min(page, totalPages);
  const start = (currentPage - 1) * perPage;
  const pageRows = filtered.slice(start, start + perPage);

  function toggleSort(field: string) {
    setSort((s) => (s.field === field ? { field, dir: s.dir === "asc" ? "desc" : "asc" } : { field, dir: "asc" }));
    setPage(1);
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      {/* Toolbar */}
      <div className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-4 py-2.5">
        <div className="relative w-full sm:w-72">
          <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
          <Input
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setPage(1);
            }}
            placeholder={`Cari di ${collection.name}…`}
            aria-label={`Cari record di ${collection.name}`}
            className="pl-8"
          />
        </div>
        <p className="text-xs text-fg-muted">
          {query ? (
            <>
              <span className="font-mono text-fg">{filtered.length}</span> dari {collection.records.length} record cocok
            </>
          ) : (
            <>
              <span className="font-mono text-fg">{collection.records.length}</span> record
            </>
          )}
        </p>
        <div className="ml-auto flex items-center gap-2">
          <Button variant="primary" disabled title="Segera hadir">
            <Plus aria-hidden="true" />
            Record baru
          </Button>
        </div>
      </div>

      {/* Grid: scroll horizontal & vertikal hanya di dalam area ini */}
      <div className="min-h-0 flex-1 overflow-auto bg-surface">
        <table className="w-full border-separate border-spacing-0 text-[13px]">
          <thead>
            <tr>
              {columns.map((f) => {
                const sorted = sort.field === f.name;
                return (
                  <th
                    key={f.name}
                    scope="col"
                    aria-sort={sorted ? (sort.dir === "asc" ? "ascending" : "descending") : "none"}
                    className="sticky top-0 z-10 border-r border-b border-border bg-surface-muted p-0 text-left font-normal last:border-r-0"
                  >
                    <button
                      type="button"
                      onClick={() => toggleSort(f.name)}
                      className="group flex w-full min-w-32 items-center gap-1.5 px-3 py-2 hover:bg-border/60 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-primary"
                    >
                      {f.name === "id" ? (
                        <KeyRound className="size-3.5 text-accent" aria-label="Primary key" />
                      ) : (
                        <FieldTypeIcon type={f.type} className="text-fg-muted" />
                      )}
                      <span className="font-mono text-xs font-semibold text-fg">{f.name}</span>
                      <span className="font-mono text-[11px] text-fg-muted">{f.name === "id" ? "uuid" : f.type}</span>
                      {f.required && f.name !== "id" && (
                        <span className="text-danger" title="Wajib diisi">
                          *
                        </span>
                      )}
                      <span className={cn("ml-auto text-fg-muted", !sorted && "opacity-0 group-hover:opacity-50")}>
                        {sorted && sort.dir === "desc" ? <ArrowDown className="size-3.5" /> : <ArrowUp className="size-3.5" />}
                      </span>
                    </button>
                  </th>
                );
              })}
            </tr>
          </thead>
          <tbody>
            {pageRows.map((record) => (
              <tr key={record.id} className="hover:bg-primary-soft/40">
                {columns.map((f) => (
                  <td key={f.name} className="border-r border-b border-border px-3 py-2 whitespace-nowrap last:border-r-0">
                    <RecordCell field={f} value={record[f.name]} />
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>

        {pageRows.length === 0 && (
          <div className="flex flex-col items-center justify-center gap-1 px-4 py-16 text-center">
            <p className="text-sm font-medium text-fg">{query ? "Tidak ada record yang cocok" : "Belum ada record"}</p>
            <p className="text-xs text-fg-muted">
              {query ? "Coba kata kunci lain atau kosongkan pencarian." : `Collection ${collection.name} masih kosong.`}
            </p>
          </div>
        )}
      </div>

      {/* Footer: pagination */}
      <div className="flex flex-wrap items-center gap-3 border-t border-border bg-surface px-4 py-2 text-xs text-fg-muted">
        <span>
          {filtered.length === 0 ? (
            "Tidak ada data"
          ) : (
            <>
              Menampilkan <span className="font-mono text-fg">{start + 1}–{start + pageRows.length}</span> dari{" "}
              <span className="font-mono text-fg">{filtered.length}</span>
            </>
          )}
        </span>
        <label className="flex items-center gap-1.5">
          Per halaman
          <select
            value={perPage}
            onChange={(e) => {
              setPerPage(Number(e.target.value));
              setPage(1);
            }}
            className="h-7 rounded-md border border-border bg-surface px-1.5 font-mono text-xs text-fg"
          >
            {PER_PAGE_OPTIONS.map((n) => (
              <option key={n} value={n}>
                {n}
              </option>
            ))}
          </select>
        </label>
        <div className="ml-auto flex items-center gap-1">
          <Button size="icon" variant="ghost" onClick={() => setPage(currentPage - 1)} disabled={currentPage <= 1} aria-label="Halaman sebelumnya">
            <ChevronLeft aria-hidden="true" />
          </Button>
          <span className="px-1 font-mono">
            {currentPage} / {totalPages}
          </span>
          <Button size="icon" variant="ghost" onClick={() => setPage(currentPage + 1)} disabled={currentPage >= totalPages} aria-label="Halaman berikutnya">
            <ChevronRight aria-hidden="true" />
          </Button>
        </div>
      </div>
    </div>
  );
}
