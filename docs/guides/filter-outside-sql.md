# Evaluate filters outside SQL

How a backend that is not one of quarry's SQL providers evaluates a parsed filter: `filtermem.Evaluate` over rows in memory, and the grammar rules a backend of its own keeps to agree with quarry.

A backend that holds rows in memory evaluates a parsed filter with `filtermem.Evaluate(ast.Root, row)`, the reference evaluator: it returns the row's `filtermem.Truth` (`True`, `False` or `Unknown`) under the rules the SQL dialects render, and the row is selected only on `True`. `filtertest` runs every conformance case on it beside SQLite and PostgreSQL.

```go
row := filtermem.ColumnRow(func(column filter.ColumnRef) (any, bool) {
	v, ok := columns[column.Column] // the Go values stored under each column of the table
	return v, ok && column.Table == table
})
truth, err := filtermem.Evaluate(parsed.AST().Root, row)
if err != nil {
	return err
}
selected := truth == filtermem.True
```

| Rule | Meaning |
|---|---|
| NULL | a comparison with a NULL value or an absent path member, or with a NULL operand (`nil`, a nil pointer, a NULL `driver.Valuer`), is `Unknown`; `$and`, `$or` and `$not` are three-valued, so `$ne`, `$nin` and `$not` never select it |
| Empty sets | `$in: []` is `False` and `$nin: []` `True`, NULL or not |
| Order | each type's one order, `corevalue.CompareCanonical`, which keysets, key order and patch policies share: numbers and decimals by exact value; strings by code point; UUIDs, timestamps and dates by canonical text; booleans false before true |
| Documents and arrays | jsonb's `=` and `@>` (`corevalue.JSONEqual`, `JSONContains`, `JSONHasKey`); an array column `$contains` every listed element; `$some` / `$none` / `$every` over the elements, never Unknown |
| Patterns | `$like` / `$ilike` as `MatchLike`; `$contains` on a string is a case-sensitive substring |
| Geo | `$near` by the WGS 84 geodesic distance, `$within` / `$intersects` a box or polygon with its boundary, as PostGIS decides them on a JSONB point; a NULL point is `Unknown`; native `geography` / `geometry` storage is E2115 |
| Unknown | SQL's unknown (`filter.UnknownConstraint`) is `Unknown` |
| Not evaluable | a membership or raw-SQL predicate is `Unknown`, so it never admits a row its SQL would refuse; a relation predicate is `filter.ErrRelationUnresolvable`: only SQL evaluates memberships and relations |
| Refusals | a filter the SQL builders refuse is refused with their error, whatever the row; so are an operand its field's type does not hold and a relation predicate |

More on two of those rules:

