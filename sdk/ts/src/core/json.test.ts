import { describe, expect, it } from "vitest";

import { NonFiniteNumberError, UnencodableValueError } from "./errors.js";
import { asSent, decodeJSON, encodeJSON, type ReadPlace, sentValue } from "./json.js";

describe("encodeJSON", () => {
  const shared = { kept: 1 };

  it.each([
    { name: "explicit null, at the top and in a document", value: { score: null, prefs: { label: null }, list: [null] } },
    { name: "a string and a key spelling null", value: { null: "null", note: "nullable" } },
    { name: "finite numbers, the extremes included", value: { n: [0, -0, 1.5, -2, Number.MAX_VALUE, Number.MIN_VALUE, Number.MAX_SAFE_INTEGER] } },
    { name: "nested documents and arrays", value: { prefs: { city: "Bath", units: ["metric", { scale: 2 }] }, ok: true } },
    { name: "a value with toJSON", value: { at: new Date(0) } },
    { name: "members JSON leaves out", value: { gone: undefined, fn: () => 1, kept: "x" } },
    { name: "an object reached twice", value: { a: shared, b: [shared] } },
    { name: "boxed primitives", value: { n: new Number(1.5), s: new String("s"), b: new Boolean(false) } },
    { name: "strings and keys JSON escapes", value: { "a\"\\b\n": "\u2028\ud800\u0007", "__proto__x": "é" } },
    { name: "a toJSON that reads its key", value: { at: { toJSON: (key: string) => `at ${key}` }, list: [{ toJSON: (key: string) => key }] } },
    { name: "empty containers", value: { o: {}, a: [], n: [[], {}] } },
    { name: "members of a class and none it inherits", value: Object.assign(Object.create({ inherited: 1 }) as object, { own: 2 }) },
  ])("writes $name as JSON.stringify does", ({ value }) => {
    expect(encodeJSON(value, "patch")).toBe(JSON.stringify(value));
    // A null takes the text from the checking writer.
    expect(encodeJSON([value, null], "patch")).toBe(JSON.stringify([value, null]));
  });

  it.each([
    { name: "at the top", value: 9007199254740993n, text: "9007199254740993" },
    { name: "of any size and sign, a small one too", value: { n: [0n, -7n, -9223372036854775808n, 18446744073709551615n] }, text: '{"n":[0,-7,-9223372036854775808,18446744073709551615]}' },
    { name: "in an object", value: Object(5n) as unknown, text: "5" },
    { name: "from a toJSON", value: { v: { toJSON: () => 9007199254740993n } }, text: '{"v":9007199254740993}' },
    { name: "beside text that spells one", value: { n: 1n, s: "1n", "2n": null }, text: '{"n":1,"s":"1n","2n":null}' },
  ])("writes a bigint $name as the number it is", ({ value, text }) => {
    expect(encodeJSON(value, "filter")).toBe(text);
  });

  it("writes a bigint as a number where an application gives BigInt a toJSON", () => {
    const patched = BigInt.prototype as { toJSON?: () => string };
    patched.toJSON = function (this: bigint) {
      return this.toString();
    };
    try {
      expect(encodeJSON({ n: 5n }, "patch")).toBe('{"n":5}');
    } finally {
      delete patched.toJSON;
    }
  });

  it("refuses a value that holds itself", () => {
    const loop: Record<string, unknown> = { n: 1n };
    loop["self"] = { loop };
    expect(() => encodeJSON(loop, "patch")).toThrow(TypeError);
    expect(() => encodeJSON(loop, "patch")).toThrow("the value at /self/loop holds itself");
  });

  it("refuses a value with no JSON", () => {
    expect(() => encodeJSON(undefined, "request body")).toThrow(new TypeError("the request body is undefined, which has no JSON"));
  });

  it("throws what a toJSON throws", () => {
    const broken = new TypeError("broken");
    expect(() => encodeJSON({ v: { toJSON: () => { throw broken; } } }, "patch")).toThrow(broken);
  });

  it.each([
    { name: "a top-level member", value: { score: Number.NaN }, pointer: "/score", number: Number.NaN },
    { name: "a document member", value: { prefs: { score: Number.POSITIVE_INFINITY } }, pointer: "/prefs/score", number: Number.POSITIVE_INFINITY },
    { name: "an array element", value: { scores: [1, Number.NEGATIVE_INFINITY] }, pointer: "/scores/1", number: Number.NEGATIVE_INFINITY },
    { name: "a member of an array element", value: { stops: [{ at: 1 }, { at: Number.NaN }] }, pointer: "/stops/1/at", number: Number.NaN },
    { name: "a member after an object reached twice", value: { a: shared, b: [shared, { n: Number.NaN }] }, pointer: "/b/1/n", number: Number.NaN },
    { name: "a member whose keys a pointer escapes", value: { "a/b": { "c~d": Number.NaN } }, pointer: "/a~1b/c~0d", number: Number.NaN },
    { name: "a Number object", value: { score: new Number(Number.NaN) }, pointer: "/score", number: Number.NaN },
    { name: "a toJSON result", value: { at: { toJSON: () => Number.POSITIVE_INFINITY } }, pointer: "/at", number: Number.POSITIVE_INFINITY },
    { name: "the payload itself", value: Number.NaN, pointer: "", number: Number.NaN },
  ])("refuses $name, naming its pointer", ({ value, pointer, number }) => {
    let caught: unknown;
    try {
      encodeJSON(value, "filter");
    } catch (err) {
      caught = err;
    }
    expect(caught).toBeInstanceOf(NonFiniteNumberError);
    expect(caught).toBeInstanceOf(RangeError);
    expect(caught).toMatchObject({ name: "NonFiniteNumberError", payload: "filter", pointer, value: number });
  });

  const invalidDate = new Date(Number.NaN);
  it.each([
    { name: "an invalid Date", value: { seen: invalidDate }, pointer: "/seen", original: invalidDate, says: "an invalid Date" },
    { name: "an invalid Date in an array", value: { at: [new Date(0), invalidDate] }, pointer: "/at/1", original: invalidDate, says: "an invalid Date" },
    { name: "the payload, an invalid Date", value: invalidDate, pointer: "", original: invalidDate, says: "an invalid Date" },
    { name: "a toJSON that returns null", value: { v: { toJSON: () => null } }, pointer: "/v", says: "a value whose toJSON() is null" },
    { name: "undefined in an array", value: { tags: ["a", undefined] }, pointer: "/tags/1", original: undefined, says: "undefined in an array" },
    { name: "a function in an array", value: { tags: [() => 1] }, pointer: "/tags/0", says: "function in an array" },
    { name: "a symbol in an array", value: { tags: [Symbol("s")] }, pointer: "/tags/0", says: "symbol in an array" },
  ])("refuses $name, which JSON.stringify writes as null", ({ value, pointer, says, ...rest }) => {
    let caught: unknown;
    try {
      encodeJSON(value, "patch");
    } catch (err) {
      caught = err;
    }
    expect(caught).toBeInstanceOf(UnencodableValueError);
    expect(caught).toBeInstanceOf(RangeError);
    expect(caught).not.toBeInstanceOf(NonFiniteNumberError);
    expect(caught).toMatchObject({ name: "UnencodableValueError", payload: "patch", pointer });
    if ("original" in rest) expect((caught as UnencodableValueError).value).toBe(rest.original);
    expect((caught as Error).message).toContain(says);
  });

  it("refuses a non-finite number as the number case of UnencodableValueError", () => {
    expect(() => encodeJSON({ n: Number.NaN }, "patch")).toThrow(UnencodableValueError);
  });

  it("says which member, in which payload", () => {
    expect(() => encodeJSON({ prefs: { score: Number.POSITIVE_INFINITY } }, "patch"))
      .toThrow("the patch member /prefs/score is Infinity, which JSON cannot carry: JSON.stringify would send null");
  });
});

