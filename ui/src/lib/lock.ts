// Ringkasan status kunci collection dari kelima rule-nya.
import type { RuleOperation, Rules } from "@/data/types";

export type LockLevel = "locked" | "partial" | "open";

export interface LockStatus {
  level: LockLevel;
  label: string;
  /** Operasi yang masih terkunci (rule kosong = hanya superuser). */
  locked: RuleOperation[];
  /** Operasi yang terbuka untuk siapa pun (@public). */
  publicOps: RuleOperation[];
  description: string;
}

const OPS: RuleOperation[] = ["list", "view", "create", "update", "delete"];

export function lockStatus(rules: Rules): LockStatus {
  const locked = OPS.filter((op) => rules[op] === null);
  const publicOps = OPS.filter((op) => rules[op]?.trim() === "@public");
  if (locked.length === OPS.length) {
    return { level: "locked", label: "Terkunci", locked, publicOps, description: "Semua rule kosong: hanya superuser yang bisa membaca dan menulis." };
  }
  if (locked.length === 0) {
    return {
      level: "open",
      label: "Terbuka",
      locked,
      publicOps,
      description: publicOps.length === OPS.length ? "Semua operasi publik — siapa pun bisa membaca dan menulis." : "Semua operasi punya rule; tidak ada yang khusus superuser.",
    };
  }
  return { level: "partial", label: "Sebagian", locked, publicOps, description: `Masih khusus superuser: ${locked.join(", ")}.` };
}
