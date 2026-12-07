import { useState } from "react";
import { AlertTriangle, ShieldAlert } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogFooter, DialogHeader } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import type { Impact } from "@/lib/migrationImpact";
import { cn } from "@/lib/utils";

export interface RiskyChange {
  title: string;
  description: string;
  /** Kata yang harus diketik ulang untuk konfirmasi, mis. nama collection atau file. */
  confirmWord: string;
  risks: Impact[];
  /** Ada rule yang nilainya di database berbeda dari "sebelum" di file migrasi. */
  ruleConflicts: Impact[];
  actionLabel: string;
}

interface RiskyChangeDialogProps {
  change: RiskyChange | null;
  onCancel: () => void;
  onConfirm: (opts: { force: boolean }) => void;
}

/** Konfirmasi berlapis sebelum perubahan yang bisa menghapus data atau menimpa rule. */
export function RiskyChangeDialog({ change, onCancel, onConfirm }: RiskyChangeDialogProps) {
  return (
    <Dialog open={!!change} onClose={onCancel} labelledBy="risky-title" className="max-w-lg">
      {change && <Body change={change} onCancel={onCancel} onConfirm={onConfirm} />}
    </Dialog>
  );
}

function Body({ change, onCancel, onConfirm }: { change: RiskyChange; onCancel: () => void; onConfirm: (opts: { force: boolean }) => void }) {
  const [typed, setTyped] = useState("");
  const [backup, setBackup] = useState(false);
  const [force, setForce] = useState(false);
  const destructive = change.risks.filter((r) => r.severity === "danger");
  const needsBackup = destructive.length > 0;
  const ok = typed.trim() === change.confirmWord && (!needsBackup || backup) && (change.ruleConflicts.length === 0 || force);

  return (
    <>
      <DialogHeader
        id="risky-title"
        title={
          <span className="flex items-center gap-2">
            <ShieldAlert className="size-5 text-danger" aria-hidden="true" />
            {change.title}
          </span>
        }
        description={change.description}
        onClose={onCancel}
      />
      <DialogBody>
        {destructive.length > 0 && (
          <div className="space-y-2">
            <p className="text-[13px] font-medium">Data yang akan hilang permanen</p>
            <ul className="divide-y divide-danger/20 rounded-md border border-danger/30 bg-danger-soft/50">
              {destructive.map((r, i) => (
                <li key={i} className="flex items-center justify-between gap-3 px-3 py-2 text-xs">
                  <span className="font-mono text-danger">{r.title}</span>
                  {r.rows !== undefined && <span className="shrink-0 font-mono font-semibold text-danger">{r.rows} baris</span>}
                </li>
              ))}
            </ul>
            <p className="text-xs text-fg-muted">Struktur bisa dikembalikan dengan migrasi baru, tapi isi yang sudah terhapus tidak.</p>
          </div>
        )}

        {change.ruleConflicts.length > 0 && (
          <div className="space-y-2">
            <p className="text-[13px] font-medium">Rule di database berbeda dari file</p>
            <ul className="space-y-1.5">
              {change.ruleConflicts.map((r, i) => (
                <li key={i} className="flex gap-2 rounded-md border border-accent/30 bg-accent-soft/60 px-3 py-2 text-xs text-accent">
                  <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
                  <span>
                    <span className="font-mono font-semibold">
                      {r.table}.{r.column}
                    </span>{" "}
                    — {r.detail}
                  </span>
                </li>
              ))}
            </ul>
            <label className="flex items-start gap-2 text-[13px]">
              <input type="checkbox" checked={force} onChange={(e) => setForce(e.target.checked)} className="mt-0.5 size-4 accent-danger" />
              <span>
                Timpa rule yang diubah di database dengan isi file <span className="font-mono text-xs text-fg-muted">(--force)</span>
              </span>
            </label>
          </div>
        )}

        {needsBackup && (
          <label className="flex items-start gap-2 text-[13px]">
            <input type="checkbox" checked={backup} onChange={(e) => setBackup(e.target.checked)} className="mt-0.5 size-4 accent-danger" />
            <span>Saya sudah punya backup database yang bisa dipulihkan.</span>
          </label>
        )}

        <div className="space-y-1.5">
          <label htmlFor="risky-confirm" className="block text-[13px]">
            Ketik <span className="rounded-sm bg-surface-muted px-1.5 py-0.5 font-mono text-xs font-semibold select-all">{change.confirmWord}</span> untuk melanjutkan
          </label>
          <Input
            id="risky-confirm"
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            autoComplete="off"
            spellCheck={false}
            className={cn("font-mono", typed && typed.trim() !== change.confirmWord && "border-danger")}
            aria-invalid={typed !== "" && typed.trim() !== change.confirmWord ? true : undefined}
          />
        </div>
      </DialogBody>
      <DialogFooter>
        <Button onClick={onCancel}>Batal</Button>
        <Button variant="danger" disabled={!ok} onClick={() => onConfirm({ force })}>
          {change.actionLabel}
        </Button>
      </DialogFooter>
    </>
  );
}
