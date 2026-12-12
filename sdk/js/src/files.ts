import type { KancilBase } from "./client.js";
import { errorFromResponse, KancilError } from "./errors.js";

/** Metadata berkas (internal/files `File`). `status`: `pending` sampai dipasang ke record, lalu `attached`. */
export interface FileInfo {
  id: string;
  name: string;
  mimeType: string;
  size: number;
  sha256?: string;
  status: "pending" | "attached" | (string & {});
  collection: string;
  field: string;
  public: boolean;
  createdAt: string;
}

/** Respons `GET /api/files/{id}/url`. Berkas publik tidak punya token/kedaluwarsa (`expiresAt: null`). */
export interface FileUrl {
  url: string;
  token?: string;
  expiresAt: string | null;
  expiresIn: number;
  public: boolean;
}

/** Sumber berkas: `File`/`Blob` (peramban), `Buffer`/`Uint8Array`/`ArrayBuffer`, string, `ReadableStream`, atau stream Node (`fs.createReadStream`, apa pun yang `AsyncIterable`). */
export type FileSource = Blob | ArrayBuffer | ArrayBufferView | string | ReadableStream<Uint8Array> | AsyncIterable<Uint8Array | string>;

export interface UploadProgress {
  /** Byte berkas yang sudah terkirim. */
  loaded: number;
  /** Ukuran berkas bila diketahui (Blob, buffer, string, atau opsi `size`). */
  total?: number;
}

export interface UploadOptions {
  /** Nama berkas. Bawaan: `File.name`, selain itu `"file"`. */
  filename?: string;
  /** Jenis isi pada part multipart. Server mendeteksi jenis dari isi, jadi ini hanya informasi. */
  contentType?: string;
  /** Ukuran stream bila diketahui: memungkinkan server menolak berkas terlalu besar (413) sebelum membaca body, dan `total` di progress. */
  size?: number;
  /** Peramban: lewat `XMLHttpRequest` (fetch belum punya progress unggah). Node: dihitung dari byte stream yang dikirim. */
  onProgress?: (p: UploadProgress) => void;
  signal?: AbortSignal;
}

export type FileErrorKind = "too_large" | "mime_not_allowed" | "rate_limited" | "pending_quota" | "empty" | "interrupted" | "storage_unavailable";

/**
 * Galat unggah berkas bertipe (turunan `KancilError`: status, data, requestId tetap ada):
 * - `too_large` (413): `maxBytes`, `limit` (`field` | `global` | `postgres`)
 * - `mime_not_allowed` (415): `detected` (jenis hasil deteksi isi), `allowed` (whitelist field)
 * - `rate_limited` (429, `retryAfter`) dan `pending_quota` (429): terlalu banyak unggahan / berkas pending
 * - `empty`, `interrupted` (400), `storage_unavailable` (503)
 */
export class FileUploadError extends KancilError {
  readonly kind: FileErrorKind;
  readonly maxBytes?: number;
  readonly limit?: string;
  readonly detected?: string;
  readonly allowed?: string[];

  constructor(kind: FileErrorKind, e: KancilError) {
    super({ status: e.status, code: e.code, message: e.message, data: e.data, requestId: e.requestId, retryAfter: e.retryAfter, cause: e.cause });
    this.name = "FileUploadError";
    this.kind = kind;
    const d = e.data;
    if (typeof d.maxBytes === "number") this.maxBytes = d.maxBytes;
    if (typeof d.limit === "string") this.limit = d.limit;
    if (typeof d.detected === "string") this.detected = d.detected;
    if (Array.isArray(d.allowed)) this.allowed = d.allowed.filter((x): x is string => typeof x === "string");
  }
}

export function isFileUploadError(e: unknown): e is FileUploadError {
  return e instanceof FileUploadError;
}

