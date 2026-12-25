import { Code } from "../core/codes.js";
import { SchemaValidationError, SchemaValidationErrors } from "../core/errors.js";
import { judgeDocument } from "./document.js";
import type { Write } from "./document.js";
import { resolvePath } from "./pattern.js";
import type { PatchOp, PatchSchema, ValueSchema } from "./types.js";
import { constraintFailures, fieldPlace, membershipFailures, nullRefusal, refusal, typeRefusal } from "./value.js";
import type { Place } from "./value.js";

/**
 * Validate a JSON Merge Patch against a PatchSchema as the Go parser does:
 * each key is a patchable top-level path (an RFC 6901 JSON Pointer, matched
 * against the schema's keys and its `*` / `**` patterns as the server
 * matches them), null
 * only where the path is nullable (and `remove` allowed) and not required on
 * patch, every other value
 * of the path's type — numbers integral and within the path's Go kind,
 * strings in its enum, values within its bounds, arrays of its element type
 * within its element counts (each element in the enum and bounds), a
 * document's list within the counts its path states (a column of structs),
 * a relation's membership a list of keys of its element type, or of arrays of
 * a value per key column for a target key of several, none null (a null
 * membership is the clear) —
 * a typed document's members within the rules the schema publishes for them
 * (`judgeDocument`) —
 * and the operation count within the maximum, counting each
 * top-level member and each nested object below it. The corpus
 * testdata/patch_conformance.json holds the two to one answer per input.
 * Formats the client cannot judge exactly (timestamp and UUID spellings),
 * the shape of a JSON document, and the server's depth and size bounds are
 * left to the server.
 */
export function validatePatch(input: Record<string, unknown>, schema: PatchSchema): void {
  const fields = Object.keys(input);

  const ops = mergeOperations(input, 1);
  if (schema.max_operations > 0 && ops > schema.max_operations) {
    throw new SchemaValidationError(
      "*", Code.TooManyOps,
      `Too many patch operations (${String(ops)}). Maximum: ${String(schema.max_operations)}`,
    );
  }

  const failures = fields.toSorted().flatMap(field => validateField(field, input[field], schema));
  const first = failures[0];
  if (failures.length === 1 && first) throw first;
  if (failures.length > 1) throw new SchemaValidationErrors(failures);
}

function validateField(field: string, value: unknown, schema: PatchSchema): SchemaValidationError[] {
  const at = fieldPlace(field);
  const pathSchema = resolvePath(schema.paths, at.path);
  if (!pathSchema) {
    return [refusal(at, Code.PatchFieldNotFound,
      `Field "${field}" is not patchable. Patchable fields: ${Object.keys(schema.paths).map(unescapePointer).join(", ")}`)];
  }
  const refusedNull = nullRefusal(at, value, pathSchema);
  if (refusedNull) {
    return [refusedNull];
  }
  if (value === null && pathSchema.required) {
    return [refusal(at, Code.OpNotAllowed, `Field "${field}" is required on patch, so a patch can neither remove it nor set it to null`)];
  }
  // A relation's null is the clear, a replace with no keys, as the parser
  // reads it.
  const op: PatchOp = value === null && !pathSchema.relation ? "remove" : "replace";
  if (!pathSchema.allowed_ops.includes(op)) {
    return [refusal(at, Code.OpNotAllowed,
      `Operation "${op}" is not allowed on "${field}". Allowed: ${pathSchema.allowed_ops.join(", ")}`)];
  }
  return value === null ? [] : validateValue(at, value, pathSchema, "patch", schema.max_relation_values ?? 0);
}

/**
 * The failures of a value other than null that `write` gives the field at
 * `at`, of the value schema `path`, as the parser judges a patch's or a
 * body's member: its type, the rules of a typed document's members, its
 * enum and bounds, an array's element type and counts, a document's list's
 * counts, a relation's keys and how many of them (`maxRelationValues`, 0
 * for no bound). Empty when it passes.
 */
export function validateValue(at: Place, value: unknown, path: ValueSchema, write: Write, maxRelationValues: number): SchemaValidationError[] {
  if (path.relation) return membershipFailures(at, value, path, maxRelationValues);
  const mistyped = typeRefusal(at, value, path);
  if (mistyped) return [mistyped];
  const document = judgeDocument(at, value, path, write);
  // The server refuses an array it cannot read before any constraint.
  if (document.resized) return document.failures;
  return [...document.failures, ...constraintFailures(at, value, path)];
}

/** A one-token pointer back to its key, for messages. */
function unescapePointer(pointer: string): string {
  return pointer.slice(1).replaceAll("~1", "/").replaceAll("~0", "~");
}

/** Mirrors the Go parser's merge-patch operation count. */
function mergeOperations(obj: Record<string, unknown>, depth: number): number {
  let ops = 0;
  for (const value of Object.values(obj)) {
    const nested = typeof value === "object" && value !== null && !Array.isArray(value);
    if (depth === 1 || nested) ops++;
    if (nested) ops += mergeOperations(value as Record<string, unknown>, depth + 1);
  }
  return ops;
}
