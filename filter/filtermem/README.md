# quarry/filter/filtermem

The reference evaluator of what [`filter`](../README.md) parses: a filter's three-valued truth on a row held in memory, as SQL gives it. It also holds the document reader and the facet keys a backend that serves rows from memory needs. [`filter/filtertest`](../filtertest/README.md) holds it and every SQL dialect to one answer.

- **[Evaluate filters outside SQL](../../docs/guides/filter-outside-sql.md)** is the guide, with the [grammar rules for a backend](../../docs/guides/filter-outside-sql.md#grammar-rules-for-a-backend).
- **The [evaluator example](example_test.go)**, a parsed filter deciding rows whose document column is decoded once, is compiled and output-checked in the unit suite.
- **Configuration:** none. A filter's limits are the parser's (`core.ParserConfig`), applied before it is evaluated.

## Where to start

- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/filter/filtermem). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../../docs/README.md).

## Evaluate a filter

- **`Evaluate`** gives a filter's three-valued `Truth` (`True`, `False`, `Unknown`) on one row, as SQL gives it: the filter compiled, then evaluated.
- **`CompileFilter`** compiles a filter once for many rows, into a plan of its nodes in pre-order.
  - Each node holds its operand, `$in` / `$nin` set or key set read once as the `corevalue.Scalar`s the value it meets is read as: a column's in its type, a document member's in its member type.
  - So `CompiledFilter.Evaluate` decides a row by its own values alone, a set's or key set's member found in O(1), without boxing a value or allocating.
- **`CompiledFilter`**: the zero value selects every row, and it is safe for concurrent use.

### What it refuses

`CompileFilter` and `Evaluate` refuse what the SQL builders refuse, with their error, whatever rows the filter would read. A parsed filter reaches none of the first group:

- A programmatic tree's malformed node: a nil node, a logical node of no children, a `$not` of other than one, a condition of no field, a key set of no table, columns or keys.
- `$some` / `$none` on a field of no elements, and a JSON array document's condition on a field that is no element path.
- An operator the field's type does not define, an operand its operator does not take, and an operand its field's type does not hold.

Two things only SQL evaluates. Serve them from a SQL provider:

- **A relation predicate** is `filter.ErrRelationUnresolvable`.
- **A geo operator on native `geometry` or `geography` storage** is refused with E2115.

A `Row` that has no column a field reads is an error, never NULL, so a misspelt column cannot admit or hide a row.

## Rows and documents

| Type | What it is |
|---|---|
| `Row` | A field's value in the canonical domain |
| `RowFunc` | A function as a `Row` |
| `ColumnRow` | A row of Go values read by column, given the `filter.ColumnRef` a field reads (`filter.FieldSchema.ColumnRef`, the field's own strings, so a lookup builds no name per row); paths through `filter.PathValue` |
| `ElementRow` | The row a `$some` / `$none` condition is evaluated on: one array element, its element paths read on the decoded element, or on the entries of an element of a `Document`, which `Evaluate` reads in place |
| `ColumnValue` | One stored value in that domain: an array a `[]any` of its elements, each normalized to its element type |
| `Document` | A document read once, which every reader takes in place of its JSON text |

`DecodeDocument` and `DecodeDocumentString` read a `Document`; `DecodeDocumentString` shares the string it reads.

- **What it holds:** its text and an index of its values in fixed-size entries free of pointers, so the collector scans none. An object's members are sorted by key for a binary search, and a number is read to its canonical decimal text and the value `corevalue.CompareNumbers` reads.
- **How it is read:** a path's member is compared, keyed, sorted and faceted from its entry without boxing it. Nothing decodes the text again but a reader asking for Go values, off the hot path.

## Facets and reference semantics

- **`FacetKeys`** gives a value's bucket keys, its canonical text, for a backend counting in Go.
  - A column's value is read into its `corevalue.Scalar` through `corevalue.StoredScalarOf` and keyed by `corevalue.Scalar.CanonicalText`, so a value held in its canonical form is neither normalized nor boxed.
  - A field whose values have no key every backend reads alike is refused, as `filtersql.BuildFacetQuery` refuses it, once per call.
- **`MatchLike`** is `$like` and `$ilike`.
- **`JSONContains` and `JSONHasKey`** are the document operators. Document equality is `corevalue.JSONEqual`.

## Security

The evaluator reads values and runs no SQL. A membership and a raw-SQL predicate are `Unknown`, so a row is never admitted where its statement would refuse it; authorization that depends on one must run in SQL. A server policy merged into the filter (`filter.ApplyPolicyConstraints`) is evaluated with it. See [trust boundaries](../../docs/operations/trust-boundaries.md).

## Code map

| File | Responsibility |
|------|----------------|
| `evaluate.go` | `Evaluate`, the reference evaluator: its rules, compiled and evaluated; `Row`, `RowFunc`, `ColumnRow`, `ColumnValue`, `ElementRow` |
| `compiled.go` | `CompileFilter`, `CompiledFilter` (`Evaluate`) |
| `plan.go` | The plan a filter compiles to: each node's refusal, operand, set and key set decided once as it compiles, and its evaluation on a row, an element of a scalar array or an element of a JSON array document. It is the one definition of the evaluator's semantics |
| `array.go` | Scalar arrays read as `corevalue.Scalar`s: the one element reader over an array column's `[]any` or a path's member array in a `Document` |
| `evaluate_geo.go` | The geo operators' tests of a JSONB point, through `internal/geo` |
| `key_set.go` | A key constraint's in-memory expansion: the OR, over its keys, of each column's equality |
| `facet_keys.go` | `FacetKeys`: a value's bucket keys, for a backend counting in Go |
| `document.go` | `Document`, an alias of `internal/jsondoc`'s, and `DecodeDocument`, `DecodeDocumentString`, `JSONContains` and `JSONHasKey`, which forward to that package |
| `document_eval.go` | A document operator's truth on a document column's value, as `internal/jsondoc` decides jsonb's `=`, `@>` and `?`; which member types compare by their `corevalue.Scalar` alone |
| `like.go` | `MatchLike`, which forwards to the LIKE patterns of `internal/filterbase` |

- **Imports:** `quarry/filter`, `quarry/core`, `quarry/core/corevalue`, `quarry/quarryerr`, `quarry/internal/jsondoc` (the document reader), `quarry/internal/geo`, `quarry/internal/filterbase`, `quarry/internal/filterkit` (the refusals and operand readings it shares with `filtersql`), `gowalker` (type text in errors).
- **Imported by:** backends that hold rows in memory. In this module, the in-memory conformance backend (`quarry/internal/corpus`) and the tests of `filter/filtertest`.
- **Boundary:** it does not import `filtersql`, nor `filtersql` it, which the layout test holds (`TestLayout_FilterBackendsStandOnTheGrammar`).
- **I/O:** none. It evaluates rows the caller holds, so it has no health check, metrics or logs of its own.
