// What the conformance corpora record of a refusal's members, read from the
// errors the validators throw.

import type { SchemaValidationError } from "../core/errors.js";
import { SchemaValidationErrors } from "../core/errors.js";

/** The members the failures of `error` name, each once: a client reports the
 *  server's, in an order of its own. */
export function refusedPaths(error: SchemaValidationError): string[] {
  const failures = error instanceof SchemaValidationErrors ? error.errors : [error];
  return distinct(failures.flatMap(({ path }) => (path === undefined ? [] : [path])));
}

/** `paths`, each once, sorted. */
export function distinct(paths: readonly string[]): string[] {
  return [...new Set(paths)].toSorted();
}
