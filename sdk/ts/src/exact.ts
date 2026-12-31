// Where the answers of a resource's routes hold the 64-bit integers its
// schema document types, which a client of exactIntegers reads as bigints.

import { escapePointerToken, type ReadPlace } from "./core/json.js";
import { isRecord } from "./core/problem.js";
import type { FieldType } from "./core/types.js";
import type { Wire } from "./core/wire.js";
import type { FilterFieldSchema } from "./filter/types.js";
import { isPattern, resolvePath } from "./patch/pattern.js";
import type { BodyFieldSchema, PatchPathSchema, ValueSchema } from "./patch/types.js";
import type { ResourceSchema } from "./schema.js";

// The Go kinds of an integer that holds 64 bits. A document leaves the kind
// out for a type the server reads as an int64.
const WIDE_KINDS: ReadonlySet<string | undefined> = new Set(["int64", "uint64", "int", "uint", undefined]);

// What a filter field, a patch path and a body member say of a value's type.
interface Typed {
  readonly data_type: FieldType;
  readonly elem?: FieldType;
  readonly number_kind?: string;
  readonly wire?: Wire;
}

function isWide(type: Typed): boolean {
  return type.data_type === "int" && type.wire === undefined && WIDE_KINDS.has(type.number_kind);
}

function holdsWideElements(type: Typed): boolean {
  return type.data_type === "array" && type.elem === "int" && WIDE_KINDS.has(type.number_kind);
}

// A value of a row, as the document describes it. Its sections describe one
// Go type between them, so each adds what it says to the same value.
class Value implements ReadPlace {
  bigint = false;
  private readonly members = new Map<string, Value>();
  // Every element of a list, or every value of a map.
  private each: Value | undefined;

  at(key: string | number): Value | undefined {
    const member = typeof key === "string" ? this.members.get(key) : undefined;
    return member ?? this.each;
  }

  member(name: string): Value {
    let member = this.members.get(name);
    if (member === undefined) {
      member = new Value();
      this.members.set(name, member);
    }
    return member;
  }

  every(): Value {
    this.each ??= new Value();
    return this.each;
  }

  type(type: Typed): void {
    if (isWide(type)) this.bigint = true;
    if (holdsWideElements(type)) this.every().bigint = true;
  }

  /** Makes `name`'s value, or every one's, `value` itself: a type that
   *  holds itself, of which a section may already describe a level. */
  repeat(name: string | undefined, value: Value): void {
    const described = name === undefined ? this.each : this.members.get(name);
    if (described !== undefined) value.absorb(described, new Set());
    if (name === undefined) this.each = value;
    else this.members.set(name, value);
  }

  private absorb(other: Value, absorbed: Set<Value>): void {
    if (other === this || absorbed.has(other)) return;
    absorbed.add(other);
    if (other.bigint) this.bigint = true;
    for (const [name, member] of other.members) this.member(name).absorb(member, absorbed);
    if (other.each !== undefined) this.every().absorb(other.each, absorbed);
  }
}

// addFilterFields adds the fields a filter names: a column's member, or one
// within its document by a dotted path, whose lists' elements are its
// `elements`. A relation's keys are text wherever an answer holds them.
function addFilterFields(row: Value, fields: Readonly<Record<string, FilterFieldSchema>>): void {
  for (const [path, field] of Object.entries(fields)) {
    if (field.relation !== undefined) continue;
    let value = row;
    for (const segment of path.split(".")) value = value.member(segment);
    value.type(field);
    if (field.elements !== undefined) addFilterFields(value.every(), field.elements);
  }
}

// addBodyFields adds a body's members and those of the typed documents they
// hold.
function addBodyFields(row: Value, fields: Readonly<Record<string, BodyFieldSchema>>): void {
  for (const [name, field] of Object.entries(fields)) {
    if (field.relation !== true) addValue(row.member(name), field, []);
  }
}

// addValue adds what a value schema says of value, which `above` holds,
// innermost last.
function addValue(value: Value, schema: ValueSchema, above: readonly Value[]): void {
  value.type(schema);
  const holders = [...above, value];
  const below = (name: string | undefined, held: ValueSchema) => {
    const repeated = held.repeats === undefined ? undefined : holders.at(-held.repeats);
    if (repeated !== undefined) value.repeat(name, repeated);
    else addValue(name === undefined ? value.every() : value.member(name), held, holders);
  };
  for (const [name, member] of Object.entries(schema.members ?? {})) below(name, member);
  const each = schema.element ?? schema.values;
  if (each !== undefined) below(undefined, each);
}