function classify(e: KancilError): FileErrorKind | undefined {
  switch (e.reason) {
    case "file_too_large": return "too_large";
    case "mime_not_allowed": return "mime_not_allowed";
    case "rate_limited": return "rate_limited";
    case "pending_quota": return "pending_quota";
    case "upload_interrupted": return "interrupted";
    case "storage_unavailable": return "storage_unavailable";
  }
  if (e.status === 413) return "too_large"; // mis. batas dari reverse proxy tanpa badan baku
  if (e.status === 415) return "mime_not_allowed";
  if (e.status === 400 && /kosong/i.test(e.fieldErrors.file ?? "")) return "empty";
  return undefined;
}

const enc = new TextEncoder();
const CACHE_MAX = 500;

async function* chunks(src: FileSource): AsyncGenerator<Uint8Array> {
  const toBytes = (c: Uint8Array | string): Uint8Array => (typeof c === "string" ? enc.encode(c) : c instanceof Uint8Array ? c : new Uint8Array(c as ArrayBufferLike));
  if (typeof src === "string") yield enc.encode(src);
  else if (src instanceof ArrayBuffer) yield new Uint8Array(src);
  else if (ArrayBuffer.isView(src)) yield new Uint8Array(src.buffer, src.byteOffset, src.byteLength);
  else if (typeof Blob !== "undefined" && src instanceof Blob) yield* chunks(src.stream() as ReadableStream<Uint8Array>);
  else if (typeof ReadableStream !== "undefined" && src instanceof ReadableStream) {
    const r = src.getReader();
    try {
      for (;;) {
        const { value, done } = await r.read();
        if (done) return;
        yield toBytes(value);
      }
    } finally {
      r.releaseLock();
    }
  } else for await (const c of src as AsyncIterable<Uint8Array | string>) yield toBytes(c);
}

function knownSize(src: FileSource, hint?: number): number | undefined {
  if (hint !== undefined) return hint;
  if (typeof src === "string") return enc.encode(src).length;
  if (src instanceof ArrayBuffer || ArrayBuffer.isView(src)) return src.byteLength;
  if (typeof Blob !== "undefined" && src instanceof Blob) return src.size;
  return undefined;
}

