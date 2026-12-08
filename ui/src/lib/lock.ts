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

export interface PublicAccess {
  /** Operasi baca yang @public (list/view). */
  read: RuleOperation[];
  /** Operasi tulis yang @public: siapa pun bisa mengubah data. */
  write: RuleOperation[];
  /** `create` publik di collection auth = pendaftaran akun (wajar, bukan risiko). */
  signup: boolean;
}

/** Ringkasan operasi yang terbuka untuk siapa pun (`@public`), dipisah baca vs tulis. */
export function publicAccess(c: { type: string; rules: Rules }): PublicAccess {
  const pub = (op: RuleOperation) => c.rules[op]?.trim() === "@public";
  const signup = c.type === "auth" && pub("create");
  return {
    read: (["list", "view"] as const).filter(pub),
    write: (["create", "update", "delete"] as const).filter((op) => pub(op) && !(op === "create" && signup)),
    signup,
  };
}

/** Akhiran teks untuk <option>: <select> tidak bisa memuat ikon, jadi status kunci ditulis. */
export function lockedSuffix(c: { rules: Rules }, op: RuleOperation | "all" = "all"): string {
  if (op === "all") return lockStatus(c.rules).level === "locked" ? " · terkunci" : "";
  return c.rules[op] === null ? ` · ${op} terkunci` : "";
}
