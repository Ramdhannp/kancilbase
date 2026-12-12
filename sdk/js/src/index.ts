export { KancilBase, buildQuery } from "./client.js";
export type { Fetch, KancilBaseOptions, Query, QueryValue, SendOptions } from "./client.js";
export { KancilError, errorFromResponse, isKancilError } from "./errors.js";
export type { ErrorData, KancilErrorInit } from "./errors.js";
export { DEFAULT_STORAGE_KEY, LocalStorageAuthStore, MemoryAuthStore } from "./authStore.js";
export { RecordService } from "./collection.js";
export type { AuthMethods, OAuth2Options, OAuth2PopupOptions } from "./collection.js";
export type { AuthChangeListener, AuthState, AuthStore } from "./authStore.js";

export const VERSION = "0.5.0-alpha.0";