const isBrowser = () => typeof (globalThis as { window?: unknown }).window !== "undefined" && typeof (globalThis as { document?: unknown }).document !== "undefined";
const isFiniteSource = (s: FileSource) => typeof s === "string" || s instanceof ArrayBuffer || ArrayBuffer.isView(s) || (typeof Blob !== "undefined" && s instanceof Blob);
const quoteName = (n: string) => n.replace(/\r/g, "%0D").replace(/\n/g, "%0A").replace(/"/g, "%22");

/** Modul berkas: unggah, URL (bertanda tangan), hapus. Berkas diunggah dulu (`pending`), lalu id-nya diisikan ke field `file` record. */
export class FileService {
  private cache = new Map<string, { value: FileUrl; until: number }>();
  private inflight = new Map<string, Promise<FileUrl>>();

  constructor(private readonly client: KancilBase) {}

  /**
   * Unggah satu berkas ke field `file` collection (`POST /api/files?collection=&field=`, multipart part `file`).
   * Mengembalikan metadata; pasang ke record dengan `pb.collection(c).create({ [field]: info.id })`
   * (field `maxFiles > 1`: array id, urutan = urutan tersimpan). Berkas yang tak pernah dipasang dibersihkan server.
   * Galat: `FileUploadError` (413/415/429/…) atau `KancilError` (401, 403, 404, 400 …).
   */
  async upload(collection: string, field: string, file: FileSource, o: UploadOptions = {}): Promise<FileInfo> {
    const name = o.filename ?? (typeof file === "object" && file && "name" in file && typeof (file as { name: unknown }).name === "string" ? (file as { name: string }).name : "file");
    const type = o.contentType ?? (typeof Blob !== "undefined" && file instanceof Blob && file.type ? file.type : "application/octet-stream");
    const query = { collection, field };
    try {
      if (o.onProgress && isBrowser() && typeof XMLHttpRequest !== "undefined" && isFiniteSource(file)) return await this.uploadXhr(query, file, name, type, o);
      if (isFiniteSource(file) && !o.onProgress) return await this.client.send<FileInfo>("/api/files", { method: "POST", query, body: this.formData(file, name, type), signal: o.signal });
      if (isBrowser()) return await this.upload(collection, field, await this.toBlob(file, type), { ...o, filename: name }); // fetch stream tak didukung luas di peramban
      return await this.uploadStream(query, file, name, type, o);
    } catch (e) {
      if (e instanceof KancilError && !(e instanceof FileUploadError)) {
        const kind = classify(e);
        if (kind) throw new FileUploadError(kind, e);
      }
      throw e;
    }
  }

  /** Unggah beberapa berkas berurutan (hasil dalam urutan yang sama; cocok untuk field `maxFiles > 1`). Satu gagal → berhenti; yang sudah naik tetap `pending` dan dibersihkan server bila tak dipasang. */
  async uploadMany(collection: string, field: string, files: FileSource[], o: Omit<UploadOptions, "filename" | "contentType" | "size"> = {}): Promise<FileInfo[]> {
    const out: FileInfo[] = [];
    for (const f of files) out.push(await this.upload(collection, field, f, o));
    return out;
  }

  /**
   * URL berkas untuk `<img src>`/unduhan: bertanda tangan berumur pendek untuk berkas privat, polos untuk berkas publik.
   * Di-cache sampai mendekati kedaluwarsa (`force: true` melewati cache); panggilan bersamaan berbagi satu permintaan.
   */
  async getUrl(fileId: string, o: { force?: boolean; signal?: AbortSignal } = {}): Promise<string> {
    return (await this.getUrlInfo(fileId, o)).url;
  }

  /** Seperti `getUrl` tetapi mengembalikan seluruh respons (`expiresAt`, `expiresIn`, `public`, `token`). */
  getUrlInfo(fileId: string, o: { force?: boolean; signal?: AbortSignal } = {}): Promise<FileUrl> {
    // Kunci memuat identitas: berkas yang boleh dilihat satu akun belum tentu boleh dilihat akun lain.
    const s = this.client.authStore.get();
    const key = `${s ? `${s.collection}/${String(s.record.id)}` : ""}|${fileId}`;
    const hit = this.cache.get(key);
    if (hit && !o.force && hit.until > Date.now()) return Promise.resolve(hit.value);
    const pending = this.inflight.get(key);
    if (pending && !o.force) return pending;
    const p = this.client
      .send<FileUrl>(`/api/files/${encodeURIComponent(fileId)}/url`, { signal: o.signal })
      .then((v) => {
        // Berkas publik: URL tetap, simpan 1 jam. Bertanda tangan: lepas 10% (maks 30 dtk, min 1 dtk) sebelum kedaluwarsa.
        const ttl = v.public || v.expiresAt === null ? 3_600_000 : Math.max(Date.parse(v.expiresAt) - Date.now() - Math.min(30_000, v.expiresIn * 100), 0);
        if (this.cache.size >= CACHE_MAX) this.cache.delete(this.cache.keys().next().value!);
        this.cache.set(key, { value: v, until: Date.now() + ttl });
        return v;
      })
      .finally(() => {
        if (this.inflight.get(key) === p) this.inflight.delete(key);
      });
    this.inflight.set(key, p);
    return p;
  }

  /** Hapus berkas (204). Berkas terpasang: record pemilik ikut diperbarui (field dikosongkan / berkas keluar dari daftar), butuh akses `update`. */
  async delete(fileId: string, o: { signal?: AbortSignal } = {}): Promise<void> {
    await this.client.send(`/api/files/${encodeURIComponent(fileId)}`, { method: "DELETE", signal: o.signal });
    for (const k of [...this.cache.keys()]) if (k.endsWith(`|${fileId}`)) this.cache.delete(k);
  }

  /** Buang cache URL (mis. setelah logout). */
  clearUrlCache(): void {
    this.cache.clear();
  }

  // ---- internal -------------------------------------------------------------------------------

  private formData(file: FileSource, name: string, type: string): FormData {
    const fd = new FormData();
    const blob = typeof Blob !== "undefined" && file instanceof Blob ? file : new Blob([typeof file === "string" ? file : (file as ArrayBuffer | ArrayBufferView)] as BlobPart[], { type });
    fd.append("file", blob, name);
    return fd;
  }

  private async toBlob(file: FileSource, type: string): Promise<Blob> {
    const parts: Uint8Array[] = [];
    for await (const c of chunks(file)) parts.push(c);
    return new Blob(parts as BlobPart[], { type });
  }

  /** Stream (atau Node dengan progress): body multipart disusun sendiri supaya berkas tidak dimuat utuh di memori. */
  private async uploadStream(query: { collection: string; field: string }, file: FileSource, name: string, type: string, o: UploadOptions): Promise<FileInfo> {
    const boundary = `----kancilbase${Math.random().toString(16).slice(2)}${Date.now().toString(16)}`;
    const head = enc.encode(`--${boundary}\r\nContent-Disposition: form-data; name="file"; filename="${quoteName(name)}"\r\nContent-Type: ${type}\r\n\r\n`);
    const tail = enc.encode(`\r\n--${boundary}--\r\n`);
    const total = knownSize(file, o.size);
    const it = chunks(file)[Symbol.asyncIterator]();
    let loaded = 0;
    let state: "head" | "body" | "tail" = "head";
    const body = new ReadableStream<Uint8Array>({
      async pull(c) {
        if (state === "head") {
          state = "body";
          return c.enqueue(head);
        }
        if (state === "body") {
          const { value, done } = await it.next();
          if (!done) {
            loaded += value.byteLength;
            o.onProgress?.({ loaded, total });
            return c.enqueue(value);
          }
          state = "tail";
        }
        c.enqueue(tail);
        c.close();
      },
      async cancel() {
        await it.return?.(undefined);
      },
    });
    const headers: Record<string, string> = { "Content-Type": `multipart/form-data; boundary=${boundary}` };
    if (total !== undefined) headers["Content-Length"] = String(head.byteLength + total + tail.byteLength);
    const res = await this.client.sendRaw("/api/files", { method: "POST", query, body, headers, signal: o.signal });
    return (await res.json()) as FileInfo;
  }

  /** Peramban dengan progress: XMLHttpRequest (satu-satunya API yang melaporkan progres unggah). */
  private async uploadXhr(query: { collection: string; field: string }, file: FileSource, name: string, type: string, o: UploadOptions): Promise<FileInfo> {
    const total = knownSize(file, o.size);
    const send = (token: string | undefined) =>
      new Promise<Response>((resolve, reject) => {
        const xhr = new XMLHttpRequest();
        xhr.open("POST", this.client.url("/api/files", query));
        xhr.setRequestHeader("Accept", "application/json");
        if (token) xhr.setRequestHeader("Authorization", `Bearer ${token}`);
        xhr.upload.onprogress = (e) => o.onProgress?.({ loaded: total !== undefined ? Math.min(e.loaded, total) : e.loaded, total });
        xhr.onload = () => {
          const headers = new Headers();
          for (const line of xhr.getAllResponseHeaders().trim().split(/\r?\n/)) {
            const i = line.indexOf(":");
            if (i > 0) headers.append(line.slice(0, i).trim(), line.slice(i + 1).trim());
          }
          resolve(new Response(xhr.responseText, { status: xhr.status, headers }));
        };
        xhr.onerror = () => reject(new KancilError({ status: 0, message: "Tidak bisa menghubungi server. Periksa koneksi lalu coba lagi." }));
        xhr.onabort = () => reject(new KancilError({ status: 0, message: "Permintaan dibatalkan.", data: { aborted: true } }));
        const abort = () => xhr.abort();
        if (o.signal?.aborted) return abort();
        o.signal?.addEventListener("abort", abort, { once: true });
        xhr.send(this.formData(file, name, type));
      });
    const token = (await this.client.freshAuth())?.token;
    let res = await send(token);
    if (res.status === 401 && token) {
      const fresh = await this.client.refresh(token).catch(() => null);
      if (fresh) res = await send(fresh.token);
    }
    if (!res.ok) throw await errorFromResponse(res);
    return (await res.json()) as FileInfo;
  }
}