describe("sentValue and asSent", () => {
  it("hold a bigint where a number would round, and a number elsewhere", () => {
    const value = { big: 9007199254740993n, small: 5n, list: [18446744073709551615n, 1e21], text: "9007199254740993", at: new Date(0), gone: undefined };
    const want = { big: 9007199254740993n, small: 5, list: [18446744073709551615n, 1e21], text: "9007199254740993", at: "1970-01-01T00:00:00.000Z" };
    expect(sentValue(encodeJSON(value, "patch"))).toStrictEqual(want);
    expect(asSent(value)).toStrictEqual(want);
  });

  it("asSent writes null where JSON.stringify does, and nothing for no JSON", () => {
    expect(asSent({ n: Number.NaN, big: 1n, list: [undefined] })).toStrictEqual({ n: null, big: 1, list: [null] });
    expect(asSent(() => 1)).toBeUndefined();
  });
});

describe("decodeJSON", () => {
  it.each([
    '{"a":[1,-0,1.0,1e3,1E-7,{"b":null}],"c":"9007199254740993","d":true}',
    ' [ 9007199254740991 , "\\"9007199254740993" , "\\\\", 0.30000000000000004 ] ',
    '{"id":"550e8400-e29b-41d4-a716-446655440000","n":123456789012345680}',
    "9007199254740992",
    '"x"',
    "{}",
  ])("reads %s as JSON.parse does", (text) => {
    expect(decodeJSON(text)).toStrictEqual({ value: JSON.parse(text) as unknown, inexact: undefined });
  });

  it.each([
    { name: "the root", text: "9007199254740993", pointer: "", number: "9007199254740993" },
    { name: "a member", text: '{"a":{"n":-9007199254740993}}', pointer: "/a/n", number: "-9007199254740993" },
    { name: "an element after strings, objects and lists", text: '{"items":[{"s":"a,]}\\\\"},[1,2],{"n":18446744073709551615}]}', pointer: "/items/2/n", number: "18446744073709551615" },
    { name: "a member whose name a pointer escapes", text: '{"a/b":{"c~\\u0064":[0,1e400]}}', pointer: "/a~1b/c~0d/1", number: "1e400" },
    { name: "a decimal of too many digits", text: '{"price":0.12345678901234567890}', pointer: "/price", number: "0.12345678901234567890" },
    { name: "the first of several", text: "[1e-400,9007199254740993]", pointer: "/0", number: "1e-400" },
    { name: "a member the text names again", text: '{"n":9007199254740993,"n":1}', pointer: "/n", number: "9007199254740993" },
  ])("names a rounded number at $name", ({ text, pointer, number }) => {
    expect(decodeJSON(text).inexact).toStrictEqual({ pointer, text: number });
  });

  it("throws JSON.parse's SyntaxError", () => {
    expect(() => decodeJSON("<html>")).toThrow(SyntaxError);
  });

  it("scans a nesting as deep as JSON.parse takes", () => {
    const depth = 5000;
    const text = `${"[".repeat(depth)}9007199254740993${"]".repeat(depth)}`;
    expect(decodeJSON(text).inexact?.pointer).toBe("/0".repeat(depth));
  });

  // Every member named n, wherever it is, and every element of one.
  const wideN: ReadPlace = { bigint: false, at: (key) => (key === "n" ? { bigint: true, at: () => ({ bigint: true, at: () => undefined }) } : wideN) };

  it.each([
    { text: '{"n":1,"m":1,"o":[{"n":-9007199254740993}]}', value: { n: 1n, m: 1, o: [{ n: -9007199254740993n }] } },
    { text: '{"n":[1,2.0,1e2],"s":"n"}', value: { n: [1n, 2n, 100n], s: "n" } },
    { text: '{"n":1.5,"o":{"n":null}}', value: { n: 1.5, o: { n: null } } },
    { text: '{"n":1,"n":2}', value: { n: 2n } },
    { text: '{"n":1,"n":"x"}', value: { n: "x" } },
    { text: '{"o":{"n":1},"o":{"m":2}}', value: { o: { m: 2 } } },
    { text: '{"o":[{"n":1},{"n":2}],"o":{"n":3}}', value: { o: { n: 3n } } },
  ])("reads the integers at a place that takes them as bigints: $text", ({ text, value }) => {
    expect(decodeJSON(text, () => wideN)).toStrictEqual({ value, inexact: undefined });
  });

  it("refuses a rounded number elsewhere, and a rounded fraction at such a place", () => {
    expect(decodeJSON('{"n":9007199254740993,"m":9007199254740993}', () => wideN).inexact).toStrictEqual({ pointer: "/m", text: "9007199254740993" });
    expect(decodeJSON('{"n":9007199254740993.5}', () => wideN).inexact).toStrictEqual({ pointer: "/n", text: "9007199254740993.5" });
  });

  it("keeps a member named __proto__ a member", () => {
    const { value } = decodeJSON('{"__proto__":{"n":7}}', () => wideN) as { value: object };
    expect(Object.getPrototypeOf(value)).toBe(Object.prototype);
    expect(Object.getOwnPropertyDescriptor(value, "__proto__")?.value).toStrictEqual({ n: 7n });
  });
});
