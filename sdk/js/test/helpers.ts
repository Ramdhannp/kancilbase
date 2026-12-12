import { vi } from "vitest";
import type { AuthState } from "../src/index.js";

export const json = (status: number, body: unknown, headers: Record<string, string> = {}) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json; charset=utf-8", ...headers } });

export type Handler = (url: string, init: RequestInit) => Response | Promise<Response>;

export function mockFetch(handler: Handler) {
  return vi.fn(async (url: string, init?: RequestInit) => handler(url, init ?? {}));
}

export const callOf = (f: ReturnType<typeof mockFetch>, i: number): [string, RequestInit] => {
  const c = f.mock.calls[i]!;
  return [c[0], c[1] ?? {}];
};

export const bodyOf = (init: RequestInit): Record<string, unknown> => JSON.parse(String(init.body)) as Record<string, unknown>;

let seq = 0;
/** Respons login/refresh server (bentuk `authResponse` di internal/api/auth.go). */
export function authResponse(over: Partial<AuthState> = {}): AuthState {
  seq++;
  return {
    token: `access-${seq}`, refreshToken: `refresh-${seq}`, collection: "users", record: { id: "u1", email: "a@b.id" },
    expiresAt: new Date(Date.now() + 15 * 60_000).toISOString(), refreshExpiresAt: new Date(Date.now() + 30 * 86_400_000).toISOString(), ...over,
  };
}

export const authedHeader = (init: RequestInit) => (init.headers as Record<string, string>).Authorization;

// ---- server SSE tiruan -------------------------------------------------------------------------

const enc = new TextEncoder();

export class SseConn {
  cancelled = false;
  private ctl!: ReadableStreamDefaultController<Uint8Array>;
  readonly stream = new ReadableStream<Uint8Array>({ start: (c) => (this.ctl = c), cancel: () => void (this.cancelled = true) });
  constructor(readonly url: string, readonly headers: Record<string, string>) {}
  get query() { return new URL(this.url, "http://x").searchParams; }
  get topics() { return this.query.get("topics"); }
  get lastEventId() { return this.headers["Last-Event-ID"] ?? this.query.get("lastEventId") ?? undefined; }
  push(text: string) { if (!this.cancelled) this.ctl.enqueue(enc.encode(text)); }
  end() { try { this.ctl.close(); } catch { /* sudah ditutup */ } }
  fail(e: unknown) { try { this.ctl.error(e); } catch { /* sudah ditutup */ } }
  connect(heartbeatMs = 30000) { this.push(`retry: 1000\nevent: connect\ndata: ${JSON.stringify({ clientId: "c1", topics: (this.topics ?? "").split(","), heartbeatMs })}\n\n`); }
}

export const sse = {
  event: (id: number, collection: string, action: string, record: Record<string, unknown>, replay = false) =>
    `id: ${id}\nevent: ${collection}\ndata: ${JSON.stringify({ action, collection, record, ...(replay ? { replay: true } : {}) })}\n\n`,
  reset: () => `event: reset\ndata: ${JSON.stringify({ reason: "replay_incomplete", lastEventId: 1 })}\n\n`,
  disconnect: (reason: string) => `event: disconnect\ndata: ${JSON.stringify({ reason })}\n\n`,
};

/**
 * Server realtime tiruan. `respond` boleh menjawab sendiri (mis. 401); selain itu koneksi SSE dibuat dan disimpan di `conns`.
 * Permintaan lain (auth-refresh dll.) ditangani `other`.
 */
export function sseServer(opts: { respond?: (c: SseConn, n: number) => Response | undefined; other?: Handler } = {}) {
  const conns: SseConn[] = [];
  const f = mockFetch((url, init) => {
    if (!url.includes("/api/realtime")) return opts.other ? opts.other(url, init) : json(404, { code: 404, message: "x", data: {} });
    const c = new SseConn(url, { ...(init.headers as Record<string, string>) });
    conns.push(c);
    const custom = opts.respond?.(c, conns.length);
    if (custom) return custom;
    return new Response(c.stream, { status: 200, headers: { "Content-Type": "text/event-stream" } });
  });
  return { f, conns, last: () => conns[conns.length - 1]! };
}
