export { KancilBase, buildQuery } from "./client.js";
export type { Fetch, KancilBaseOptions, Query, QueryValue, SendOptions } from "./client.js";
export { KancilError, errorFromResponse, isKancilError } from "./errors.js";
export type { ErrorData, KancilErrorInit } from "./errors.js";
export { DEFAULT_STORAGE_KEY, LocalStorageAuthStore, MemoryAuthStore } from "./authStore.js";
export { RecordService } from "./collection.js";
export type { AuthCredentialUpdate, AuthMethods, BaseRecord, FullListOptions, ListOptions, ListResult, OAuth2Options, OAuth2PopupOptions, RecordOf, RecordOptions } from "./collection.js";
export { filter, filterLiteral, quoteString } from "./filter.js";
export type { FilterParams, FilterValue } from "./filter.js";
export type { AuthChangeListener, AuthState, AuthStore } from "./authStore.js";

export const VERSION = "0.5.0-alpha.0";
export { RealtimeService } from "./realtime.js";
export type { EventSourceLike, RealtimeAction, RealtimeEvent, RealtimeOptions, RealtimeStatus, SubscribeOptions, Unsubscribe } from "./realtime.js";
export { SSEParser } from "./sse.js";
export type { SSEMessage } from "./sse.js";
export { FileService, FileUploadError, isFileUploadError } from "./files.js";
export type { FileErrorKind, FileInfo, FileSource, FileUrl, UploadOptions, UploadProgress } from "./files.js";
