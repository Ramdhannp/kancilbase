import { useEffect, useRef, useState } from "react";
import { Columns3 } from "lucide-react";
import type { Field } from "@/data/types";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/CopyButton";
import { FieldTypeIcon } from "@/components/FieldTypeIcon";

const storageKey = (collection: string) => `kb_columns_hidden_${collection}`;

/** Kolom yang disembunyikan di grid record, disimpan per collection di localStorage. */
export function useHiddenColumns(collection: string, fields: Field[]) {
  const [hidden, setHidden] = useState<string[]>(() => {
    try {
      const raw = JSON.parse(localStorage.getItem(storageKey(collection)) ?? "[]");
      return Array.isArray(raw) ? raw.filter((n): n is string => typeof n === "string") : [];
    } catch {
      return [];
    }
  });
  // Abaikan nama field yang sudah dihapus/diganti; minimal satu kolom tetap tampil.
  const valid = hidden.filter((n) => fields.some((f) => f.name === n));
  const effective = valid.length >= fields.length ? [] : valid;
  const update = (next: string[]) => {
    setHidden(next);
    try {
      if (next.length) localStorage.setItem(storageKey(collection), JSON.stringify(next));
      else localStorage.removeItem(storageKey(collection));
    } catch {
      /* penyimpanan penuh/diblokir: tetap berlaku untuk sesi ini */
    }
  };
  return [effective, update] as const;
}

interface ColumnPickerProps {
  fields: Field[];
  hidden: string[];
  onChange: (hidden: string[]) => void;
}

/** Tombol "Kolom" + popover centang; menampilkan padanan parameter `?fields=` API. */
export function ColumnPicker({ fields, hidden, onChange }: ColumnPickerProps) {
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const shown = fields.filter((f) => !hidden.includes(f.name));
  const fieldsParam = hidden.length ? shown.map((f) => f.name).join(",") : "";

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (!rootRef.current?.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  return (
    <div ref={rootRef} className="relative">
      <Button onClick={() => setOpen((o) => !o)} aria-expanded={open} aria-controls="column-picker" aria-haspopup="true">
        <Columns3 aria-hidden="true" />
        Kolom
        {hidden.length > 0 && (
          <span className="rounded-full bg-primary-soft px-1.5 font-mono text-[11px]" aria-label={`${shown.length} dari ${fields.length} kolom tampil`}>
            {shown.length}/{fields.length}
          </span>
        )}
      </Button>
      {open && (
        <div id="column-picker" className="absolute top-full left-0 z-30 mt-1 w-72 rounded-md border border-border bg-surface shadow-lg">
          <fieldset className="max-h-72 overflow-auto p-1.5">
            <legend className="sr-only">Kolom yang ditampilkan</legend>
            {fields.map((f) => {
              const checked = !hidden.includes(f.name);
              const last = checked && shown.length === 1;
              return (
                <label
                  key={f.name}
                  className="flex cursor-pointer items-center gap-2 rounded-sm px-2 py-1.5 text-[13px] hover:bg-surface-muted has-disabled:cursor-not-allowed has-disabled:opacity-60"
                  title={last ? "Minimal satu kolom harus tampil" : undefined}
                >
                  <input
                    type="checkbox"
                    checked={checked}
                    disabled={last}
                    onChange={(e) => onChange(e.target.checked ? hidden.filter((n) => n !== f.name) : [...hidden, f.name])}
                    className="size-3.5 accent-primary"
                  />
                  <FieldTypeIcon type={f.type} className="size-3.5 text-fg-muted" />
                  <span className="min-w-0 flex-1 truncate font-mono">{f.name}</span>
                </label>
              );
            })}
          </fieldset>
          <div className="space-y-1.5 border-t border-border px-3 py-2">
            {fieldsParam ? (
              <div className="flex items-center gap-1">
                <code className="min-w-0 flex-1 truncate font-mono text-[11px] text-fg-muted" title={`?fields=${fieldsParam}`}>
                  ?fields={fieldsParam}
                </code>
                <CopyButton text={`fields=${fieldsParam}`} label="Salin" />
              </div>
            ) : (
              <p className="text-[11px] text-fg-muted">Semua kolom tampil — setara tanpa parameter <span className="font-mono">fields</span>.</p>
            )}
            <div className="flex justify-between">
              <button type="button" onClick={() => onChange([])} disabled={hidden.length === 0} className="text-xs whitespace-nowrap text-primary hover:underline disabled:text-fg-muted disabled:no-underline">
                Tampilkan semua
              </button>
              <button
                type="button"
                onClick={() => onChange(fields.filter((f) => f.system && f.name !== "id").map((f) => f.name))}
                className="text-xs whitespace-nowrap text-fg-muted hover:text-fg hover:underline"
              >
                Sembunyikan kolom sistem
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
