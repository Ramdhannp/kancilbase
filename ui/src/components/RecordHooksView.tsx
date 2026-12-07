import { useMemo, useState } from "react";
import { AlertTriangle, ArrowRight, Code2, Webhook } from "lucide-react";
import type { HookFile, RecordEvent } from "@/data/hooks";
import { chainKey, EVENT_COLUMNS, hookedCollections, recordHookChains } from "@/lib/hooks";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

interface RecordHooksViewProps {
  files: HookFile[];
  /** Collection yang ada di database (urutan tampil). */
  collections: { name: string; isSystem: boolean }[];
  onOpen: (file: string, line: number) => void;
}

const OPS = ["Create", "Update", "Delete"] as const;

/** Daftar hook data (onRecord*) yang disusun otomatis dari isi kb_hooks/. */
export function RecordHooksView({ files, collections, onOpen }: RecordHooksViewProps) {
  const chains = useMemo(() => recordHookChains(files), [files]);
  const [hideEmpty, setHideEmpty] = useState(true);
  const [selected, setSelected] = useState<{ collection: string; event: RecordEvent } | null>(null);

  const known = new Set(collections.map((c) => c.name));
  const referenced = hookedCollections(files);
  // Hook untuk collection yang tidak ada tetap ditampilkan supaya salah ketik terlihat.
  const unknown = referenced.filter((n) => !known.has(n));
  const rows = [...collections.filter((c) => !c.isSystem).map((c) => c.name), ...unknown];
  const countFor = (name: string) => EVENT_COLUMNS.reduce((n, c) => n + (chains.get(chainKey(name, c.event))?.length ?? 0), 0);
  const visibleRows = hideEmpty ? rows.filter((n) => countFor(n) > 0) : rows;
  const total = [...chains.values()].reduce((n, l) => n + l.length, 0);
  const inactive = files.filter((f) => f.status === "error");

  const detail = selected ? chains.get(chainKey(selected.collection, selected.event)) ?? [] : [];
  const detailCol = selected ? EVENT_COLUMNS.find((c) => c.event === selected.event) : undefined;

  return (
    <div className="space-y-4">
      <p className="max-w-3xl text-[13px] text-fg-muted">
        Daftar ini disusun otomatis dari semua pendaftaran <span className="font-mono">onRecord*</span> di file hooks yang berhasil dimuat. Hook untuk event yang sama
        dijalankan berurutan menurut path file (alfabet), lalu urutan di dalam file.
      </p>

      {inactive.length > 0 && (
        <p className="flex gap-2 rounded-md border border-accent/30 bg-accent-soft px-3 py-2.5 text-xs text-accent" role="status">
          <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
          <span>
            Hook di <span className="font-mono">{inactive.map((f) => f.path).join(", ")}</span> tidak ikut terdaftar karena file gagal dimuat.
          </span>
        </p>
      )}

      <section aria-labelledby="record-matrix-title" className="rounded-lg border border-border bg-surface">
        <div className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-2.5">
          <h2 id="record-matrix-title" className="text-sm font-semibold">
            Hook per collection
          </h2>
          <span className="font-mono text-xs text-fg-muted">{total} hook</span>
          <label className="ml-auto flex items-center gap-2 text-xs text-fg-muted">
            <input type="checkbox" checked={hideEmpty} onChange={(e) => setHideEmpty(e.target.checked)} className="size-3.5 accent-primary" />
            Sembunyikan collection tanpa hook
          </label>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[44rem] border-collapse text-xs">
            <caption className="sr-only">Jumlah hook data per collection dan event; pilih sel untuk melihat urutan eksekusi.</caption>
            <thead>
              <tr className="border-b border-border">
                <th scope="col" rowSpan={2} className="px-4 py-2 text-left font-medium text-fg-muted">
                  Collection
                </th>
                {OPS.map((op) => (
                  <th key={op} scope="colgroup" colSpan={2} className="border-l border-border px-2 pt-2 text-center font-medium">
                    {op}
                  </th>
                ))}
              </tr>
              <tr className="border-b border-border">
                {EVENT_COLUMNS.map((c) => (
                  <th key={c.event} scope="col" className={cn("px-2 pb-2 text-center font-mono text-[11px] font-normal text-fg-muted", c.phase === "before" && "border-l border-border")}>
                    {c.phase}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {visibleRows.length === 0 ? (
                <tr>
                  <td colSpan={7} className="px-4 py-6 text-center text-fg-muted">
                    Belum ada hook data. Tambahkan <span className="font-mono">onRecordBeforeCreate("posts", …)</span> di folder hooks.
                  </td>
                </tr>
              ) : (
                visibleRows.map((name) => (
                  <tr key={name}>
                    <th scope="row" className="px-4 py-2 text-left font-mono font-medium">
                      <span className="flex items-center gap-2">
                        {name}
                        {!known.has(name) && (
                          <Badge tone="danger" title="Tidak ada collection dengan nama ini; hook tidak akan pernah terpanggil.">
                            tidak ada
                          </Badge>
                        )}
                      </span>
                    </th>
                    {EVENT_COLUMNS.map((c) => {
                      const n = chains.get(chainKey(name, c.event))?.length ?? 0;
                      const active = selected?.collection === name && selected.event === c.event;
                      return (
                        <td key={c.event} className={cn("px-2 py-1.5 text-center", c.phase === "before" && "border-l border-border")}>
                          {n ? (
                            <button
                              type="button"
                              onClick={() => setSelected(active ? null : { collection: name, event: c.event })}
                              aria-pressed={active}
                              aria-label={`${name} ${c.event}: ${n} hook`}
                              className={cn(
                                "min-w-8 rounded-md px-2 py-1 font-mono font-semibold",
                                active ? "bg-sidebar text-white" : c.phase === "before" ? "bg-info-soft text-info hover:ring-1 hover:ring-info" : "bg-primary-soft text-primary hover:ring-1 hover:ring-primary",
                              )}
                            >
                              {n}
                            </button>
                          ) : (
                            <span className="text-fg-muted/50" aria-label="tidak ada">
                              —
                            </span>
                          )}
                        </td>
                      );
                    })}
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </section>

      {selected && detailCol && (
        <section aria-labelledby="chain-title" className="rounded-lg border border-border bg-surface p-4">
          <div className="flex flex-wrap items-center gap-2">
            <Webhook className="size-4 text-fg-muted" aria-hidden="true" />
            <h2 id="chain-title" className="font-mono text-sm font-semibold">
              {selected.event}("{selected.collection}")
            </h2>
            <Badge tone={detailCol.phase === "before" ? "info" : "primary"}>{detailCol.phase === "before" ? "di dalam transaksi" : "setelah COMMIT"}</Badge>
          </div>
          <p className="mt-1 text-xs text-fg-muted">
            {detailCol.phase === "before"
              ? "Berjalan setelah pre-check rule lolos. Error atau throw di hook mana pun membatalkan request dan me-ROLLBACK transaksi; hook berikutnya tidak dijalankan."
              : "Berjalan setelah data tersimpan. Error dicatat di log tetapi tidak membatalkan data yang sudah tersimpan."}
          </p>
          <ol className="mt-3 flex flex-wrap items-center gap-2">
            {detail.map((h, i) => (
              <li key={`${h.file}:${h.line}`} className="flex items-center gap-2">
                {i > 0 && <ArrowRight className="size-3.5 text-fg-muted" aria-hidden="true" />}
                <Button size="sm" onClick={() => onOpen(h.file, h.line)} title="Buka kode di tab File">
                  <span className="grid size-4 place-items-center rounded-full bg-surface-muted font-mono text-[10px]">{i + 1}</span>
                  <Code2 aria-hidden="true" />
                  <span className="font-mono">
                    {h.file}:{h.line}
                  </span>
                </Button>
              </li>
            ))}
          </ol>
        </section>
      )}
    </div>
  );
}
