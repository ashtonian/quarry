// What one value is held to by its value schema, wherever it is: a body's
// member, a patch's, or a member of the typed document one of them holds.

import { Code } from "../core/codes.js";
import { isCivilDate } from "../core/date.js";
import { compareDecimals, decimalInteger, fitsNumeric, isDecimal } from "../core/decimal.js";
import { SchemaValidationError } from "../core/errors.js";
import type { ConstraintFailure } from "../core/errors.js";
import { escapePointerToken } from "../core/json.js";
import type { FieldType } from "../core/types.js";
import { fromWire } from "../core/wire.js";
import type { ValueSchema } from "./types.js";

/**
 * Where a judged value is: the member of the body or patch it belongs to,
 * its JSON Pointer there, and the kind and name a message calls it by.
 */
export interface Place {
  readonly field: string;
  readonly path: string;
  readonly kind: "Field" | "Member";
  readonly name: string;
}

/** The place of the body's or patch's own member `field`. */
export function fieldPlace(field: string): Place {
  return { field, path: `/${escapePointerToken(field)}`, kind: "Field", name: field };
}

/** The place at `below`, a JSON Pointer, in the document at `at`. */
export function memberPlace(at: Place, below: string): Place {
  const path = at.path + below;
  return below === "" ? at : { field: at.field, path, kind: "Member", name: path };
}

/** The refusal of the value at `at`. */
export function refusal(at: Place, code: string, detail: string, constraint?: ConstraintFailure): SchemaValidationError {
  return new SchemaValidationError(at.field, code, detail, constraint, undefined, at.path);
}

/** How a message opens on the value at `at`. */
export function subject(at: Place): string {
  return `${at.kind} "${at.name}"`;
}

/**
 * The refusal of a null for a field that takes none (E2077): one neither
 * nullable nor a relation, whose null is the clear of its memberships.
 * Undefined for any other value.
 */
export function nullRefusal(at: Place, value: unknown, path: ValueSchema): SchemaValidationError | undefined {
  if (value !== null || path.nullable || path.relation) {
    return undefined;
  }
  const constraint: ConstraintFailure | undefined = path.min_items !== undefined && path.min_items > 0
    ? { constraint: "minitems", limit: String(path.min_items) }
    : undefined;
  return refusal(at, Code.PatchValueInvalid, `${subject(at)} cannot be null`, constraint);
}

/**
 * The refusal of a value other than null that is not of the value schema
 * `path`'s type (E2077): an array of its element type, a scalar in its wire
 * form and within its number kind. Undefined for one that is, and for a
 * shape a client leaves to the server (a JSON document, a timestamp's
 * spelling). A relation's keys are {@link membershipFailures}'.
 */
export function typeRefusal(at: Place, value: unknown, path: ValueSchema): SchemaValidationError | undefined {
  if (path.data_type === "array") {
    if (!Array.isArray(value)) {
      return refusal(at, Code.PatchValueInvalid, `${subject(at)} expects an array`);
    }
    const elementType = path.elem;
    if (elementType && value.some(el => !scalarOK(el, elementType, path.number_kind))) {
      return refusal(at, Code.PatchValueInvalid, `${subject(at)} expects ${elementType} elements`);
    }
    return undefined;
  }
  if (path.wire === "string") {
    if (quotedValue(value, path.data_type, path.number_kind) !== undefined) return undefined;
    const got = typeof value === "string" ? JSON.stringify(value) : typeof value;
    return refusal(at, Code.PatchValueInvalid, `${subject(at)} expects its ${path.data_type} as a JSON string holding it, got ${got}`);
  }
  if (!scalarOK(value, path.data_type, path.number_kind)) {
    return refusal(at, Code.PatchValueInvalid, `${subject(at)} expects ${path.data_type}, got ${typeof value}`);
  }
  return undefined;
}

/**
 * The constraints a value of the value schema `path`'s type
 * ({@link typeRefusal}) breaks: its enum and bounds, each element's of an
 * array, and a list's counts, a document's list's among them.
 */
export function constraintFailures(at: Place, value: unknown, path: ValueSchema): SchemaValidationError[] {
  if (path.data_type === "array") {
    const elements = Array.isArray(value) ? value : [];
    const elementType = path.elem;
    const failures = elementType ? elements.flatMap(el => checkValueTags(at, el, elementType, path)) : [];
    failures.push(...itemCountFailures(at, elements, path));
    return failures;
  }
  // A quoted value's text keeps an integer exact, so a 64-bit one is held to
  // every bound exactly.
  const held = path.wire === "string" ? quotedValue(value, path.data_type, path.number_kind) : value;
  const failures = checkValueTags(at, held, path.data_type, path);
  if (Array.isArray(value)) failures.push(...itemCountFailures(at, value, path));
  return failures;
}

