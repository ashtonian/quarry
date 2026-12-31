import { decimalInteger, heldByNumber } from "./decimal.js";
import { NonFiniteNumberError, type Payload, UnencodableValueError } from "./errors.js";

declare const encoded: unique symbol;

/** JSON text that {@link encodeJSON} wrote: the only form a request takes a JSON payload in. */
export type JSONText = string & { readonly [encoded]: true };

/**
 * The JSON text of a request payload, as JSON.stringify writes it, except
 * that a bigint is written as the number it is, every digit of it, and a
 * value JSON.stringify would write as null though it is not null throws
 * {@link UnencodableValueError} naming its member, as Go's encoding/json
 * refuses one: a number JSON cannot carry (NaN, Infinity, -Infinity) as
 * {@link NonFiniteNumberError}, an invalid Date or any other toJSON that
 * returns null, and undefined, a function or a symbol in an array. Every
 * JSON payload the client sends is encoded here, so nothing the caller did
 * not write as null becomes one: a removal in a merge patch, a NULL
 * comparison in a filter.
 */
export function encodeJSON(value: unknown, payload: Payload): JSONText {
  // A non-finite number is written as null, so native text without "null"
  // holds none. Other text is written again by the checking writer, whose
  // text is the one sent.
  const native = nativeText(value);
  const text = native?.includes("null") === false ? native : new Writer(payload).write(value);
  if (text === undefined) throw new TypeError(`the ${payload} is ${typeof value}, which has no JSON`);
  return text as JSONText;
}

/**
 * The value a payload's JSON text holds, which validation judges: each
 * number a JavaScript number would round is the bigint it was written from.
 */
export function sentValue(text: JSONText): unknown {
  return decodeSent(text);
}

/**
 * `value` as a request sends it, its toJSON called and its undefined members
 * gone, with a bigint where a JavaScript number would round one; undefined
 * for a value with no JSON. Unlike {@link encodeJSON} it writes null where
 * JSON.stringify does.
 */
export function asSent(value: unknown): unknown {
  const text = nativeText(value) ?? new Writer().write(value);
  return text === undefined ? undefined : decodeSent(text);
}

function decodeSent(text: string): unknown {
  const root: Root = { "": JSON.parse(text) as unknown };
  if (!MAY_ROUND.test(text)) return root[""];
  for (const number of numbersOf(text, root, undefined)) {
    if (heldByNumber(number.text)) continue;
    const integer = decimalInteger(number.text);
    if (integer !== undefined) number.replace(integer);
  }
  return root[""];
}

// nativeText is JSON.stringify's text, or undefined where the Writer has to
// write value: JSON.stringify refuses a bigint, unless an application has
// given BigInt.prototype the toJSON that writes it as a string, which no
// integer field takes. A value JSON.stringify refuses for another reason
// throws from the Writer too.
function nativeText(value: unknown): string | undefined {
  if ("toJSON" in BigInt.prototype) return undefined;
  try {
    return JSON.stringify(value);
  } catch (err) {
    if (err instanceof TypeError) return undefined;
    throw err;
  }
}

// Writer writes JSON as JSON.stringify does, bigints as numbers. With a
// payload to name it refuses what JSON.stringify would write as null.
class Writer {
  // The objects and arrays being written, outermost first, and the key each
  // member or element being written has there: a refusal's pointer.
  private readonly open: object[] = [];
  private readonly keys: string[] = [];

  constructor(private readonly payload?: Payload) {}

  /** The text of the member `key` of its holder; undefined for a value with no JSON. */
  write(original: unknown, key = ""): string | undefined {
    const value = unboxed(toJSONOf(original, key));
    switch (typeof value) {
      case "string":
        return JSON.stringify(value);
      case "boolean":
      case "bigint":
        return String(value);
      case "number":
        if (Number.isFinite(value)) return String(value);
        if (this.payload !== undefined) throw new NonFiniteNumberError(this.payload, this.pointer(), value);
        return "null";
      case "object":
        break;
      default:
        return undefined;
    }
    if (value === null) {
      if (original !== null) this.refuse(original, original instanceof Date ? "an invalid Date" : "a value whose toJSON() is null");
      return "null";
    }
    if (this.open.includes(value)) throw new TypeError(`the value at ${this.pointer() || "the root"} holds itself, which JSON cannot carry`);
    this.open.push(value);
    const text = Array.isArray(value) ? this.array(value) : this.object(value as Record<string, unknown>);
    this.open.pop();
    return text;
  }

