import { useEffect, useId, useRef, useState, type KeyboardEvent } from "react";
import { Check, ChevronsUpDown, Loader2, Search, X } from "lucide-react";
import type { Field } from "@/data/types";
import { fetchFieldOptions, type FieldOption } from "@/lib/fieldOptions";
import { cn } from "@/lib/utils";

interface RelationPickerProps {
  /** id collection pemilik field (untuk endpoint options). */
  collectionId: string;
  field: Field;
  value: string;
  onChange: (id: string) => void;
  id?: string;
  invalid?: boolean;
  describedBy?: string;
  /** Label aksesibel bila tidak ada <label htmlFor>. */
  ariaLabel?: string;
  className?: string;
}

/**
 * Combobox untuk field relation: cari record tujuan berdasarkan label atau awalan id,
 * memakai kontrak endpoint options (q, ids, limit, hasMore).
 */
export function RelationPicker({ collectionId, field, value, onChange, id, invalid, describedBy, ariaLabel, className }: RelationPickerProps) {
  const autoId = useId();
  const baseId = id ?? autoId;
  const listId = `${baseId}-list`;
  const [open, setOpen] = useState(false);
  const [q, setQ] = useState("");
  const [items, setItems] = useState<FieldOption[]>([]);
  const [hasMore, setHasMore] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [active, setActive] = useState(0);
  const [selected, setSelected] = useState<FieldOption | null>(null);
  const rootRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  // Label untuk id terpilih (ids=), termasuk id yang sudah tidak ada.
  useEffect(() => {
    if (!value) {
      setSelected(null);
      return;
    }
    if (selected?.value === value) return;
    let live = true;
    fetchFieldOptions(collectionId, field, { ids: [value] })
      .then((r) => live && setSelected(r.items[0] ?? { value, label: "" }))
      .catch(() => live && setSelected({ value, label: "" }));
    return () => {
      live = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value, field.relationTo, collectionId]);

  // Pencarian (debounce) saat popup terbuka.
  useEffect(() => {
    if (!open) return;
    let live = true;
    setLoading(true);
    const t = setTimeout(() => {
      fetchFieldOptions(collectionId, field, { q })
        .then((r) => {
          if (!live) return;
          setItems(r.items);
          setHasMore(r.hasMore);
          setError(null);
          setActive(0);
        })
        .catch((e: Error) => live && setError(e.message))
        .finally(() => live && setLoading(false));
    }, 150);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [open, q, field, collectionId]);

  // Klik di luar menutup popup.
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (!rootRef.current?.contains(e.target as Node)) close();
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, [open]);

  function close() {
    setOpen(false);
    setQ("");
  }

  function pick(o: FieldOption) {
    setSelected(o);
    onChange(o.value);
    close();
  }

  function openPopup() {
    setOpen(true);
    requestAnimationFrame(() => inputRef.current?.focus());
  }

  function onKey(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setActive((i) => Math.min(i + 1, items.length - 1));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActive((i) => Math.max(i - 1, 0));
    } else if (e.key === "Enter") {
      e.preventDefault();
      if (items[active]) pick(items[active]);
    } else if (e.key === "Escape") {
      // Jangan ikut menutup sheet/dialog induk.
      e.preventDefault();
      e.stopPropagation();
      close();
    }
  }

  const missing = value && selected?.value === value && selected.label === "";
  const display = !value ? "" : selected?.value === value ? selected.label || value : value;

  return (
    <div ref={rootRef} className={cn("relative min-w-0", className)}>
      <div
        className={cn(
          "flex h-9 w-full items-center gap-1 rounded-md border border-border bg-surface pr-1 text-[13px]",
          invalid && "border-danger",
          open && "ring-2 ring-primary/30",
        )}
      >
        <button
          type="button"
          id={baseId}
          onClick={() => (open ? close() : openPopup())}
          aria-haspopup="listbox"
          aria-expanded={open}
          aria-controls={open ? listId : undefined}
          aria-invalid={invalid || undefined}
          aria-describedby={describedBy}
          aria-label={ariaLabel ? `${ariaLabel}: ${display || "kosong"}` : undefined}
          className="flex h-full min-w-0 flex-1 items-center gap-2 px-2.5 text-left"
        >
          {value ? (
            <>
              <span className={cn("min-w-0 truncate", missing && "text-danger")}>{missing ? "Record tidak ditemukan" : display}</span>
              <span className="shrink-0 font-mono text-[11px] text-fg-muted">{value.slice(0, 8)}</span>
            </>
          ) : (
            <span className="text-fg-muted">— pilih {field.relationTo} —</span>
          )}
          <ChevronsUpDown className="ml-auto size-3.5 shrink-0 text-fg-muted" aria-hidden="true" />
        </button>
        {value && (
          <button
            type="button"
            onClick={() => {
              setSelected(null);
              onChange("");
            }}
            className="grid size-7 shrink-0 place-items-center rounded-sm text-fg-muted hover:bg-surface-muted hover:text-fg"
            aria-label="Kosongkan relasi"
          >
            <X className="size-3.5" />
          </button>
        )}
      </div>

      {open && (
        <div className="absolute z-30 mt-1 w-full min-w-64 rounded-md border border-border bg-surface shadow-lg">
          <div className="flex items-center gap-2 border-b border-border px-2.5">
            <Search className="size-3.5 shrink-0 text-fg-muted" aria-hidden="true" />
            <input
              ref={inputRef}
              role="combobox"
              aria-expanded="true"
              aria-controls={listId}
              aria-activedescendant={items[active] ? `${listId}-${active}` : undefined}
              aria-autocomplete="list"
              aria-label={`Cari ${field.relationTo}`}
              value={q}
              onChange={(e) => setQ(e.target.value)}
              onKeyDown={onKey}
              placeholder={`Cari ${field.relationTo} (label atau awalan id)…`}
              className="h-9 min-w-0 flex-1 bg-transparent text-[13px] outline-none"
            />
            {loading && <Loader2 className="size-3.5 shrink-0 animate-spin text-fg-muted" aria-label="Memuat" />}
          </div>
          <ul id={listId} role="listbox" aria-label={`Record ${field.relationTo}`} className="max-h-60 overflow-auto p-1">
            {error && <li className="px-2.5 py-2 text-xs text-danger">{error}</li>}
            {!error && !loading && items.length === 0 && <li className="px-2.5 py-2 text-xs text-fg-muted">Tidak ada record yang cocok.</li>}
            {items.map((o, i) => (
              <li
                key={o.value}
                id={`${listId}-${i}`}
                role="option"
                aria-selected={o.value === value}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => pick(o)}
                onMouseEnter={() => setActive(i)}
                className={cn("flex cursor-pointer items-center gap-2 rounded-sm px-2.5 py-1.5 text-[13px]", i === active && "bg-surface-muted")}
              >
                <Check className={cn("size-3.5 shrink-0", o.value === value ? "text-primary" : "invisible")} aria-hidden="true" />
                <span className="min-w-0 flex-1 truncate">{o.label}</span>
                <span className="shrink-0 font-mono text-[11px] text-fg-muted">{o.value.slice(0, 8)}</span>
              </li>
            ))}
          </ul>
          {hasMore && <p className="border-t border-border px-2.5 py-1.5 text-[11px] text-fg-muted">Masih ada record lain — ketik untuk mempersempit.</p>}
        </div>
      )}
    </div>
  );
}