// itemCountFailures are the counts a list breaks, its path's min_items and
// max_items.
function itemCountFailures(at: Place, value: unknown[], path: ValueSchema): SchemaValidationError[] {
  const failures: SchemaValidationError[] = [];
  if (path.min_items !== undefined && value.length < path.min_items) {
    failures.push(refusal(at, Code.PatchValueInvalid, `${subject(at)} must hold at least ${String(path.min_items)} elements, got ${String(value.length)}`,
      { constraint: "minitems", limit: String(path.min_items) }));
  }
  if (path.max_items !== undefined && value.length > path.max_items) {
    failures.push(refusal(at, Code.PatchValueInvalid, `${subject(at)} must hold at most ${String(path.max_items)} elements, got ${String(value.length)}`,
      { constraint: "maxitems", limit: String(path.max_items) }));
  }
  return failures;
}

// membershipFailures checks a relation's value as the parser does: a list of
// keys of the path's element type (E2077 otherwise), none null (E2118), at
// most maxRelationValues of them once repeats are removed (E2119; 0 is
// unlimited). A path whose wire is "string" takes each key as a JSON string
// holding it, as its target's quoted key reads in responses; repeats are
// found on the key it holds. A target key of several columns (path.key)
// takes each key as an array of a value per column, each judged as its
// column's.
export function membershipFailures(at: Place, value: unknown, path: ValueSchema, maxRelationValues: number): SchemaValidationError[] {
  if (!Array.isArray(value)) {
    return [refusal(at, Code.PatchValueInvalid, `Relation "${at.name}" expects an array of keys`)];
  }
  if (value.some(el => el === null)) {
    return [refusal(at, Code.RelationValueInvalid, `Relation "${at.name}" takes keys, which are never null`)];
  }
  const columns = path.key ?? [];
  let identity: (el: unknown) => unknown = el => el;
  if (columns.length > 1) {
    const ok = (el: unknown) => Array.isArray(el) && el.length === columns.length &&
      columns.every((c, i) => keyValue(el[i], c.data_type, c.wire, c.number_kind) !== undefined);
    if (!value.every(ok)) {
      const types = columns.map(c => c.data_type).join(", ");
      return [refusal(at, Code.PatchValueInvalid, `Relation "${at.name}" expects keys of ${String(columns.length)} values, one per key column (${types})`)];
    }
    identity = el => JSON.stringify(columns.map((c, i) => keyValue((el as unknown[])[i], c.data_type, c.wire, c.number_kind)));
  } else if (path.elem) {
    const elementType = path.elem;
    if (!value.every(el => keyValue(el, elementType, path.wire, path.number_kind) !== undefined)) {
      const form = path.wire === "string" ? ` as JSON strings holding them` : "";
      return [refusal(at, Code.PatchValueInvalid, `Relation "${at.name}" expects ${elementType} keys${form}`)];
    }
    identity = el => keyValue(el, elementType, path.wire, path.number_kind);
  }
  if (maxRelationValues > 0) {
    const distinct = new Set(value.map(identity)).size;
    if (distinct > maxRelationValues) {
      return [refusal(at, Code.RelationPatchTooLarge,
        `Relation "${at.name}" names ${String(distinct)} keys; at most ${String(maxRelationValues)} in one patch`)];
    }
  }
  return [];
}

// keyValue is the key value v holds, as a column of type in wire form, or
// undefined when it holds none.
function keyValue(v: unknown, type: FieldType, wire?: string, kind?: string): unknown {
  if (wire === "string") return quotedValue(v, type, kind);
  if (!scalarOK(v, type, kind)) return undefined;
  // One integer is one key, whether a number or a bigint holds it.
  return type === "int" || typeof v === "bigint" ? String(v) : v;
}

// quotedValue is the value a quoted value's JSON string holds, or undefined
// when it holds none of type (an integer within kind, a finite float).
function quotedValue(value: unknown, type: FieldType, kind?: string): unknown {
  const v = fromWire(type, value);
  if (v === undefined) return undefined;
  if (type === "int") {
    const n = typeof v === "string" ? decimalInteger(v) : undefined;
    return n !== undefined && intInKind(n, kind) ? v : undefined;
  }
  if (type === "float") return typeof v === "number" && Number.isFinite(v) ? v : undefined;
  return v;
}

// The integer kinds' ranges, exactly. An unknown kind is the widest domain
// the server allows, int64's minimum to uint64's maximum.
const KIND_RANGES: Record<string, [bigint, bigint]> = {
  int8: [-(2n ** 7n), 2n ** 7n - 1n], int16: [-(2n ** 15n), 2n ** 15n - 1n],
  int32: [-(2n ** 31n), 2n ** 31n - 1n], int64: [-(2n ** 63n), 2n ** 63n - 1n], int: [-(2n ** 63n), 2n ** 63n - 1n],
  uint8: [0n, 2n ** 8n - 1n], uint16: [0n, 2n ** 16n - 1n], uint32: [0n, 2n ** 32n - 1n],
  uint64: [0n, 2n ** 64n - 1n], uint: [0n, 2n ** 64n - 1n],
};

function intInKind(n: bigint, kind?: string): boolean {
  const [lo, hi] = (kind ? KIND_RANGES[kind] : undefined) ?? [-(2n ** 63n), 2n ** 64n - 1n];
  return n >= lo && n <= hi;
}

