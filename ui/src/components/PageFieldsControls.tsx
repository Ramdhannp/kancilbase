import type { ReactNode } from "react";
import { ChevronLeft, ChevronRight, Columns3, GitFork, Hash } from "lucide-react";
import type { Collection } from "@/data/types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";

export const PER_PAGE_OPTIONS = [10, 30, 50, 100, 500];

const split = (v: string) =>
  v
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);

function Chip({ checked, onChange, children, title }: { checked: boolean; onChange: (v: boolean) => void; children: ReactNode; title?: string }) {
  return (
    <label
      title={title}
      className={cn(
        "inline-flex cursor-pointer items-center gap-1.5 rounded-full border px-2.5 py-1 font-mono text-xs transition-colors has-focus-visible:outline-2 has-focus-visible:outline-primary",
        checked ? "border-primary bg-primary-soft text-primary" : "border-border text-fg-muted hover:border-border-strong hover:text-fg",
      )}
    >
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} className="sr-only" />
      {children}
    </label>
  );
}

interface PageFieldsControlsProps {
  collection: Collection;
  query: Record<string, string>;
  onChange: (patch: Record<string, string>) => void;
}

/** Kontrol page/perPage, pilihan kolom (`fields`), dan relasi yang di-expand. */
export function PageFieldsControls({ collection, query, onChange }: PageFieldsControlsProps) {
  const visible = collection.fields.filter((f) => !f.hidden);
  const relations = visible.filter((f) => f.type === "relation");
  const page = Math.max(1, Number(query.page) || 1);
  const selected = split(query.fields);
  const expanded = split(query.expand);
  const hidden = collection.fields.filter((f) => f.hidden);

  function toggleField(name: string, on: boolean) {
    const current = selected.length ? selected : visible.map((f) => f.name); // kosong = semua kolom
    const next = visible.map((f) => f.name).filter((n) => (n === name ? on : current.includes(n)));
    if (next.length === 0) return; // minimal satu kolom
    // Semua dipilih sama artinya dengan tanpa parameter fields.
    onChange({ fields: next.length === visible.length ? "" : next.join(",") });
  }

  function toggleExpand(name: string, on: boolean) {
    onChange({ expand: (on ? [...expanded, name] : expanded.filter((n) => n !== name)).join(",") });
  }

  return (
    <div className="space-y-4">
      {/* Pagination */}
      <section aria-labelledby="page-heading" className="flex flex-wrap items-end gap-4">
        <div>
          <h3 id="page-heading" className="mb-1.5 flex items-center gap-1.5 font-mono text-xs font-semibold">
            <Hash className="size-3.5 text-fg-muted" aria-hidden="true" />
            page
          </h3>
          <div className="flex items-center gap-1">
            <Button size="icon" onClick={() => onChange({ page: String(page - 1) })} disabled={page <= 1} aria-label="Halaman sebelumnya">
              <ChevronLeft />
            </Button>
            <Input
              id="q-page"
              value={query.page}
              onChange={(e) => onChange({ page: e.target.value.replace(/[^\d]/g, "") })}
              inputMode="numeric"
              className="w-16 text-center font-mono"
              aria-label="Nomor halaman"
            />
            <Button size="icon" onClick={() => onChange({ page: String(page + 1) })} aria-label="Halaman berikutnya">
              <ChevronRight />
            </Button>
          </div>
        </div>
        <div>
          <label htmlFor="q-perPage" className="mb-1.5 block font-mono text-xs font-semibold">
            perPage
          </label>
          <select
            id="q-perPage"
            value={query.perPage}
            onChange={(e) => onChange({ perPage: e.target.value, page: "1" })}
            className="h-8 rounded-md border border-border bg-surface px-2 font-mono text-[13px]"
          >
            {PER_PAGE_OPTIONS.map((n) => (
              <option key={n} value={String(n)}>
                {n}
              </option>
            ))}
          </select>
        </div>
        <p className="pb-2 text-xs text-fg-muted">Maksimal 500 record per halaman.</p>
      </section>

      {/* Pilih kolom */}
      <section aria-labelledby="fields-heading" className="space-y-1.5">
        <div className="flex items-center gap-2">
          <Columns3 className="size-3.5 text-fg-muted" aria-hidden="true" />
          <h3 id="fields-heading" className="font-mono text-xs font-semibold">
            fields
          </h3>
          <span className="text-xs text-fg-muted">{selected.length ? `${selected.length} dari ${visible.length} kolom` : "semua kolom"}</span>
          {selected.length > 0 && (
            <button type="button" onClick={() => onChange({ fields: "" })} className="ml-auto text-xs text-primary hover:underline">
              Pilih semua
            </button>
          )}
        </div>
        <div className="flex flex-wrap gap-1.5" role="group" aria-labelledby="fields-heading">
          {visible.map((f) => (
            <Chip key={f.name} checked={selected.length === 0 || selected.includes(f.name)} onChange={(on) => toggleField(f.name, on)}>
              {f.name}
            </Chip>
          ))}
        </div>
        {hidden.length > 0 && (
          <p className="text-xs text-fg-muted">
            Field hidden (<span className="font-mono">{hidden.map((f) => f.name).join(", ")}</span>) tidak pernah dikirim, jadi tidak bisa dipilih.
          </p>
        )}
      </section>

      {/* Expand relasi */}
      {relations.length > 0 && (
        <section aria-labelledby="expand-heading" className="space-y-1.5">
          <div className="flex items-center gap-2">
            <GitFork className="size-3.5 text-fg-muted" aria-hidden="true" />
            <h3 id="expand-heading" className="font-mono text-xs font-semibold">
              expand
            </h3>
            <span className="text-xs text-fg-muted">Ikut ambil record relasi (bila rule view-nya lolos)</span>
          </div>
          <div className="flex flex-wrap gap-1.5" role="group" aria-labelledby="expand-heading">
            {relations.map((f) => (
              <Chip key={f.name} checked={expanded.includes(f.name)} onChange={(on) => toggleExpand(f.name, on)} title={`→ ${f.relationTo}`}>
                {f.name}
                <span className="opacity-60">→ {f.relationTo}</span>
              </Chip>
            ))}
          </div>
        </section>
      )}
    </div>
  );
}

/** Navigasi halaman di bawah response list. */
export function ResponsePager({ page, totalPages, totalItems, onGo, disabled }: { page: number; totalPages: number; totalItems: number; onGo: (page: number) => void; disabled?: boolean }) {
  return (
    <nav aria-label="Halaman hasil" className="flex items-center gap-2 text-xs text-fg-muted">
      <Button size="sm" onClick={() => onGo(page - 1)} disabled={disabled || page <= 1}>
        <ChevronLeft aria-hidden="true" />
        Sebelumnya
      </Button>
      <span>
        Halaman <span className="font-mono text-fg">{page}</span> dari <span className="font-mono text-fg">{totalPages}</span> ·{" "}
        <span className="font-mono text-fg">{totalItems}</span> record
      </span>
      <Button size="sm" onClick={() => onGo(page + 1)} disabled={disabled || page >= totalPages}>
        Berikutnya
        <ChevronRight aria-hidden="true" />
      </Button>
    </nav>
  );
}
