import { CornerDownRight, GitFork, Lock } from "lucide-react";
import type { Collection } from "@/data/types";
import { cn } from "@/lib/utils";

/** Tingkat yang ditawarkan di UI (server menerima sampai 6 lewat tulis manual). */
const UI_DEPTH = 3;

const split = (v: string) =>
  v
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);

interface ExpandPickerProps {
  collection: Collection;
  collections: Collection[];
  value: string;
  onChange: (v: string) => void;
}

/** Pilih relasi yang ikut diambil, termasuk relasi tersarang (mis. post.owner). */
export function ExpandPicker({ collection, collections, value, onChange }: ExpandPickerProps) {
  const paths = split(value);
  const set = new Set(paths);

  function toggle(path: string, on: boolean) {
    let next: string[];
    if (on) {
      // Path tersarang menggantikan induknya: "post.owner" sudah ikut meng-expand "post".
      const parents = path.split(".").map((_, i, a) => a.slice(0, i + 1).join("."));
      next = [...paths.filter((p) => !parents.includes(p)), path];
    } else {
      // Mematikan sebuah node juga mematikan turunannya, tapi induknya tetap ter-expand.
      const parent = path.includes(".") ? path.slice(0, path.lastIndexOf(".")) : null;
      next = paths.filter((p) => p !== path && !p.startsWith(`${path}.`));
      if (parent && !next.some((p) => p === parent || p.startsWith(`${parent}.`))) next.push(parent);
    }
    onChange(next.join(","));
  }

  const active = (path: string) => set.has(path) || paths.some((p) => p.startsWith(`${path}.`));

  function level(c: Collection, prefix: string, depth: number) {
    const relations = c.fields.filter((f) => f.type === "relation" && !f.hidden);
    if (relations.length === 0) return null;
    return (
      <ul className={cn("space-y-1.5", depth > 0 && "mt-1.5 ml-4 border-l border-border pl-3")}>
        {relations.map((f) => {
          const path = prefix ? `${prefix}.${f.name}` : f.name;
          const on = active(path);
          const target = collections.find((x) => x.name === f.relationTo);
          return (
            <li key={path}>
              <label
                className={cn(
                  "inline-flex cursor-pointer items-center gap-1.5 rounded-full border px-2.5 py-1 font-mono text-xs transition-colors has-focus-visible:outline-2 has-focus-visible:outline-primary",
                  on ? "border-primary bg-primary-soft text-primary" : "border-border text-fg-muted hover:border-border-strong hover:text-fg",
                )}
              >
                <input type="checkbox" checked={on} onChange={(e) => toggle(path, e.target.checked)} className="sr-only" />
                {depth > 0 && <CornerDownRight className="size-3 opacity-60" aria-hidden="true" />}
                {f.name}
                <span className="opacity-60">→ {f.relationTo}</span>
                {target?.rules.view === null && (
                  <span title={`Rule view ${target.name} kosong: relasi ini dilewati untuk pemanggil selain superuser`}>
                    <Lock className="size-3 text-accent" aria-hidden="true" />
                    <span className="sr-only">(view {target.name} terkunci)</span>
                  </span>
                )}
              </label>
              {on && target && depth + 1 < UI_DEPTH && level(target, path, depth + 1)}
            </li>
          );
        })}
      </ul>
    );
  }

  const tree = level(collection, "", 0);
  if (!tree) return null;

  return (
    <section aria-labelledby="expand-heading" className="space-y-1.5">
      <div className="flex flex-wrap items-center gap-2">
        <GitFork className="size-3.5 text-fg-muted" aria-hidden="true" />
        <h3 id="expand-heading" className="font-mono text-xs font-semibold">
          expand
        </h3>
        <span className="text-xs text-fg-muted">Ikut ambil record relasi, boleh bertingkat. Relasi yang rule view-nya tidak lolos dilewati.</span>
      </div>
      <div role="group" aria-labelledby="expand-heading">
        {tree}
      </div>
      {value && <code className="inline-block rounded-sm bg-surface-muted px-1.5 py-0.5 font-mono text-[11px] text-fg-muted">expand={value}</code>}
    </section>
  );
}
