// Tipe endpoint REST per collection (PRD bagian 2.3). Isinya dibangun server: lihat lib/previewApi.ts.
import type { RuleOperation } from "@/data/types";

export const BASE_URL = "http://localhost:8090";

export type HttpMethod = "GET" | "POST" | "PATCH" | "DELETE";

export interface Endpoint {
  id: string;
  method: HttpMethod;
  path: string;
  title: string;
  /** Operasi rule yang menjaga endpoint ini (tidak ada untuk endpoint auth). */
  op?: RuleOperation;
  description: string;
  curl: string;
  /** Contoh pemanggilan dengan fetch bawaan browser/Node. */
  fetch: string;
  /** Contoh dengan JS SDK `kancilbase` (rilis v0.5). */
  sdk: string;
  responseStatus: string;
  response: string | null;
  statuses: { code: number; text: string }[];
}

export type Access = { kind: "locked" | "public" | "login" | "conditional"; label: string };

export function ruleAccess(rule: string | null): Access {
  if (rule === null) return { kind: "locked", label: "Hanya superuser" };
  const r = rule.trim();
  if (r === "@public") return { kind: "public", label: "Publik" };
  if (/^@request\.auth\.id\s*!=\s*""$/.test(r)) return { kind: "login", label: "Harus login" };
  return { kind: "conditional", label: "Bersyarat" };
}
