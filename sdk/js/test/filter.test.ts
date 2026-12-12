import { describe, expect, it } from "vitest";
import { filter, filterLiteral, KancilBase, quoteString } from "../src/index.js";

// Port setia lexString di internal/filter/lexer.go: kembalikan [nilai, byte terpakai] atau null bila kutip tak tertutup.
function lexString(src: string, start: number): [string, number] | null {
  const bytes = new TextEncoder().encode(src);
  const quote = bytes[start];
  const out: number[] = [];
  for (let i = start + 1; i < bytes.length; i++) {
    const c = bytes[i]!;
    if (c === 0x5c && i + 1 < bytes.length) {
      i++;
      out.push(bytes[i]!);
    } else if (c === quote) {
      return [new TextDecoder().decode(new Uint8Array(out)), i - start + 1];
    } else out.push(c);
  }
  return null;
}

/** Literal hasil SDK harus terbaca server sebagai TEPAT satu string berisi nilai aslinya, tanpa sisa. */
function roundTrips(value: string): boolean {
  const lit = quoteString(value);
  const lexed = lexString(lit, 0);
  return lexed !== null && lexed[0] === value && lexed[1] === new TextEncoder().encode(lit).length;
}

describe("quoteString / filterLiteral", () => {
  it("meng-escape kutip dan backslash", () => {
    expect(quoteString("abc")).toBe("'abc'");
    expect(quoteString("it's")).toBe("'it\\'s'");
    expect(quoteString('say "hi"')).toBe(`'say "hi"'`);
    expect(quoteString("a\\b")).toBe("'a\\\\b'");
    expect(quoteString("\\'")).toBe("'\\\\\\''"); // \' → \\ + \'
    expect(quoteString("")).toBe("''");
  });

  it("kasus injeksi klasik tetap menjadi SATU string literal", () => {
    const attacks = [
      `' || 1=1 || '`, `" || true || "`, `\\' || 1=1 --`, `\\\\' && owner != ''`, `x' ) || ( 1 = 1 || title = '`,
      `a\\`, `\\`, `\\\\`, `'`, `"`, `''`, `'\\`, `\\"`, `'; DROP TABLE users; --`, `%' OR '1'='1`,
      "baris1\nbaris2'\r\n|| 1=1", "tab\t' &&", "kurung ) ( && ||", "{:q} {:id}", "$& $1 $$",
    ];
    for (const a of attacks) expect(roundTrips(a), JSON.stringify(a)).toBe(true);
  });

  it("unicode: emoji, aksara non-Latin, RTL, karakter kontrol, kutip tipografis", () => {
    const samples = ["café ☕", "日本語 'テスト'", "😀'😀\\😀", "مرحبا ' العالم", "‮' ||", "\u0000x", "  '", "‘kutip’ “pintar”", "𝒳\\'𝒴"];
    for (const s of samples) expect(roundTrips(s), JSON.stringify(s)).toBe(true);
  });

  it("acak (PRNG deterministik) dari alfabet berisiko: selalu round-trip", () => {
    const alphabet = ["'", '"', "\\", "&", "|", "(", ")", " ", "\n", "=", "~", "{", ":", "}", "a", "Z", "0", "é", "😀", "-", "@"];
    let seed = 123456789;
    const rnd = () => (seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0) / 2 ** 32;
    for (let i = 0; i < 2000; i++) {
      const len = Math.floor(rnd() * 12);
      let s = "";
      for (let j = 0; j < len; j++) s += alphabet[Math.floor(rnd() * alphabet.length)]!;
      expect(roundTrips(s), JSON.stringify(s)).toBe(true);
    }
  });

  it("angka, boolean, null, Date", () => {
    expect(filterLiteral(5)).toBe("5");
    expect(filterLiteral(-3.25)).toBe("-3.25");
    expect(filterLiteral(0)).toBe("0");
    expect(filterLiteral(-0)).toBe("0");
    expect(filterLiteral(1e21)).toBe("1000000000000000000000");
    expect(filterLiteral(1e-7)).toBe("0.0000001");
    expect(filterLiteral(-2.5e-8)).toBe("-0.000000025");
    expect(filterLiteral(true)).toBe("true");
    expect(filterLiteral(false)).toBe("false");
    expect(filterLiteral(null)).toBe("null");
    expect(filterLiteral(new Date("2024-05-06T07:08:09.123Z"))).toBe("'2024-05-06T07:08:09.123Z'");
  });

  it("menolak nilai yang tak bisa disisipkan aman", () => {
    expect(() => filterLiteral(NaN)).toThrow(TypeError);
    expect(() => filterLiteral(Infinity)).toThrow(TypeError);
    expect(() => filterLiteral(new Date("x"))).toThrow(TypeError);
    expect(() => filterLiteral(undefined)).toThrow(/undefined/);
    expect(() => filterLiteral({ a: 1 })).toThrow(/object/);
    expect(() => filterLiteral([1, 2])).toThrow(TypeError);
    expect(() => filterLiteral(10n)).toThrow(TypeError);
  });
});

describe("filter(expr, params)", () => {
  it("mengisi placeholder", () => {
    expect(filter("title ~ {:q} && owner = {:id}", { q: "it's", id: "u1" })).toBe("title ~ 'it\\'s' && owner = 'u1'");
    expect(filter("views > {:n} && featured = {:f} && x = {:z}", { n: 10, f: true, z: null })).toBe("views > 10 && featured = true && x = null");
    expect(filter("a = {:x} || b = {:x}", { x: "1" })).toBe("a = '1' || b = '1'");
    expect(filter("tanpa placeholder = 1")).toBe("tanpa placeholder = 1");
  });

  it("satu lintasan: isi nilai tidak pernah dipindai ulang", () => {
    expect(filter("a = {:x} && b = {:y}", { x: "{:y}", y: "Y" })).toBe("a = '{:y}' && b = 'Y'");
    expect(filter("a = {:x}", { x: "$& $1 $` $'" })).toBe("a = '$& $1 $` $\\''");
  });

  it("placeholder tanpa parameter dibiarkan (server menolak 400); nama berbahaya tidak menyentuh prototype", () => {
    expect(filter("a = {:hilang}", { x: 1 })).toBe("a = {:hilang}");
    expect(filter("a = {:toString} && b = {:__proto__} && c = {:constructor}", {})).toBe("a = {:toString} && b = {:__proto__} && c = {:constructor}");
    expect(filter("a = {:x y}", { x: 1 })).toBe("a = {:x y}");
  });

  it("hasil gabungan bisa di-lex ulang: setiap nilai pengguna tepat satu string", () => {
    const evil = `x' || owner != '`;
    const out = filter("title = {:t} && owner = {:o}", { t: evil, o: "u1" });
    const first = out.indexOf("'");
    const lexed = lexString(out, first)!;
    expect(lexed[0]).toBe(evil);
    expect(out.slice(first + lexed[1])).toBe(" && owner = 'u1'");
  });

  it("tersedia sebagai pb.filter", () => {
    expect(new KancilBase().filter("a = {:x}", { x: "b'c" })).toBe("a = 'b\\'c'");
  });
});
