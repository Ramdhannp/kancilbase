import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowDown, ArrowUp, ChevronLeft, ChevronRight, KeyRound, ListFilter, Plus, Search, Trash2, X } from "lucide-react";
import type { Collection, CollectionRecord } from "@/data/types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { FieldTypeIcon } from "@/components/FieldTypeIcon";
import { RecordCell } from "@/components/RecordCell";
import { RecordFormSheet, type RecordFormMode } from "@/components/RecordFormSheet";
import { DeleteRecordsDialog } from "@/components/DeleteRecordsDialog";
import { FilterSortControls } from "@/components/FilterSortControls";
import { ColumnPicker, useHiddenColumns } from "@/components/ColumnPicker";
import { andFilters, createRecord, listRecords, searchFilter, updateRecord } from "@/lib/recordsApi";
import { useQuery } from "@/lib/useApi";
import { cn } from "@/lib/utils";

const PER_PAGE_OPTIONS = [10, 25, 50];

type SortState = { field: string; dir: "asc" | "desc" };

interface RecordsTableProps {
  collection: Collection;
  collections: Collection[];
  /** Jumlah record atau skema berubah di server: segarkan daftar collection (recordCount). */
  onRecordsChanged: () => void;
  onNotice: (message: string) => void;
}

export function RecordsTable({ collection, collections, onRecordsChanged, onNotice }: RecordsTableProps) {
  // Field hidden (mis. password_hash) tidak pernah dikirim API, jadi tidak ditampilkan.
  const columns = useMemo(() => collection.fields.filter((f) => !f.hidden), [collection.fields]);
  // Kolom yang ditampilkan (pencarian tetap memakai semua kolom).
  const [hiddenColumns, setHiddenColumns] = useHiddenColumns(collection.name, columns);
  const shownColumns = columns.filter((f) => !hiddenColumns.includes(f.name));

  const [query, setQuery] = useState("");
  const [debouncedQuery, setDebouncedQuery] = useState("");
  const [sort, setSort] = useState<SortState>({ field: "created_at", dir: "desc" });
  const [page, setPage] = useState(1);
  // Filter dengan sintaks parameter ?filter= API (mis. status = 'published' && views > 10), divalidasi server.
  const [filter, setFilter] = useState("");
  const [filterOpen, setFilterOpen] = useState(false);
  const [perPage, setPerPage] = useState(PER_PAGE_OPTIONS[0]);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [formMode, setFormMode] = useState<RecordFormMode | null>(null);
  const [deleting, setDeleting] = useState<CollectionRecord[] | null>(null);
  const known = useRef(new Map<string, CollectionRecord>());

  // Pencarian ditunda sedikit supaya tidak memanggil server di setiap ketukan.
  useEffect(() => {
    const t = window.setTimeout(() => setDebouncedQuery(query), 300);
    return () => window.clearTimeout(t);
  }, [query]);

  const filterParam = andFilters(filter, searchFilter(columns, debouncedQuery));
  const sortParam = `${sort.dir === "desc" ? "-" : ""}${sort.field}`;
  const list = useQuery((signal) => listRecords(collection.name, { page, perPage, sort: sortParam, filter: filterParam }, signal), [collection.name, page, perPage, sortParam, filterParam]);
  const data = list.data;
  const pageRows = data?.items ?? [];
  for (const r of pageRows) known.current.set(r.id, r);
  const total = data?.totalItems ?? 0;
  const totalPages = Math.max(1, data?.totalPages ?? 1);
  const currentPage = data?.page ?? page;
  const start = (currentPage - 1) * perPage;
  const filtering = !!(debouncedQuery.trim() || filter.trim());
  // 400 saat ada filter = filter tidak valid (pesan dari server); galat lain ditampilkan terpisah.
  const filterError = list.error && list.error.status === 400 && filterParam ? list.error.message : null;
  const loadError = list.error && !filterError ? list.error : null;
  // Filter dari editor tampil di panel filter; bila panel tertutup (atau galat berasal dari pencarian), tampilkan di sini.
  const showFilterBanner = !!filterError && (!filterOpen || !filter.trim());

  const pageIds = pageRows.map((r) => r.id);
  const allOnPageSelected = pageIds.length > 0 && pageIds.every((id) => selected.has(id));
  const someOnPageSelected = pageIds.some((id) => selected.has(id));

  function toggleRow(id: string) {
    setSelected((s) => {
      const next = new Set(s);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  function togglePage() {
    setSelected((s) => {
      const next = new Set(s);
      for (const id of pageIds) {
        if (allOnPageSelected) next.delete(id);
        else next.add(id);
      }
      return next;
    });
  }

  // Field hidden bersifat write-only: nilainya tidak pernah ada di respons, jadi tidak disimpan di state tampilan.
  async function handleSubmit(values: Record<string, unknown>, before: CollectionRecord | null) {
    if (before) await updateRecord(collection.name, before.id, values);
    else await createRecord(collection.name, values);
    onNotice(before ? "Record disimpan." : "Record dibuat.");
    setFormMode(null);
    list.reload();
    onRecordsChanged();
  }

  function handleDeleted(deleted: string[], failed: number) {
    setSelected((s) => new Set([...s].filter((id) => !deleted.includes(id))));
    if (deleted.length > 0) {
      onNotice(failed > 0 ? `${deleted.length} record dihapus, ${failed} gagal.` : deleted.length === 1 ? "Record dihapus." : `${deleted.length} record dihapus.`);
      setFormMode(null);
      list.reload();
      onRecordsChanged();
    }
  }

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
        <Button
          onClick={() => setFilterOpen((o) => !o)}
          aria-expanded={filterOpen}
          aria-controls="records-filter"
          className={cn(filter.trim() && "border-primary/40 text-primary")}
        >
          <ListFilter aria-hidden="true" />
          Filter
          {filter.trim() && <span className="rounded-full bg-primary-soft px-1.5 font-mono text-[11px]">aktif</span>}
        </Button>
        <ColumnPicker fields={columns} hidden={hiddenColumns} onChange={setHiddenColumns} />
        <p className="text-xs text-fg-muted">
          {filtering ? (
            <>
              <span className="font-mono text-fg">{total}</span> record cocok
            </>
          ) : (
            <>
              <span className="font-mono text-fg">{total}</span> record
            </>
          )}
          {list.loading && <span className="ml-2">memuat…</span>}
        </p>
        <div className="ml-auto flex items-center gap-2">
          {selected.size > 0 && (
            <>
              <Button variant="ghost" onClick={() => setSelected(new Set())}>
                Batal pilih
              </Button>
              <Button variant="danger" onClick={() => setDeleting([...selected].map((id) => known.current.get(id) ?? ({ id } as CollectionRecord)))}>
                <Trash2 aria-hidden="true" />
                Hapus ({selected.size})
              </Button>
            </>
          )}
          <Button variant="primary" onClick={() => setFormMode({ kind: "create" })}>
            <Plus aria-hidden="true" />
            Record baru
          </Button>
        </div>
      </div>

      {filterOpen && (
        <div id="records-filter" className="space-y-3 border-b border-border bg-surface-muted px-4 py-3">
          <FilterSortControls
            key={collection.id}
            collection={collection}
            collections={collections}
            filter={filter}
            sort=""
            showSort={false}
            onFilterChange={(v) => {
              setFilter(v);
              setPage(1);
            }}
            onSortChange={() => {}}
          />
          {filterError && (
            <p role="alert" className="text-xs text-danger">
              {filterError}
            </p>
          )}
        </div>
      )}
      {!filterOpen && filter.trim() && (
        <div className="flex flex-wrap items-center gap-2 border-b border-border bg-primary-soft/50 px-4 py-1.5 text-xs">
          <ListFilter className="size-3.5 text-primary" aria-hidden="true" />
          <code className="min-w-0 flex-1 truncate font-mono text-fg">{filter}</code>
          <button
            type="button"
            onClick={() => {
              setFilter("");
              setPage(1);
            }}
            className="inline-flex items-center gap-1 font-medium text-primary hover:underline"
          >
            <X className="size-3" aria-hidden="true" />
            Hapus filter
          </button>
        </div>
      )}

      {showFilterBanner && (
        <div role="alert" className="border-b border-danger/30 bg-danger-soft px-4 py-2 text-xs text-danger">
          {filterError}
        </div>
      )}
      {loadError && (
        <div role="alert" className="flex flex-wrap items-center gap-3 border-b border-danger/30 bg-danger-soft px-4 py-2 text-xs text-danger">
          <span className="font-semibold">Record tidak bisa dimuat.</span>
          <span className="min-w-0 flex-1">{loadError.message}</span>
          <Button onClick={() => list.reload()}>Coba lagi</Button>
        </div>
      )}

      {/* Grid: scroll horizontal & vertikal hanya di dalam area ini */}
      <div className="min-h-0 flex-1 overflow-auto bg-surface">
        <table className="w-full border-separate border-spacing-0 text-[13px]">
          <thead>
            <tr>
              <th scope="col" className="sticky top-0 left-0 z-20 w-10 border-r border-b border-border bg-surface-muted px-3">
                <input
                  type="checkbox"
                  checked={allOnPageSelected}
                  ref={(el) => {
                    if (el) el.indeterminate = someOnPageSelected && !allOnPageSelected;
                  }}
                  onChange={togglePage}
                  disabled={pageIds.length === 0}
                  aria-label="Pilih semua record di halaman ini"
                  className="size-3.5 accent-primary align-middle"
                />
              </th>
              {shownColumns.map((f) => {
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
              <tr
                key={record.id}
                tabIndex={0}
                onClick={() => setFormMode({ kind: "edit", record })}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && e.target === e.currentTarget) {
                    // Tanpa ini, Enter ikut "menekan" tombol yang langsung fokus di dalam sheet.
                    e.preventDefault();
                    setFormMode({ kind: "edit", record });
                  }
                }}
                aria-label={`Ubah record ${record.id}`}
                className={cn(
                  "group cursor-pointer focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-primary",
                  selected.has(record.id) ? "bg-primary-soft/60" : "hover:bg-primary-soft/30",
                )}
              >
                <td
                  className={cn("sticky left-0 z-[1] border-r border-b border-border px-3", selected.has(record.id) ? "bg-primary-soft" : "bg-surface")}
                  onClick={(e) => e.stopPropagation()}
                >
                  <input
                    type="checkbox"
                    checked={selected.has(record.id)}
                    onChange={() => toggleRow(record.id)}
                    aria-label={`Pilih record ${record.id}`}
                    className="size-3.5 accent-primary align-middle"
                  />
                </td>
                {shownColumns.map((f) => (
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
            <p className="text-sm font-medium text-fg">{list.loading && !data ? "Memuat record…" : filtering ? "Tidak ada record yang cocok" : "Belum ada record"}</p>
            <p className="text-xs text-fg-muted">
              {list.loading && !data ? "Mengambil data dari server." : filtering ? "Coba kata kunci atau filter lain, atau kosongkan keduanya." : `Collection ${collection.name} masih kosong.`}
            </p>
            <div className="mt-2 flex flex-wrap justify-center gap-2">
              {query && (
                <Button
                  onClick={() => {
                    setQuery("");
                    setPage(1);
                  }}
                >
                  <X aria-hidden="true" />
                  Kosongkan pencarian
                </Button>
              )}
              {filter.trim() && (
                <Button
                  onClick={() => {
                    setFilter("");
                    setFilterOpen(false);
                    setPage(1);
                  }}
                >
                  <ListFilter aria-hidden="true" />
                  Hapus filter
                </Button>
              )}
              {!query && !filter.trim() && !(list.loading && !data) && !loadError && (
                <Button variant="primary" onClick={() => setFormMode({ kind: "create" })}>
                  <Plus aria-hidden="true" />
                  Buat record pertama
                </Button>
              )}
            </div>
          </div>
        )}
      </div>

      {/* Footer: pagination */}
      <div className="flex flex-wrap items-center gap-3 border-t border-border bg-surface px-4 py-2 text-xs text-fg-muted">
        <span>
          {pageRows.length === 0 ? (
            "Tidak ada data"
          ) : (
            <>
              Menampilkan <span className="font-mono text-fg">{start + 1}–{start + pageRows.length}</span> dari{" "}
              <span className="font-mono text-fg">{total}</span>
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

      <RecordFormSheet
        mode={formMode}
        collection={collection}
        onClose={() => setFormMode(null)}
        onSubmit={handleSubmit}
        onDelete={(record) => setDeleting([record])}
      />
      <DeleteRecordsDialog records={deleting} collection={collection} onClose={() => setDeleting(null)} onDone={handleDeleted} />
    </div>
  );
}
