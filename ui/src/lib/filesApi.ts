import { ApiError, api, refreshAccessToken } from "@/lib/http";
import { getAccessToken } from "@/lib/sessionStore";
import type { FileOwner, FileStatus, FileSummary, StorageDriver, StoredFile } from "@/data/files";
import type { StorageSettings } from "@/data/storage";

// Klien API berkas: daftar admin, unggah (XHR dengan progres), URL, hapus, dan pengaturan storage.

interface ServerFile {
  id: string;
  originalName: string;
  mimeType: string;
  sizeBytes: number;
  driver: StorageDriver;
  status: FileStatus;
  isPublic: boolean;
  targetCollection: string | null;
  targetField: string | null;
  uploadedBy: { collection: string; id: string } | null;
  record: FileOwner | null;
  createdAt: string;
  attachedAt: string | null;
  deleteRequestedAt: string | null;
  deletedAt: string | null;
}

function toFile(f: ServerFile): StoredFile {
  return {
    id: f.id,
    name: f.originalName,
    mime: f.mimeType,
    size: f.sizeBytes,
    driver: f.driver,
    status: f.status,
    collection: f.targetCollection ?? f.record?.collection ?? "",
    field: f.targetField ?? f.record?.field ?? "",
    owner: f.record ?? undefined,
    public: f.isPublic,
    uploadedBy: f.uploadedBy ? `${f.uploadedBy.collection}:${f.uploadedBy.id}` : "",
    uploadedAt: f.createdAt,
    deleteRequestedAt: f.deleteRequestedAt ?? undefined,
    deletedAt: f.deletedAt ?? undefined,
  };
}

export interface FilesFilter {
  status?: FileStatus;
  collection?: string;
  field?: string;
  driver?: StorageDriver;
  q?: string;
  page: number;
  perPage: number;
}

export interface FilesPageData {
  page: number;
  perPage: number;
  totalItems: number;
  totalPages: number;
  items: StoredFile[];
  summary: FileSummary;
}

/** GET /api/admin/files: metadata saja; ringkasan memakai semua saringan kecuali status. */
export async function fetchFiles(f: FilesFilter, signal?: AbortSignal): Promise<FilesPageData> {
  const res = await api.get<Omit<FilesPageData, "items"> & { items: ServerFile[] }>("/api/admin/files", { query: { ...f }, signal });
  return { ...res, items: res.items.map(toFile) };
}

export interface FileLink {
  url: string;
  public: boolean;
  /** ms epoch; null untuk berkas publik. */
  expiresAt: number | null;
  expiresIn: number;
}

/** GET /api/files/{id}/url: URL publik, atau URL bertanda tangan berumur pendek (umur ditentukan server). */
export async function fetchFileLink(id: string, signal?: AbortSignal): Promise<FileLink> {
  const res = await api.get<{ url: string; expiresAt: string | null; expiresIn: number; public: boolean }>(`/api/files/${encodeURIComponent(id)}/url`, { signal });
  return { url: res.url, public: res.public, expiresIn: res.expiresIn, expiresAt: res.expiresAt ? new Date(res.expiresAt).getTime() : null };
}

/** DELETE /api/files/{id}: berkas dilepas dari record (bila terpasang) lalu dihapus fisik oleh pembersih. */
export function deleteFile(id: string): Promise<void> {
  return api.del(`/api/files/${encodeURIComponent(id)}`);
}

export interface UploadedFile {
  id: string;
  name: string;
  mimeType: string;
  size: number;
  status: FileStatus;
  collection: string;
  field: string;
  public: boolean;
  createdAt: string;
}

function parseError(xhr: XMLHttpRequest): ApiError {
  let body: { message?: string; data?: Record<string, unknown> } = {};
  try {
    body = JSON.parse(xhr.responseText);
  } catch {
    /* bukan JSON */
  }
  const retry = Number(xhr.getResponseHeader("Retry-After"));
  return new ApiError(xhr.status, body.message ?? `Server menjawab ${xhr.status}.`, body.data ?? {}, Number.isFinite(retry) && retry > 0 ? retry : undefined);
}

/** Pesan jelas untuk galat unggah yang lazim: 413 terlalu besar, 415 tipe ditolak, 429 dibatasi, 503 storage mati. */
export function uploadErrorMessage(e: unknown): string {
  if (!(e instanceof ApiError)) return e instanceof Error ? e.message : "Unggahan gagal.";
  switch (e.status) {
    case 0:
      return "Koneksi terputus saat mengunggah.";
    case 413:
      return `Berkas terlalu besar: ${e.message}`;
    case 415:
      return `Tipe berkas ditolak: ${e.message}`;
    case 429:
      return e.retryAfter ? `Terlalu banyak unggahan. Coba lagi dalam ${e.retryAfter} detik.` : e.message;
    case 503:
      return `Penyimpanan tidak tersedia: ${e.message}`;
    default:
      return e.message;
  }
}

function xhrUpload(collection: string, field: string, file: File, token: string | null, onProgress: (pct: number) => void, signal?: AbortSignal): Promise<UploadedFile> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", `/api/files?collection=${encodeURIComponent(collection)}&field=${encodeURIComponent(field)}`);
    if (token) xhr.setRequestHeader("Authorization", `Bearer ${token}`);
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) onProgress(Math.min(100, (e.loaded / e.total) * 100));
    };
    xhr.onerror = () => reject(new ApiError(0, "Tidak bisa menghubungi server."));
    xhr.onabort = () => reject(new DOMException("Dibatalkan", "AbortError"));
    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          onProgress(100);
          resolve(JSON.parse(xhr.responseText) as UploadedFile);
        } catch {
          reject(new ApiError(xhr.status, "Jawaban server tidak terbaca."));
        }
      } else reject(parseError(xhr));
    };
    signal?.addEventListener("abort", () => xhr.abort(), { once: true });
    const form = new FormData();
    form.append("file", file);
    xhr.send(form);
  });
}

/**
 * POST /api/files?collection=&field=: unggah satu berkas dengan progres (XHR; fetch belum punya progres unggah).
 * 401 → token dirotasi sekali lalu diulang.
 */
export async function uploadFile(collection: string, field: string, file: File, onProgress: (pct: number) => void, signal?: AbortSignal): Promise<UploadedFile> {
  try {
    return await xhrUpload(collection, field, file, getAccessToken(), onProgress, signal);
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      const fresh = await refreshAccessToken();
      if (fresh) return xhrUpload(collection, field, file, fresh, onProgress, signal);
    }
    throw e;
  }
}

export function fetchStorageSettings(signal?: AbortSignal): Promise<StorageSettings> {
  return api.get<StorageSettings>("/api/admin/settings/storage", { signal });
}

export interface StoragePatch {
  driver?: StorageDriver;
  maxSizeMB?: number;
  postgresMaxSizeMB?: number;
  s3?: { endpoint?: string; region?: string; bucket?: string; prefix?: string; pathStyle?: boolean };
}

/** PATCH /api/admin/settings/storage; memilih driver s3 menguji koneksi + bucket di server lebih dulu. */
export function saveStorageSettings(p: StoragePatch): Promise<StorageSettings> {
  return api.patch<StorageSettings>("/api/admin/settings/storage", p);
}
