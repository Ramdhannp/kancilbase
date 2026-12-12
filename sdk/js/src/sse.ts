export interface SSEMessage {
  event: string;
  data: string;
  /** Nilai baris `id:` pada pesan ini saja (tidak diwariskan ke pesan berikutnya). */
  id?: string;
}

export interface SSEHandlers {
  onMessage(m: SSEMessage): void;
  /** Nilai `retry:` (ms). */
  onRetry(ms: number): void;
}

/**
 * Parser text/event-stream (WHATWG): menerima potongan teks sembarang (batas potongan boleh di tengah baris, termasuk
 * antara CR dan LF), mengabaikan komentar (`: ping`), menggabung `data:` multibaris, dan tidak mengirim pesan tanpa data.
 */
export class SSEParser {
  private buf = "";
  private event = "";
  private data = "";
  private hasData = false;
  private id: string | undefined;
  /** Potongan sebelumnya berakhir di CR: LF di awal potongan ini adalah separuh CRLF yang sama. */
  private skipLF = false;

  constructor(private readonly h: SSEHandlers) {}

  push(chunk: string): void {
    if (this.skipLF) {
      this.skipLF = false;
      if (chunk.startsWith("\n")) chunk = chunk.slice(1);
    }
    if (chunk === "") return;
    this.skipLF = chunk.endsWith("\r");
    const lines = (this.buf + chunk).split(/\r\n|\r|\n/);
    this.buf = lines.pop() ?? "";
    for (const line of lines) this.line(line);
  }

  private line(line: string): void {
    if (line === "") return this.dispatch();
    if (line.startsWith(":")) return;
    const i = line.indexOf(":");
    const field = i < 0 ? line : line.slice(0, i);
    let value = i < 0 ? "" : line.slice(i + 1);
    if (value.startsWith(" ")) value = value.slice(1);
    switch (field) {
      case "event":
        this.event = value;
        break;
      case "data":
        this.data += value + "\n";
        this.hasData = true;
        break;
      case "id":
        if (!value.includes("\0")) this.id = value;
        break;
      case "retry":
        if (/^\d+$/.test(value)) this.h.onRetry(Number(value));
        break;
    }
  }

  private dispatch(): void {
    const { event, data, hasData, id } = this;
    this.event = this.data = "";
    this.hasData = false;
    this.id = undefined;
    if (!hasData) return;
    this.h.onMessage({ event: event || "message", data: data.endsWith("\n") ? data.slice(0, -1) : data, id });
  }
}
