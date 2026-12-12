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