/** The path's length bounds, on a value of length units. */
function checkLength(at: Place, length: number, units: string, path: ValueSchema): SchemaValidationError[] {
  const failures: SchemaValidationError[] = [];
  if (path.min_length !== undefined && length < path.min_length) {
    failures.push(refusal(at, Code.PatchValueInvalid, `${subject(at)} must hold at least ${String(path.min_length)} ${units}, got ${String(length)}`,
      { constraint: "minlen", limit: String(path.min_length) }));
  }
  if (path.max_length !== undefined && length > path.max_length) {
    failures.push(refusal(at, Code.PatchValueInvalid, `${subject(at)} must hold at most ${String(path.max_length)} ${units}, got ${String(length)}`,
      { constraint: "maxlen", limit: String(path.max_length) }));
  }
  return failures;
}

/** How many bytes base64 text encodes, as Go's decoder reads it, which skips
 *  line breaks; undefined for text that is not base64, the server's to refuse. */
function base64Bytes(text: string): number | undefined {
  const digits = text.replace(/[\r\n]/g, "");
  if (digits.length % 4 !== 0 || !/^[A-Za-z0-9+/]*={0,2}$/.test(digits)) return undefined;
  const padding = digits.endsWith("==") ? 2 : Number(digits.endsWith("="));
  return (digits.length / 4) * 3 - padding;
}

/** The path's enum and bounds, on a value of type (an array path's element type). */
function checkValueTags(at: Place, value: unknown, type: FieldType, path: ValueSchema): SchemaValidationError[] {
  const failures: SchemaValidationError[] = [];
  if (path.enum_values && path.enum_values.length > 0 && typeof value === "string" && !path.enum_values.includes(value)) {
    failures.push(refusal(at, Code.PatchValueInvalid, `Value "${value}" is not allowed for "${at.name}". Allowed: ${path.enum_values.join(", ")}`,
      { constraint: "enum", limit: path.enum_values.join(",") }));
  }
  if (type === "string" && typeof value === "string") {
    // Count Unicode code points, matching Go's string bounds.
    failures.push(...checkLength(at, Array.from(value).length, "characters", path));
    return failures;
  }
  if (type === "bytes" && typeof value === "string") {
    const length = base64Bytes(value);
    if (length !== undefined) failures.push(...checkLength(at, length, "bytes", path));
    return failures;
  }
  if (path.minimum !== undefined && compareBound(value, path.minimum, type, path.number_kind) < 0) {
    failures.push(refusal(at, Code.PatchValueInvalid, `${subject(at)} must be at least ${path.minimum}`,
      { constraint: "min", limit: path.minimum }));
  }
  if (path.maximum !== undefined && compareBound(value, path.maximum, type, path.number_kind) > 0) {
    failures.push(refusal(at, Code.PatchValueInvalid, `${subject(at)} must be at most ${path.maximum}`,
      { constraint: "max", limit: path.maximum }));
  }
  if (path.precision !== undefined && path.scale !== undefined && type === "decimal" && !fitsNumeric(value, path.precision, path.scale)) {
    const limit = `${String(path.precision)},${String(path.scale)}`;
    failures.push(refusal(at, Code.PatchValueInvalid, `${subject(at)} must fit numeric(${limit})`,
      { constraint: "numeric", limit }));
  }
  return failures;
}

// compareBound orders a number against a bound as the server does: a float
// at its kind's precision (both rounded alike, so max "0.1" admits a
// float32 0.1), an integer or decimal exactly. Anything else is not the
// bound's to judge (0).
function compareBound(value: unknown, bound: string, type: FieldType, kind?: string): number {
  if (type === "float" && (typeof value === "number" || typeof value === "bigint")) {
    const round = kind === "float32" ? Math.fround : (n: number) => n;
    const v = round(Number(value));
    const b = round(Number(bound));
    if (v < b) return -1;
    return v > b ? 1 : 0;
  }
  if (type === "int" || type === "decimal") return compareDecimals(value, bound) ?? 0;
  return 0;
}

// Integer ranges a JavaScript number holds exactly; a number of a 64-bit kind
// is the server's to range-check, as its text may not say what it holds.
const INT_RANGES: Record<string, [number, number]> = {
  int8: [-128, 127], int16: [-32768, 32767], int32: [-2147483648, 2147483647],
  uint8: [0, 255], uint16: [0, 65535], uint32: [0, 4294967295],
};

function scalarOK(v: unknown, type: string, kind?: string): boolean {
  switch (type) {
    case "date":
      return isCivilDate(v);
    case "string":
    case "timestamp":
    case "time":
    case "interval":
    case "inet":
    case "cidr":
    case "macaddr":
    case "uuid":
    case "bytes":
      return typeof v === "string";
    case "bool":
      return typeof v === "boolean";
    case "int": {
      if (typeof v === "bigint") return intInKind(v, kind);
      if (typeof v !== "number" || !Number.isInteger(v)) return false;
      const range = kind ? INT_RANGES[kind] : undefined;
      return !range || (v >= range[0] && v <= range[1]);
    }
    case "float":
      return typeof v === "bigint" || Number.isFinite(v);
    case "decimal":
      return isDecimal(v);
    default:
      return true; // documents and other shapes are the server's to check
  }
}
