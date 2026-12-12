import { describe, expect, it } from "vitest";
import { SSEParser, type SSEMessage } from "../src/index.js";

function parse(chunks: string[]) {
  const msgs: SSEMessage[] = [];
  const retries: number[] = [];
  const p = new SSEParser({ onMessage: (m) => msgs.push(m), onRetry: (ms) => retries.push(ms) });
  chunks.forEach((c) => p.push(c));
  return { msgs, retries };
}

describe("SSEParser", () => {
  it("pesan server: retry, connect, event dengan id, komentar ping", () => {
    const { msgs, retries } = parse([
      'retry: 2500\nevent: connect\ndata: {"clientId":"c1"}\n\n',
      ": ping\n\n",
      'id: 42\nevent: posts\ndata: {"action":"create"}\n\n',
    ]);
    expect(retries).toEqual([2500]);
    expect(msgs).toEqual([
      { event: "connect", data: '{"clientId":"c1"}', id: undefined },
      { event: "posts", data: '{"action":"create"}', id: "42" },
    ]);
  });

  it("id tidak diwariskan ke pesan berikutnya (connect/reset tidak punya id)", () => {
    const { msgs } = parse(["id: 7\nevent: a\ndata: 1\n\nevent: reset\ndata: {}\n\n"]);
    expect(msgs.map((m) => m.id)).toEqual(["7", undefined]);
  });

  it("potongan di tengah baris, di antara CR dan LF, dan di tengah karakter multibyte tetap utuh", () => {
    const whole = "id: 5\r\nevent: posts\r\ndata: {\"t\":\"héllo 😀\"}\r\n\r\n";
    const bytes = new TextEncoder().encode(whole);
    for (let cut = 1; cut < bytes.length; cut++) {
      const dec = new TextDecoder();
      const { msgs } = parse([dec.decode(bytes.slice(0, cut), { stream: true }), dec.decode(bytes.slice(cut), { stream: true })]);
      expect(msgs, `cut ${cut}`).toEqual([{ event: "posts", data: '{"t":"héllo 😀"}', id: "5" }]);
    }
    const { msgs } = parse(whole.split("")); // satu karakter per potongan
    expect(msgs.length).toBe(1);
  });

  it("CR saja dan LF saja sebagai pemisah baris; data multibaris digabung dengan LF", () => {
    expect(parse(["event: a\rdata: x\rdata: y\r\r"]).msgs).toEqual([{ event: "a", data: "x\ny", id: undefined }]);
    expect(parse(["data: 1\ndata:\ndata: 3\n\n"]).msgs[0]?.data).toBe("1\n\n3");
  });

  it("tanpa spasi setelah titik dua; event default 'message'; pesan tanpa data diabaikan; retry tidak numerik diabaikan", () => {
    const { msgs, retries } = parse(["data:tanpa-spasi\n\n", "event: kosong\n\n", "retry: abc\nretry: 1500\n\n"]);
    expect(msgs).toEqual([{ event: "message", data: "tanpa-spasi", id: undefined }]);
    expect(retries).toEqual([1500]);
  });

  it("id berisi NUL diabaikan; baris tanpa titik dua dianggap nama field (spec)", () => {
    const { msgs } = parse(["id: a\0b\ndata: x\n\n", "data\n\n"]);
    expect(msgs[0]).toEqual({ event: "message", data: "x", id: undefined });
    expect(msgs[1]).toEqual({ event: "message", data: "", id: undefined }); // "data" tanpa nilai = data kosong, tetap dikirim (sesuai spec)
  });
});