  private array(value: readonly unknown[]): string {
    const elements: string[] = [];
    // By index, which visits the holes of a sparse array.
    for (let i = 0; i < value.length; i++) {
      const key = String(i);
      const element = value[i];
      this.keys.push(key);
      const text = this.write(element, key);
      if (text === undefined) this.refuse(element, `${typeof element === "object" ? "a value whose toJSON() has no JSON" : typeof element} in an array`);
      elements.push(text ?? "null");
      this.keys.pop();
    }
    return `[${elements.join(",")}]`;
  }

  private object(value: Readonly<Record<string, unknown>>): string {
    const members: string[] = [];
    for (const key of Object.keys(value)) {
      this.keys.push(key);
      const text = this.write(value[key], key);
      if (text !== undefined) members.push(`${JSON.stringify(key)}:${text}`);
      this.keys.pop();
    }
    return `{${members.join(",")}}`;
  }

  private refuse(value: unknown, description: string): void {
    if (this.payload !== undefined) throw new UnencodableValueError(this.payload, this.pointer(), value, description);
  }

  private pointer(): string {
    return pointerOf(this.keys);
  }
}

// toJSONOf is what an object's toJSON returns, or value where it has none. A
// bigint's, which only an application's patch of BigInt.prototype gives it,
// is not called: a bigint is written as the number it is.
function toJSONOf(value: unknown, key: string): unknown {
  if (value === null || (typeof value !== "object" && typeof value !== "function")) return value;
  const { toJSON } = value as { toJSON?: unknown };
  return typeof toJSON === "function" ? toJSON.call(value, key) as unknown : value;
}

// unboxed is the primitive a Number, String, Boolean or BigInt object holds,
// as which JSON.stringify writes one.
function unboxed(value: unknown): unknown {
  const boxed = value instanceof Number || value instanceof String || value instanceof Boolean || value instanceof BigInt;
  return boxed ? value.valueOf() : value;
}

/**
 * A place in a JSON value about to be read: whether a number there is read
 * as a bigint, and the places below it, by member name or element index.
 * No place, undefined, has no bigint at or below it.
 */
export interface ReadPlace {
  readonly bigint: boolean;
  at(key: string | number): ReadPlace | undefined;
}

/** The place of a parsed JSON value, by what it holds. */
export type ReadPlaceOf = (value: unknown) => ReadPlace | undefined;

/** A number in a JSON text that a JavaScript number would round: its RFC 6901 pointer and its text. */
export interface InexactNumber {
  readonly pointer: string;
  readonly text: string;
}

/** What {@link decodeJSON} read. */
export interface Decoded {
  readonly value: unknown;
  /** The first number `value` holds rounded; undefined when it holds none. */
  readonly inexact: InexactNumber | undefined;
}

/**
 * The value of a response's JSON text, its integers at the places `exact`
 * marks as bigints, and the first other number that JSON.parse rounded: one
 * whose text is not the number the parsed double's own text says. Throws
 * JSON.parse's SyntaxError for text that is not JSON.
 */
export function decodeJSON(text: string, exact?: ReadPlaceOf): Decoded {
  const root: Root = { "": JSON.parse(text) as unknown };
  const place = exact?.(root[""]);
  if (place === undefined && !MAY_ROUND.test(text)) return { value: root[""], inexact: undefined };
  for (const number of numbersOf(text, root, place)) {
    // A number with a fraction, at a place that takes integers, is read as any other.
    const integer = number.place?.bigint === true ? decimalInteger(number.text) : undefined;
    if (integer !== undefined) {
      number.replace(integer);
    } else if (!heldByNumber(number.text)) {
      return { value: root[""], inexact: { pointer: number.pointer(), text: number.text } };
    }
  }
  return { value: root[""], inexact: undefined };
}

