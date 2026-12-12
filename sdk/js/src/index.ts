export { KancilBase, buildQuery } from "./client.js";
export type { Fetch, KancilBaseOptions, Query, QueryValue, SendOptions } from "./client.js";
export { KancilError, errorFromResponse, isKancilError } from "./errors.js";
export type { ErrorData, KancilErrorInit } from "./errors.js";
export { MemoryAuthStore } from "./authStore.js";
export type { AuthChangeListener, AuthState, AuthStore } from "./authStore.js";

export const VERSION = "0.5.0-alpha.0";