- Order:
  - A stored float's or decimal's NaN is greater than every number ([non-finite numbers](lists.md#non-finite-numbers)).
  - A float32 field's values order at float32 precision, as its column holds them, so a patch policy's `0.1` names the `0.1` a float32 path writes.
  - So canonical text orders by a UUID's bytes (PostgreSQL's uuid order, and the lowercase text SQLite compares), a timestamp's instant and a date's day in any spelling.
- Refusals: `Evaluate` compiles the filter first (`filtermem.CompileFilter`), so a refused condition under a sibling that decides the row is refused too, as the builder refuses the statement before it runs.

A caller evaluating many rows compiles the filter once with `filtermem.CompileFilter` and calls `CompiledFilter.Evaluate` on each row, which reads no operand or set again.

A `filtermem.Row` returns each field's value in the canonical domain filter values normalize to (`filtermem.Row` documents it).

`filtermem.ColumnRow` reads a row stored as Go values by column:

- The column is the `filter.ColumnRef` a field reads (`FieldSchema.ColumnRef`): `Column` of `Table`, a path's document column, or `Expr` alone for a computed field. It is held as the field's own strings so a lookup builds no name per row (`ColumnRef.String` is the `table.column` name, for a row keyed by it).
- It converts each with `filtermem.ColumnValue` (drivers' `Valuer`s, decimals, times and UUIDs as SQL compares them; JSON text decoded) and each path with `filter.PathValue`.
- A column the row lacks is an error, never NULL.

JSON text is read on every read, once for each condition on its paths:

- A store that evaluates many filters over the same rows reads each document once with `filtermem.DecodeDocument` (or `filtermem.DecodeDocumentString`, which shares the string it reads) and returns a pointer to the `filtermem.Document` for its column.
- Every reader of a document (`PathValue`, `ColumnValue`, `ColumnRow`, `KeyValueOrder`, `FacetKeys`, `Evaluate`) takes that pointer as it takes the text.
- A `Document` holds no pointer but its text and its fixed-size entries, so the collector scans neither, and a path's member is compared, sorted and faceted from its entry without allocating.
- A `Document` value rather than a pointer is copied to the heap on each read.

`filtermem.RowFunc` adapts any other source. Run `filtertest.Run`, `filtertest.RunPaths`, `filtertest.RunGeo` and `filtertest.RunPolicy` (with `sql` false, which skips the cases only SQL evaluates) to prove a row adapter.

## Read the tree yourself

A server that authorizes the fields a request filters by, or adds a policy for each table it reaches, needs no traversal of its own. A parsed filter names both, at every depth and each once:

```go
for _, field := range parsed.Fields() {
	if !caller.MayRead(field.Table, field.ExternalName) {
		return errForbidden
	}
}
related := map[string]*filter.PolicyConstraints{}
for _, relation := range parsed.Relations() {
	table := relation.Relation.RelatedTable()
	related[table] = policyFor(caller, table)
}
```

- **`Fields`** are the filter's own rows' and those of the related rows its relation predicates filter, told apart by `Table`. A condition on an array's elements reads the array.
- **`Relations`** are the relation fields it names, one inside another's predicate included.

Any other question is a walk. `FilterAST.Walk` visits every node once, a node before its children, and stops or passes over a node's children where the visitor says:

```go
err := parsed.AST().Walk(func(n *filter.FilterNode) error {
	if n.Field != nil && n.Field.Relation != nil {
		return filter.ErrSkipChildren // the related rows' own conditions
	}
	if n.Op == filter.OpILike {
		return fmt.Errorf("%s takes no $ilike on this route", n.Field.ExternalName)
	}
	return nil
})
```

`filter.ErrStopWalk` ends the walk with no error. The tree is the filter as parsed: `$every` is `OpNone` over `OpIsNotTrue`, and a key compared with a relation is `OpSome` or `OpNone` over the target's key.

## Grammar rules for a backend

A backend that reads a `filter.FilterAST` itself, in SQL of its own or over rows in memory, agrees with quarry's builders and with `Evaluate` only where it applies the grammar's rules as they do. The grammar exports each one:

- **Operators.** `FilterOperator.IsNullTest` reports `null`, `not_null` and `exists`, one capability: a field that declares any of them allows all three. `FilterOperator.IsGeo` reports `near`, `within` and `intersects`. `filter.TypeTakes(dt, op)` reports whether a field of data type `dt` may declare `op`: it is `filter.OperatorsFor(dt, false)` read without the copy that function returns. A tree built in code never met the parser, so a backend refuses an operator its field's type does not take.
- **Geo operands.** `filter.ValidateGeoValue(field, value)` holds a `*GeoDistance`, a `*GeoBoundingBox` or a `*GeoPolygon` to what the parser holds a request's to: a point in range, a distance that parses, corners in order, a polygon of 3 to 100 points in range.
- **Array elements.** `FieldSchema.IsScalarArray` tells an array column or an array path from a relation, and `filter.ElementOf(array)` is the field its `$some` / `$none` conditions are on.
- **Relations.** `filter.RelatedShorthand(node)` is a key comparison on a relation as the `$some` / `$none` predicate it abbreviates; a relation compared by key alone is returned as it is.
- **Facets.** `FieldSchema.FacetConfig` is a field's facet, terms where it declares none. `filter.CheckFacet` and `filter.CheckFacetKeys` refuse the facets no two backends count alike, and `filter.FacetValueType` is the type of the values a terms facet counts.
- **Lookups.** `Lookup.ValidateProjecting(n)` refuses a lookup that cannot be built, or that projects other than `n` columns; `Lookup.Projected` is the columns it projects.
- **Computed columns and keys.** `ResourceSchema.Computes(column)` reports a computed column. `CursorKey.NumberPath` reports an int or float path key, whose cursor values are its members' canonical decimal text.
- **Search.** `SearchSchema.TermError(cause)` is the E2073 a refused search term returns, naming the parameter the term arrives in.
- **Policy.** `filter.ApplyPolicyConstraintsAnchored` merges a policy at an instant the backend has read already and reads no clock, where `filter.ApplyPolicyConstraintsAt` reads the wall clock for a zero instant: a backend that parsed its request with `FilterParser.At` passes the same instant, so the policy and the filter resolve against one.