// Text that holds a number JSON.parse may round: every decimal of at most 15
// digits, and an exponent of at most 2, is a double's. It matches some that
// round to themselves, and digits in a string, which costs a scan and
// changes no answer.
const MAY_ROUND = /(?:^|[\s:,[])-?(?:[0-9](?:\.?[0-9]){15}|[0-9.]+[eE][+-]?[0-9]{3})/;

// The value of a JSON text, held as a member so that it has a place too.
type Root = Record<"", unknown>;

// An object or array the scan is in: the parsed one, or undefined where the
// text names a member twice and the parsed value holds the other; the key
// of the member the scan is at, undefined before an object's next name.
interface Frame {
  readonly holder: object | undefined;
  readonly place: ReadPlace | undefined;
  readonly above: Frame | undefined;
  key: string | number | undefined;
}

// A number numbersOf is at.
class NumberToken {
  constructor(readonly text: string, private readonly frame: Frame) {}

  get place(): ReadPlace | undefined {
    return this.frame.key === undefined ? undefined : this.frame.place?.at(this.frame.key);
  }

  pointer(): string {
    const keys: string[] = [];
    // The outermost frame holds the root, whose pointer is "".
    for (let frame = this.frame; frame.above !== undefined; frame = frame.above) keys.push(String(frame.key));
    return pointerOf(keys.reverse());
  }

  /** Puts `integer` in the parsed value, where that holds a number. */
  replace(integer: bigint): void {
    const { holder, key } = this.frame;
    const held = memberOf(holder, key);
    if (typeof held !== "number" && typeof held !== "bigint") return;
    (holder as Record<string | number, unknown>)[key as string | number] = integer;
  }
}

function memberOf(holder: object | undefined, key: string | number | undefined): unknown {
  if (holder === undefined || key === undefined || !Object.hasOwn(holder, key)) return undefined;
  return (holder as Record<string | number, unknown>)[key];
}

const NUMBER = /[-+.0-9eE]+/y;

// numbersOf yields each number of text, which JSON.parse read into root, in
// text order. It scans rather than recurses, so a nesting JSON.parse takes
// does not overflow the stack here.
function* numbersOf(text: string, root: Root, place: ReadPlace | undefined): Generator<NumberToken, void> {
  let frame: Frame = { holder: root, place: place && { bigint: false, at: () => place }, above: undefined, key: "" };
  for (let i = 0; i < text.length; i++) {
    const char = text[i];
    switch (char) {
      case '"': {
        const end = stringEnd(text, i);
        if (frame.key === undefined) frame.key = JSON.parse(text.slice(i, end + 1)) as string;
        i = end;
        break;
      }
      case "{":
      case "[": {
        const value = memberOf(frame.holder, frame.key);
        const isArray = char === "[";
        const matches = typeof value === "object" && value !== null && Array.isArray(value) === isArray;
        const below = frame.key === undefined ? undefined : frame.place?.at(frame.key);
        frame = { holder: matches ? value : undefined, place: below, above: frame, key: isArray ? 0 : undefined };
        break;
      }
      case "}":
      case "]":
        frame = frame.above ?? frame;
        break;
      case ",":
        frame.key = typeof frame.key === "number" ? frame.key + 1 : undefined;
        break;
      case "-": case "0": case "1": case "2": case "3": case "4":
      case "5": case "6": case "7": case "8": case "9": {
        NUMBER.lastIndex = i;
        const number = NUMBER.exec(text)?.[0] ?? char;
        yield new NumberToken(number, frame);
        i += number.length - 1;
        break;
      }
    }
  }
}

// stringEnd is the index of the quote that ends the JSON string starting at
// start: the first with an even run of backslashes before it.
function stringEnd(text: string, start: number): number {
  let end = text.indexOf('"', start + 1);
  while (end >= 0) {
    let backslashes = 0;
    while (text[end - 1 - backslashes] === "\\") backslashes++;
    if (backslashes % 2 === 0) return end;
    end = text.indexOf('"', end + 1);
  }
  return text.length;
}

function pointerOf(keys: readonly string[]): string {
  return keys.map((key) => `/${escapePointerToken(key)}`).join("");
}

/** One RFC 6901 reference token: "~" then "/" escaped. */
export function escapePointerToken(token: string): string {
  return token.replaceAll("~", "~0").replaceAll("/", "~1");
}
