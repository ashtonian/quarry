// The rules a typed document's members publish (`ValueSchema.members`,
// `element`, `values` and `exact_items`), held to the document a write gives
// a field, as the Go parser holds them.

import { compareDecimals, isDecimal } from "../core/decimal.js";
import { Code } from "../core/codes.js";
import type { SchemaValidationError } from "../core/errors.js";
import { escapePointerToken } from "../core/json.js";
import { isRecord } from "../core/problem.js";
import type { BodyFieldSchema, ValueSchema } from "./types.js";
import { constraintFailures, memberPlace, nullRefusal, refusal, subject, typeRefusal } from "./value.js";
import type { Place } from "./value.js";

/** The write a value is judged for. */
export type Write = "create" | "replace" | "patch";

// The most failures the server reports for one field (Go
// patch.maxOperationFailures).
const MAX_FIELD_FAILURES = 10;

/** What a typed document's rules find of a value a write gives a field. */
export interface DocumentVerdict {
  /** The refusals, at most the ten the server reports of one field. */
  readonly failures: SchemaValidationError[];
  /**
   * Whether it holds a value its type does not take that the schema tells
   * of, a fixed-size array of another length or a member sent under two
   * names: the server refuses that before it holds the value to any
   * constraint.
   */
  readonly unfit: boolean;
}

/**
 * The member rules `value`, what `write` gives the field at `at`, breaks in
 * the typed document the value schema `path` describes, each refusal at the
 * member it is about (E2077): the members it leaves out that the write
 * requires, then the values its type does not take, a fixed-size array of
 * another length (`exact_items`) and a member sent under two names, or else
 * the constraints of the members it holds. No failures for a value whose
 * schema states no member rules.
 *
 * A merge patch's object merges into the stored document, so it is judged
 * for the members it names alone; every other value is written whole. A
 * member left out that has a default is the server's to fill.
 *
 * What the schema does not state is left to the server: a member the type
 * does not have, and a member's own type, which its JSON may not show. A
 * document that holds one is judged only for what it leaves out and for the
 * values its type does not take, as the server cannot read the rest of it
 * either.
 */
export function judgeDocument(at: Place, value: unknown, path: ValueSchema, write: Write): DocumentVerdict {
  if (!holdsRules(path) || typeof value !== "object" || value === null) return { failures: [], unfit: false };
  // The document as it is sent: toJSON called, undefined members gone.
  const text = JSON.stringify(value) as string | undefined;
  if (text === undefined) return { failures: [], unfit: false };
  const sent: unknown = JSON.parse(text);
  const check = new DocumentCheck(at, write);
  const root: Level = { schema: path, above: undefined };
  if (write === "patch" && isRecord(sent)) {
    check.merge(sent, root, "");
  } else {
    check.whole(sent, root, "");
  }
  return { failures: check.failures().slice(0, MAX_FIELD_FAILURES), unfit: check.holdsUnfit() };
}

function holdsRules(schema: ValueSchema): boolean {
  return schema.members !== undefined || schema.element !== undefined || schema.values !== undefined || schema.exact_items !== undefined;
}

// A value's schema within the document, and the value that holds it, which a
// type that holds itself names its rules by (`repeats`).
interface Level {
  readonly schema: ValueSchema;
  readonly above: Level | undefined;
}

function levelBelow(above: Level, schema: ValueSchema): Level {
  if (schema.repeats === undefined) return { schema, above };
  let level: Level | undefined = above;
  for (let up = 1; up < schema.repeats; up++) level = level?.above;
  return level ?? { schema, above };
}

// A member the document leaves out; unfilled where its zero value breaks its
// constraints, which a holder its type leaves out when it is empty does not
// write.
interface Missing {
  readonly error: SchemaValidationError;
  readonly unfilled: boolean;
}

class DocumentCheck {
  private missing: Missing[] = [];
  // The values the document's type does not take, in the order the server
  // finds them: the fixed-size arrays of another length than their type's
  // and the members sent under two names.
  private unfit: SchemaValidationError[] = [];
  private broken: SchemaValidationError[] = [];
  private unreadable = false;
  // The declared names of each struct's members by the names sent.
  private readonly names = new Map<Record<string, BodyFieldSchema>, Map<string, string | undefined>>();

  constructor(private readonly at: Place, private readonly write: Write) {}

  /** The refusals, in the server's order: the members left out, then the
   *  values the type does not take, or else the constraints broken. One
   *  broken at or below a member refused already is not reported again. */
  failures(): SchemaValidationError[] {
    const missing = this.missing.map((m) => m.error);
    if (this.unreadable || this.holdsUnfit()) return [...missing, ...this.unfit];
    const refused = missing.map((error) => error.path ?? "");
    const broken = this.broken.filter(({ path = "" }) => !refused.some((at) => path === at || path.startsWith(`${at}/`)));
    return [...missing, ...broken];
  }

