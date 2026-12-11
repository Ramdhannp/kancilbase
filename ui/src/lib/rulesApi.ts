import type { Collection, RuleLogEntry, RuleOperation, Rules } from "@/data/types";
import type { RuleCheck, RuleProblem } from "@/lib/ruleCheck";
import { api } from "@/lib/http";
import { toCollection, type ApiCollection } from "@/lib/schemaApi";

// Aturan Akses lewat /api/admin/collections/{id}/rules* dan /api/admin/rules/history (internal/api/rules.go).

interface ServerIssue {
  message: string;
  pos: number;
}
interface ServerCheck {
  valid: boolean;
  error?: ServerIssue;
  warnings?: ServerIssue[];
}

const problem = (i: ServerIssue): RuleProblem => ({ message: i.message, pos: i.pos >= 0 ? i.pos : undefined });

/** POST …/rules/validate: validasi di server (parser yang sama dengan evaluasi); posisi galat ikut dikembalikan. */
export async function validateRules(collectionId: string, rules: Partial<Record<RuleOperation, string | null>>, signal?: AbortSignal): Promise<Partial<Record<RuleOperation, RuleCheck>>> {
  const res = await api.post<Record<string, ServerCheck>>(`/api/admin/collections/${encodeURIComponent(collectionId)}/rules/validate`, { rules }, { signal });
  const out: Partial<Record<RuleOperation, RuleCheck>> = {};
  for (const [op, c] of Object.entries(res)) out[op as RuleOperation] = { error: c.error ? problem(c.error) : null, warnings: (c.warnings ?? []).map(problem) };
  return out;
}

export interface SaveRulesResult {
  collection: Collection;
  warnings: string[];
}

/** PATCH …/rules: hanya operasi yang dikirim berubah; `reason` dicatat di audit. */
export async function saveRules(collectionId: string, rules: Partial<Rules>, reason: string): Promise<SaveRulesResult> {
  const res = await api.patch<{ collection: ApiCollection; warnings?: string[] }>(`/api/admin/collections/${encodeURIComponent(collectionId)}/rules`, { rules, reason: reason.trim() || undefined });
  return { collection: toCollection(res.collection), warnings: res.warnings ?? [] };
}

interface ServerChange {
  id: string;
  collectionId: string;
  op: RuleOperation;
  before: string | null;
  after: string | null;
  actor: string;
  at: string;
  env?: string;
  reason?: string;
  recordedIn?: string;
}

export interface RuleHistoryPage {
  logs: RuleLogEntry[];
  total: number;
}

const toEntry = (c: ServerChange): RuleLogEntry => ({ id: c.id, collectionId: c.collectionId, op: c.op, before: c.before, after: c.after, actor: c.actor, at: c.at, reason: c.reason, env: c.env, recordedIn: c.recordedIn });

/** GET /api/admin/rules/history: perubahan rule semua collection, terbaru dulu (hingga 200). */
export async function fetchRuleHistory(signal?: AbortSignal): Promise<RuleHistoryPage> {
  const r = await api.get<{ items: ServerChange[]; total: number }>("/api/admin/rules/history", { query: { limit: 200 }, signal });
  return { logs: r.items.map(toEntry), total: r.total };
}
