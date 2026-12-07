import { useState } from "react";
import { Menu } from "lucide-react";
import { initialCollections } from "@/data/mock";
import { AppSidebar } from "@/components/AppSidebar";
import { CollectionList } from "@/components/CollectionList";
import { CollectionTypeIcon } from "@/components/CollectionTypeIcon";
import { RecordsTable } from "@/components/RecordsTable";
import { FieldsView } from "@/components/FieldsView";
import { RulesView } from "@/components/RulesView";
import { Badge } from "@/components/ui/badge";
import { cn } from "@/lib/utils";

type Tab = "records" | "fields" | "rules";

const tabs: { id: Tab; label: string }[] = [
  { id: "records", label: "Records" },
  { id: "fields", label: "Fields" },
  { id: "rules", label: "Rules" },
];

const typeLabel = { base: "base", auth: "auth", view: "view" } as const;

export default function App() {
  const [collections] = useState(initialCollections);
  const [selectedId, setSelectedId] = useState(collections[1].id);
  const [tab, setTab] = useState<Tab>("records");
  const [menuOpen, setMenuOpen] = useState(false);

  const selected = collections.find((c) => c.id === selectedId) ?? collections[0];

  return (
    <div className="flex h-full overflow-hidden">
      <AppSidebar open={menuOpen} onClose={() => setMenuOpen(false)} />

      <div className="hidden w-64 shrink-0 lg:block">
        <CollectionList collections={collections} selectedId={selected.id} onSelect={setSelectedId} />
      </div>

      <main className="flex min-w-0 flex-1 flex-col">
        {/* Bar atas khusus layar sempit: tombol menu + pemilih collection */}
        <div className="flex items-center gap-2 border-b border-border bg-surface px-3 py-2 lg:hidden">
          <button
            type="button"
            onClick={() => setMenuOpen(true)}
            className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg"
            aria-label="Buka menu"
            aria-expanded={menuOpen}
          >
            <Menu className="size-5" />
          </button>
          <label htmlFor="collection-picker" className="sr-only">
            Pilih collection
          </label>
          <select
            id="collection-picker"
            value={selected.id}
            onChange={(e) => setSelectedId(e.target.value)}
            className="h-8 min-w-0 flex-1 rounded-md border border-border bg-surface px-2 font-mono text-[13px]"
          >
            {collections.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name} ({c.records.length})
              </option>
            ))}
          </select>
        </div>

        {/* Header collection */}
        <header className="border-b border-border bg-surface px-4 pt-4">
          <div className="flex flex-wrap items-center gap-2">
            <CollectionTypeIcon collection={selected} className="size-5 text-fg-muted" />
            <h1 className="font-mono text-xl font-semibold">{selected.name}</h1>
            <Badge tone={selected.type === "auth" ? "info" : "neutral"}>{typeLabel[selected.type]}</Badge>
            {selected.isSystem && <Badge tone="accent">sistem</Badge>}
            <span className="text-xs text-fg-muted">
              <span className="font-mono">{selected.fields.length}</span> field ·{" "}
              <span className="font-mono">{selected.records.length}</span> record
            </span>
          </div>
          <div role="tablist" aria-label="Bagian collection" className="mt-3 -mb-px flex gap-1">
            {tabs.map((t) => (
              <button
                key={t.id}
                type="button"
                role="tab"
                id={`tab-${t.id}`}
                aria-selected={tab === t.id}
                aria-controls={`panel-${t.id}`}
                onClick={() => setTab(t.id)}
                className={cn(
                  "border-b-2 px-3 py-2 text-[13px] font-medium transition-colors",
                  tab === t.id ? "border-primary text-primary" : "border-transparent text-fg-muted hover:text-fg",
                )}
              >
                {t.label}
              </button>
            ))}
          </div>
        </header>

        <div role="tabpanel" id={`panel-${tab}`} aria-labelledby={`tab-${tab}`} className="flex min-h-0 flex-1 flex-col">
          {/* key: reset pencarian/urutan/halaman saat ganti collection */}
          {tab === "records" && <RecordsTable key={selected.id} collection={selected} />}
          {tab === "fields" && <FieldsView collection={selected} />}
          {tab === "rules" && <RulesView collection={selected} />}
        </div>
      </main>
    </div>
  );
}