  /** Whether the document holds a value its type does not take. */
  holdsUnfit(): boolean {
    return this.unfit.length > 0;
  }

  /** Judges a value other than null written whole at `below`. */
  whole(sent: unknown, level: Level, below: string): void {
    const { members, element, values } = level.schema;
    const value = this.sized(sent, level.schema, below);
    if (element) {
      if (!Array.isArray(value)) {
        this.unreadable = true;
        return;
      }
      value.forEach((item: unknown, i) => {
        this.entry(item, element, level, `${below}/${String(i)}`);
      });
      return;
    }
    if (!members && !values) return;
    if (!isRecord(value)) {
      this.unreadable = true;
      return;
    }
    if (members) {
      this.object(value, members, level, below);
      return;
    }
    if (!values) return;
    for (const key of Object.keys(value).toSorted()) {
      this.entry(value[key], values, level, `${below}/${escapePointerToken(key)}`);
    }
  }

  // sized refuses a list of another length than the fixed-size array its
  // schema describes, and is the value as the server reads it: no element
  // past the array's length.
  private sized(value: unknown, schema: ValueSchema, below: string): unknown {
    const exact = schema.exact_items;
    if (exact === undefined || !Array.isArray(value) || value.length === exact) return value;
    const at = memberPlace(this.at, below);
    this.unfit.push(refusal(at, Code.PatchValueInvalid, `${subject(at)} must hold exactly ${String(exact)} elements, got ${String(value.length)}`));
    return value.slice(0, exact);
  }

  // entry judges a list's element or a map's value. A null whose type holds
  // none is its zero value: an object of no members, or a fixed-size
  // array's elements, each such a null. An element of the field's own list
  // is its column's to take or refuse.
  private entry(value: unknown, schema: ValueSchema, holder: Level, below: string): void {
    const level = levelBelow(holder, schema);
    if (value !== null) {
      this.whole(value, level, below);
      return;
    }
    if (schema.nullable) return;
    if (holder.above === undefined && holder.schema.element) {
      this.unreadable = true;
      return;
    }
    const held = level.schema;
    if (held.members) {
      this.whole({}, level, below);
      return;
    }
    if (held.exact_items === undefined || !held.element) return;
    for (let i = 0; i < held.exact_items; i++) this.entry(null, held.element, level, `${below}/${String(i)}`);
  }

  // object judges a struct's object: the members it gives, then those it
  // leaves out. A member it gives under two names, as "w" and "W" are both a
  // member named w, is refused at the member, as the server's decode refuses
  // it, and neither value is judged.
  private object(value: Record<string, unknown>, members: Record<string, BodyFieldSchema>, level: Level, below: string): void {
    const given = new Map<string, unknown>();
    const twice = new Set<string>();
    for (const [name, member] of Object.entries(value)) {
      const declared = this.declaredName(members, name);
      if (declared === undefined) continue;
      if (given.has(declared)) {
        twice.add(declared);
        continue;
      }
      given.set(declared, member);
    }
    const schemas = Object.entries(members).toSorted(([a], [b]) => (a < b ? -1 : 1));
    for (const [name, schema] of schemas) {
      if (!given.has(name)) continue;
      const memberBelow = `${below}/${escapePointerToken(name)}`;
      if (twice.has(name)) {
        const at = memberPlace(this.at, memberBelow);
        this.unfit.push(refusal(at, Code.PatchValueInvalid, `${subject(at)} is sent more than once`));
        continue;
      }
      this.member(given.get(name), schema, level, memberBelow);
    }
    for (const [name, schema] of schemas) {
      if (!given.has(name)) this.leftOut(schema, `${below}/${escapePointerToken(name)}`);
    }
  }

  private member(value: unknown, schema: BodyFieldSchema, holder: Level, below: string): void {
    if (value !== null) {
      this.heldWhenEmpty(value, schema, () => {
        this.whole(value, levelBelow(holder, schema), below);
      });
      if (!emptyValue(value) || schema.refuses_empty) this.constraints(value, schema, below);
      return;
    }
    if (schema.nullable) {
      if (this.write === "patch" && requiredItself(schema)) this.refuseMissing(below, "is required on patch, so it cannot be null");
      return;
    }
    if (!this.mustHoldElement(value, schema, below)) this.leftOut(schema, below);
  }

