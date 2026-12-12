import { inject } from "vitest";
import { KancilBase, type KancilBaseOptions } from "../dist/index.js";

export * from "../dist/index.js";
export const baseUrl = () => inject("baseUrl");

let n = 0;
export const uniq = (p = "x") => `${p}${Date.now().toString(36)}${(n++).toString(36)}`;

export function client(opts: KancilBaseOptions = {}): KancilBase {
  return new KancilBase(baseUrl(), opts);
}

/** Daftarkan pengguna baru lewat SDK dan kembalikan klien yang sudah login. */
export async function newUser(prefix = "u"): Promise<{ pb: KancilBase; email: string; password: string; id: string }> {
  const email = `${uniq(prefix)}@contoh.id`;
  const password = "rahasia-panjang-123";
  const pb = client();
  await pb.collection("users").create({ email, password, passwordConfirm: password });
  const s = await pb.collection("users").authWithPassword(email, password);
  return { pb, email, password, id: String(s.record.id) };
}

export const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

/** Tunggu sampai `fn` mengembalikan nilai truthy (polling pendek). */
export async function waitFor<T>(fn: () => T | undefined | false | null, ms = 10_000, what = "kondisi"): Promise<T> {
  const end = Date.now() + ms;
  for (;;) {
    const v = fn();
    if (v) return v;
    if (Date.now() > end) throw new Error(`waitFor: ${what} tidak terpenuhi dalam ${ms} ms`);
    await sleep(25);
  }
}

// PNG 1×1 valid.
export const PNG = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==", "base64");
