/** Isi `data` pada error baku server; galat per field berbentuk `data.<field>.message`. */
export type ErrorData = Record<string, unknown>;

export interface KancilErrorInit {
  status: number;
  code?: number;
  message: string;
  data?: ErrorData;
  requestId?: string;
  retryAfter?: number;
  cause?: unknown;
}

/**
 * Error baku SDK untuk semua kegagalan permintaan. Server membalas `{code, message, data}`
 * (PRD 2.3); bentuk itu dipertahankan di sini.
 *
 * - `status`: status HTTP; `0` bila permintaan tidak sampai ke server (jaringan, dibatalkan, timeout).
 * - `code`: nilai `code` di badan error server (sama dengan status untuk error HTTP baku).
 * - `data`: rincian. Sub-kode berbentuk string (mis. `confirmation_required`) ada di `data.code`, dibaca lewat `reason`.
 */
export class KancilError extends Error {
  readonly status: number;
  readonly code: number;
  readonly data: ErrorData;
  /** Nilai header `X-Request-Id`, untuk dicocokkan dengan log server. */
  readonly requestId?: string;
  /** Detik tunggu dari header `Retry-After` (biasanya pada 429). */
  readonly retryAfter?: number;

  constructor(init: KancilErrorInit) {
    super(init.message, init.cause === undefined ? undefined : { cause: init.cause });
    this.name = "KancilError";
    this.status = init.status;
    this.code = init.code ?? init.status;
    this.data = init.data ?? {};
    this.requestId = init.requestId;
    this.retryAfter = init.retryAfter;
  }

  /** Sub-kode string dari server (`data.code`), mis. `not_superuser`, `schema_locked`. */
  get reason(): string | undefined {
    return typeof this.data.code === "string" ? this.data.code : undefined;
  }

  /** Pesan galat per field (`data.<field>.message`), umumnya pada 400. */
  get fieldErrors(): Record<string, string> {
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(this.data)) {
      if (v && typeof v === "object" && typeof (v as { message?: unknown }).message === "string") {
        out[k] = (v as { message: string }).message;
      }
    }
    return out;
  }

  /** Rincian per field dari `data.<field>`: `message` plus sub-kode `code` bila ada (mis. `invalid_filter`, `invalid_sort`). */
  get fieldDetails(): Record<string, { message: string; code?: string; [k: string]: unknown }> {
    const out: Record<string, { message: string; code?: string }> = {};
    for (const [k, v] of Object.entries(this.data)) {
      if (v && typeof v === "object" && typeof (v as { message?: unknown }).message === "string") out[k] = v as { message: string; code?: string };
    }
    return out;
  }

  /** Tidak ada respons dari server (jaringan putus, dibatalkan, atau timeout). */
  get isNetwork(): boolean {
    return this.status === 0;
  }
  /** Dibatalkan oleh pemanggil lewat `AbortSignal` (bukan timeout). */
  get isAbort(): boolean {
    return this.status === 0 && this.data.aborted === true;
  }
  get isBadRequest(): boolean {
    return this.status === 400;
  }
  get isUnauthorized(): boolean {
    return this.status === 401;
  }
  get isForbidden(): boolean {
    return this.status === 403;
  }
  get isNotFound(): boolean {
    return this.status === 404;
  }
  get isRateLimited(): boolean {
    return this.status === 429;
  }

  toJSON(): Record<string, unknown> {
    return { name: this.name, status: this.status, code: this.code, message: this.message, data: this.data, requestId: this.requestId };
  }
}

export function isKancilError(e: unknown): e is KancilError {
  return e instanceof KancilError;
}

function parseRetryAfter(res: Response, data: ErrorData): number | undefined {
  const h = Number(res.headers.get("Retry-After"));
  if (Number.isFinite(h) && h > 0) return h;
  const d = Number(data.retryAfter);
  return Number.isFinite(d) && d > 0 ? d : undefined;
}

/** Ubah respons non-2xx jadi KancilError; badan non-JSON (proxy, 502) mendapat pesan generik. */
export async function errorFromResponse(res: Response): Promise<KancilError> {
  let body: unknown = null;
  try {
    body = await res.json();
  } catch {
    // bukan JSON
  }
  const b = (body && typeof body === "object" ? body : {}) as { code?: unknown; message?: unknown; data?: unknown };
  const data = b.data && typeof b.data === "object" && !Array.isArray(b.data) ? (b.data as ErrorData) : {};
  return new KancilError({
    status: res.status,
    code: typeof b.code === "number" ? b.code : res.status,
    message: typeof b.message === "string" && b.message ? b.message : `Permintaan gagal (${res.status}).`,
    data,
    requestId: res.headers.get("X-Request-Id") ?? undefined,
    retryAfter: parseRetryAfter(res, data),
  });
}