  /** Judges a merge patch's object at `below`: the members it names, a null
   *  deleting one. */
  merge(value: Record<string, unknown>, level: Level, below: string): void {
    const { members, values } = level.schema;
    for (const key of Object.keys(value).toSorted()) {
      const at = `${below}/${escapePointerToken(key)}`;
      const given = value[key];
      if (members) {
        const schema = Object.hasOwn(members, key) ? members[key] : undefined;
        if (schema) {
          this.mergedMember(given, schema, level, at);
        } else if (this.declaredName(members, key) !== undefined) {
          // A merge names a member as its type does.
          this.unreadable = true;
        }
      } else if (values && given !== null) {
        this.mergedValue(given, levelBelow(level, values), at);
      } else if (!values) {
        this.unreadable = true;
      }
    }
  }

  private mergedMember(value: unknown, schema: BodyFieldSchema, holder: Level, below: string): void {
    if (value !== null) {
      this.heldWhenEmpty(value, schema, () => {
        this.mergedValue(value, levelBelow(holder, schema), below);
      });
      this.constraints(value, schema, below);
      return;
    }
    if (requiredItself(schema)) {
      this.refuseMissing(below, "is required on patch, so a merge cannot delete it");
      return;
    }
    this.mustHoldElement(value, schema, below);
  }

  private mergedValue(value: unknown, level: Level, below: string): void {
    if (isRecord(value) && holdsRules(level.schema)) {
      this.merge(value, level, below);
      return;
    }
    this.whole(value, level, below);
  }

  // leftOut refuses a member the write requires, at the members its refusal
  // names. One with a default is the server's to fill.
  private leftOut(schema: BodyFieldSchema, below: string): void {
    if (!schema.required) return;
    if (!schema.required_at) {
      this.refuseMissing(below, `is required on ${this.write}`, schema.refuses_empty);
      return;
    }
    for (const member of schema.required_at) this.refuseMissing(below + member, `is required on ${this.write}`, true);
  }

  private refuseMissing(below: string, why: string, unfilled = false): void {
    const at = memberPlace(this.at, below);
    this.missing.push({ error: refusal(at, Code.PatchValueInvalid, `${subject(at)} ${why}`), unfilled });
  }

  // mustHoldElement refuses a null for a list that must hold an element, and
  // reports whether it did.
  private mustHoldElement(value: unknown, schema: ValueSchema, below: string): boolean {
    if ((schema.min_items ?? 0) === 0) return false;
    const refused = nullRefusal(memberPlace(this.at, below), value, schema);
    if (refused) this.broken.push(refused);
    return refused !== undefined;
  }

  private constraints(value: unknown, schema: ValueSchema, below: string): void {
    const at = memberPlace(this.at, below);
    if (typeRefusal(at, value, schema)) {
      this.unreadable = true;
      return;
    }
    this.broken.push(...constraintFailures(at, value, schema));
  }

  // heldWhenEmpty judges an object with `judge`, but for the constraints of
  // one the document may not hold: a struct held by value that may be left
  // out, though empty it would break its members' constraints, is one its
  // type leaves out when it is empty.
  private heldWhenEmpty(value: unknown, schema: BodyFieldSchema, judge: () => void): void {
    const missing = this.missing.length;
    const broken = this.broken.length;
    judge();
    if (!isRecord(value) || schema.nullable || schema.required || schema.default !== undefined || !empty(value)) return;
    this.broken = this.broken.slice(0, broken);
    this.missing = this.missing.filter((m, i) => i < missing || !m.unfilled);
  }

  // declaredName is the member of a struct that takes the name sent, as Go's
  // encoding/json matches one: exactly, else by simple case folding.
  private declaredName(members: Record<string, BodyFieldSchema>, name: string): string | undefined {
    if (Object.hasOwn(members, name)) return name;
    let known = this.names.get(members);
    if (!known) {
      known = new Map();
      this.names.set(members, known);
    }
    if (!known.has(name)) {
      const folded = new RegExp(`^${name.replace(/[\\^$.*+?()[\]{}|/]/gu, "\\$&")}$`, "iu");
      known.set(name, Object.keys(members).toSorted().find((declared) => folded.test(declared)));
    }
    return known.get(name);
  }
}

// requiredItself reports a member its own tag requires, not one whose
// members do.
function requiredItself(schema: BodyFieldSchema): boolean {
  return schema.required === true && schema.required_at === undefined;
}

// emptyValue reports a value a type may leave out of its document for being
// empty: "", 0, in either wire form, or a list of no elements.
function emptyValue(value: unknown): boolean {
  if (Array.isArray(value)) return value.length === 0;
  return value === "" || (isDecimal(value) && compareDecimals(value, 0) === 0);
}

// empty reports a value that holds nothing: null, false, an emptyValue, or
// an object of such values.
function empty(value: unknown): boolean {
  if (isRecord(value)) return Object.values(value).every(empty);
  return value === null || value === false || emptyValue(value);
}