// addPatchPaths adds the paths a patch names whole. A pattern's are
// PatternPlace's.
function addPatchPaths(row: Value, paths: Readonly<Record<string, PatchPathSchema>>): void {
  for (const [pointer, path] of Object.entries(paths)) {
    if (path.relation === true || pointer === "" || isPattern(pointer)) continue;
    let value = row;
    for (const token of pointer.slice(1).split("/")) value = value.member(token.replaceAll("~1", "/").replaceAll("~0", "~"));
    addValue(value, path, []);
  }
}

// A value of a row whose document types 64-bit integers by a pattern
// (`/dims/*`), which each path takes unless a more specific one does.
class PatternPlace implements ReadPlace {
  constructor(
    private readonly paths: Record<string, PatchPathSchema>,
    private readonly pointer: string,
    private readonly value: ReadPlace | undefined,
    private readonly isElement: boolean,
  ) {}

  get bigint(): boolean {
    const type = resolvePath(this.paths, this.pointer);
    return this.isElement || this.value?.bigint === true || (type !== undefined && isWide(type));
  }

  at(key: string | number): PatternPlace {
    const type = resolvePath(this.paths, this.pointer);
    const isElement = typeof key === "number" && type !== undefined && holdsWideElements(type);
    return new PatternPlace(this.paths, `${this.pointer}/${escapePointerToken(String(key))}`, this.value?.at(key), isElement);
  }
}

const rows = new WeakMap<ResourceSchema, ReadPlace>();

/** A row of the resource `schema` describes. */
export function rowPlace(schema: ResourceSchema): ReadPlace {
  let place = rows.get(schema);
  if (place === undefined) {
    place = newRowPlace(schema);
    rows.set(schema, place);
  }
  return place;
}

function newRowPlace(schema: ResourceSchema): ReadPlace {
  const row = new Value();
  addFilterFields(row, schema.filter?.fields ?? {});
  addPatchPaths(row, schema.patch?.paths ?? {});
  addBodyFields(row, schema.create?.fields ?? {});
  addBodyFields(row, schema.replace?.fields ?? {});
  const paths = schema.patch?.paths ?? {};
  const patterned = Object.entries(paths).some(([pointer, path]) => isPattern(pointer) && (isWide(path) || holdsWideElements(path)));
  return patterned ? new PatternPlace(paths, "", row, false) : row;
}

// The members of a page and of a write's answer that list rows.
const ROW_LISTS: ReadonlySet<string | number> = new Set(["items", "created", "updated", "existing", "deleted"]);

/** A page's or a write's answer: lists of `row`, beside the rows a page
 *  expands, `expanded` holding a row of each path it names. */
export function answerPlace(row: ReadPlace, expanded: ReadonlyMap<string, ReadPlace>): ReadPlace {
  return placeOf((key) => {
    if (key === "_expanded") return expandedPlace(expanded);
    return ROW_LISTS.has(key) ? everyPlace(row) : undefined;
  });
}

/** A get's answer: the members of `row`, beside the rows it expands. */
export function gotPlace(row: ReadPlace, expanded: ReadonlyMap<string, ReadPlace>): ReadPlace {
  return placeOf((key) => (key === "_expanded" ? expandedPlace(expanded) : row.at(key)));
}

// expandedPlace is an answer's _expanded: by relation or path, its rows by id.
function expandedPlace(expanded: ReadonlyMap<string, ReadPlace>): ReadPlace {
  return placeOf((key) => {
    const row = expanded.get(String(key));
    return row && everyPlace(row);
  });
}

function everyPlace(place: ReadPlace): ReadPlace {
  return placeOf(() => place);
}

function placeOf(at: ReadPlace["at"]): ReadPlace {
  return { bigint: false, at };
}

/**
 * A schema document, or a list of them, as parsed: a body member's `default`
 * is a value of the member's type, so its integers are read as a row's.
 */
export function schemaPlace(held: unknown): ReadPlace {
  return placeOf((key) => {
    if (Array.isArray(held)) return schemaPlace(held[Number(key)]);
    if (!isRecord(held)) return undefined;
    if (key === "default" && typeof held["data_type"] === "string") {
      const value = new Value();
      addValue(value, held as unknown as ValueSchema, []);
      return value;
    }
    return schemaPlace(held[key]);
  });
}
