# Query JSON documents

How a request filters, sorts and facets by JSON columns: operators over a whole document, typed paths into it, and conditions on the elements of an array.

## JSON documents

A `map[string]any` or `json.RawMessage` field is a JSON document (`jsonb` on PostgreSQL, JSON text on SQLite); a struct field is too, once given `filter_ops`. The document's own operators compare, contain and test it as a whole; its members filter, sort and facet once declared as [JSON paths](#json-paths). A row's document holds its numbers as stored, a `json.Number` in an `any` ([numbers in a stored document](../reference/value-model.md#numbers-in-a-stored-document)):

<!-- output of Example_jsonDocuments -->
```text
{"attrs":{"$contains":{"color":"red","dims":{"w":10}}}}
postgres WHERE "products"."attrs" @> $1::jsonb … [{"color":"red","dims":{"w":10}}]
sqlite   WHERE (CASE WHEN "products"."attrs" IS NULL THEN NULL ELSE (CASE WHEN json_type("products"."attrs") = 'object' THEN (EXISTS (SELECT 1 FROM json_each("products"."attrs") je1 WHERE je1.key = ?1 AND (je1.type = 'text' AND je1.atom = ?2)) AND EXISTS … [color red dims w 10]
{"tags":{"$contains":["sale"]}}
postgres WHERE "products"."tags" @> $1 … [{sale}]
…
{"attrs.color":"red"}
[E2071] field 'attrs.color' is not filterable
```

The first holds when `attrs` holds these members, at any depth; SQLite, which has no `jsonb`, tests each member through `json_each`. The second holds when the native array holds every listed element. The third names a member no path declares, which is E2071.

- `{"attrs":{"color":"red"}}` is **whole-document equality**, not a partial match; use `$contains` for that. A `$gt` inside a `$contains` operand is data, a literal `"$gt"` key.
- `$has_key` is the key-presence predicate: `{"attrs":{"$has_key":"color"}}` holds when the document has a top-level `color`, whatever its value. A member deeper down is tested through a declared path: `{"attrs.dims.w":{"$null":false}}` holds when it holds a value of the path's type.
- `$null` / `$exists` on the document test the column, not a key: a stored JSON `null` and `{}` are both "exists". `{"$contains":{"color":null}}` finds an explicit JSON null.
- A declared member filters, sorts and facets like a column of its type ([JSON paths](#json-paths)); the whole document is no sort key. A [computed column](response-fields.md#computed-columns), or a `filter.FieldSchema` with your own `Expr`, is for an expression a path cannot express, such as a value computed from several members: quarry treats its SQL as trusted application code and leaves its typing and dialect to you.
- Index: `@>` is served by a GIN index (`jsonb_path_ops` is smaller when containment is the only query).

### Types that write themselves

A column of a struct, map or list type that is a `driver.Valuer`, or whose pointer is, holds whatever text `Value` writes ([types that write themselves](../reference/struct-tags.md#types-that-write-themselves)), which need not be JSON or an array, so the database reads nothing inside it but whether it is NULL.

A column is declared JSON by `quarry.ColumnType(column, core.SQLJSONB)`, or by the field's storage tag written out: `storage:"text"` for a column of text, `storage:"json"` or `storage:"jsonb"`. Unless the column is declared JSON, or a list's column is a native array, a filter, a sort or a facet that would read inside it is refused before any statement. The refusal says what the database cannot reach; the declaration that offers it is the server's, named here and by schema generation's errors ([what a refusal says](error-handling.md#what-a-refusal-says)):

- A struct, a map or a list of documents takes the NULL tests alone: `$eq` and `$ne` compare it as a JSON document, `$contains` and `$has_key` read its members, and `$some`, `$none` and `$every` its elements.
  - Its type's default operators are narrowed to the NULL tests, which the schema document lists alone, and a request naming another is E2072 when it parses.
  - A `filter_ops` naming another, a `paths` tag or an `elements` tag fails schema generation, and `Resource.WithPaths` (or `ResourceSchema.WithPaths`) below the column returns an error.
- The paths its type's members imply by their own tags (`quarry:"filter"`, `quarry:"sort"`, `facet`), and the element paths of a list of structs, are withheld: the schema document lists none, and a filter naming one is E2071, a sort E2079 and a facet E2071 when the request parses.
- A list of scalars keeps its operators and its facet, and the schema document lists them, since the [catalog check](../operations/catalog-check.md) may find its column a native array, which holds the elements (`lib/pq`'s `StringArray` over `text[]`).
  - Where it finds none, and always on SQLite, which has no arrays, unless the column is declared one (`core.SQLTextArray`), a condition on the elements (`$contains`, `$some`, `$none`, `$every`) is E2072 and the facet E2071 when the list is compiled, before any statement.
  - `quarry.ColumnType(column, core.SQLTextArray)` declares one for text.
  - SQL built for a dialect without the table's catalog (`quarryplan.List` before `Provider.Check`) refuses such a condition with `core.ErrCatalogUnchecked`.
- The NULL tests read the column whole, on every such column. A struct whose storage tag declares a scalar (`storage:"scalar:string"`) is that scalar, the text `Value` writes, and takes its operators.

[`Valuers_FiltersOnMembersOnlyAsJSON`](../../internal/corpus/valuers/valuer_filters.go) holds each refusal, the declared columns that take the same requests, and the schema document of both, on every provider; [`Valuers_StorageTagsDeclareJSON`](../../internal/corpus/valuers/valuer_storage.go) holds columns the storage tag declares JSON to the same.

## JSON paths

A document column's typed members are filterable as dotted fields — `{"attrs.color": "red"}`, `{"settings.window.from": {"$gt": "now-1h"}}` — once they are declared. Requests never add paths.

| Declaration | Where | Paths |
|---|---|---|
| Struct (object) column | members tagged `quarry:"filter"` / `quarry:"sort"`, with `facet`, `group` and `aggregate` beside `filter` (nested structs too, each step tagged) | `<column>.<member>`, by the members' JSON names; `filter_ops`, `facet`, `aggregate`, `indexed`, `label` and `enum` on a member apply to its path |
| Map, `any` or `json.RawMessage` column | `paths:"color:string:filter+sort+facet;size:int:filter+indexed;dims.w:float"` | each `member.path:type[:caps]`; caps `filter` (implied), `sort`, `facet` (terms), `group`, `aggregate` (every function of the type) and `indexed` |
| Per request (tenant custom fields) | `resource.WithPaths(filter.PathDecl{Path: "custom.tier", Type: core.FieldTypeString, Sort: true, Facet: &filter.FacetSchema{Type: filter.FacetTerms}})` — or, below a resource, `schema.WithPaths` / `sorts.WithPaths(schema, …)` | a copy-on-write view that parses, lists and updates like the resource, with the relations it declared; the shared resource is unchanged, and the view keeps its own copy of each declaration's `Ops`, `Facet` and `Enum` |

More on a request's view:

- A view has its resource's relations and is no relation's owner or target: a model relates definitions.
- `view.IsViewOf(resource)` reports whether a resource is another or a view of it, so code that keeps state for one resource can refuse any other, one over the same table included.
- The schema routes serve each request its view's document, with its own revision, when the resource is registered with `exchange.RegisterResourceViews` and the function that picks the view ([schema discovery](schema-discovery.md)).

### Path types and absent values

Members are identifiers of 1 to `filter.MaxPathMemberLen` (64) characters of `[A-Za-z0-9_-]`, at most `filter.MaxPathDepth` (8) deep, typed string, int, float, decimal, bool, timestamp or uuid, or an array of one of those (`tags:[]string`, or a struct member of slice type). Operators default to the type's column defaults plus the NULL tests.

A path's value is the member when it has the declared JSON kind:

| Type | Member | Compared as |
|---|---|---|
| string | a JSON string | text, code-point order |
| int, float | a number member: a JSON number of at most 1000 digits in plain notation (`core.MaxDecimalDigits`, the most a cursor or a request carries: `1e400` and `1e-999` are numbers, `1e-1000` is not) | exactly, by value: `numeric` on PostgreSQL, a decimal in memory (`filter.PathValue` reads the member as a `json.Number` of its canonical decimal text), so `0.10000000000000001` is not `0.1`; on SQLite the INTEGER or REAL `json_extract` reads, so members one float64 apart compare equal there and `1e400` is `Inf` |
| decimal | a number member, or a JSON string in plain notation (`"9.50"`, not `"1e3"`) of at most 1000 characters | exactly, by value: `numeric` on PostgreSQL; on SQLite the member's JSON literal as written (`doc -> '$.price'`) through `parse_decimal_key`; `core.CompareDecimals` in memory |
| bool | true or false | boolean |
| timestamp | a UTC RFC 3339 string (`Z`, up to nine fractional digits — what `encoding/json` writes for a UTC `time.Time`) | its canonical text (`corevalue.TimestampLayout`), so instants order correctly |
| uuid | a string that is a UUID once ASCII-lower-cased | lower-cased text |
| array of a type above | a JSON array | its elements of that type, each read as a member of the type is; elements of another kind are no elements, and an array with none is absent ([array elements](#array-elements)) |

Anything else is **absent**: a missing key, JSON null, another kind, a JSON number beyond the digit bound, a timestamp with another offset, a non-object on the way, a NULL column. Absent is SQL NULL on every backend, so the NULL rules above apply: `$ne` / `$nin` / `$not` never match it and `$null: true` does.

Every member is an object key: `tags.0` is the member named `0`, absent when `tags` is an array, and a member named `null` is one like any other.

### How each backend renders paths

| Backend | Rendering |
|---|---|
| PostgreSQL | `CASE WHEN jsonb_typeof(doc -> 'a' -> 'b') = '<kind>' THEN (doc -> 'a' ->> 'b')[::numeric \| ::boolean] END`, one object key per `->`, which is NULL on an array or a scalar. `json` and `text` storage read as jsonb. Containment where it is exact, below |
| SQLite | `CASE WHEN json_type(doc, '$."a"."b"') IN (…) THEN json_extract(doc, '$."a"."b"') END`; a number member's literal as written (`doc -> '$."a"."b"'`) also has at most 1000 characters and no exponent, or `parse_decimal` reads it ([`quarrysql`](../reference/sqlite-functions.md)) |
| Go (`filtermem.Evaluate`) | `filter.PathValue(doc, field)` — the reference rule the SQL renderings are tested against row by row, and how `filtermem.Evaluate` reads a path |

On PostgreSQL a number member's text (numeric output, plain notation) also has at most 1000 digits once its fraction's trailing zeros go.

On PostgreSQL a string, bool, int or float path of a `jsonb` column compares `$eq` by containment, `doc @> '{"a":{"b":v}}'`, and `$in` with at most `PostgresConfig.ContainmentMaxValues` members as `doc @> ANY($1::jsonb[])`, which a GIN index on the document serves (`jsonb_path_ops` suffices).

Containment compares numbers by value and keeps a member holding an array apart from its elements, as the typed expression does, but it is False where the typed comparison is Unknown:

- So it is used only where an even number of `$not` (usually none) enclose the condition within its statement or subquery. There a row is selected exactly when it is with every Unknown condition False.
- `$and` / `$or` are monotone, so the statement is monotone in the condition there, and `$some` / `$none` and relation predicates select their elements and rows.
- Under an odd number of `$not`, and for decimals (a decimal member may be a string), the typed expression stays.

An array path of strings, bools or numbers takes `$contains` by containment on the same terms, `doc @> '{"tags":["a","b"]}'`. It takes `$some` of an element `$eq` or `$in` (ContainmentMaxValues at most) at any polarity, as `(doc IS NOT NULL AND doc @> '{"tags":["a"]}')`: an element condition is never Unknown, and containment holds exactly when the array has an equal element.

`SQLResult.Where` is therefore a selection predicate for a WHERE, ON or FILTER clause, not a value to negate or project.

### Path facets, sorts and cursors

A facetable path counts like a column: terms over its values, ranges over its numbers (`facet:"range:0-5,5+"` on a struct member, `PathDecl.Facet` per request); an absent member is in no bucket. An array path counts terms only, each row once per distinct element.

A path sort key orders like a nullable column (an array path is no sort key): an absent member is NULL, greatest (`NULLS LAST` ascending, `NULLS FIRST` descending), text members by code point.

A cursor reads the member from the document's row column with the same value rule, so keyset pages walk forwards and backwards over paths:

- An int or float path's cursor carries the member's canonical decimal text, exactly as its JSON number holds it (an int path may hold a decimal member, and a member may lie beyond float64 precision), and a decimal path's its canonical text.
- A JSON number beyond the digit bound is absent, a NULL key in the cursor as in the SQL, so a page that ends on it resumes.
- PostgreSQL orders a number member as `numeric`, exactly, and seeks from the text through `DecimalOrder`, as a decimal path does, so members one float64 apart (`0.1` and `0.10000000000000001`) page apart without a row repeated or skipped.
- SQLite orders the member as the INTEGER or REAL `json_extract` reads it as, so such members tie and break on the next key, and seeks from the text cast `AS NUMERIC`, the same value.
- A cursor an earlier release minted, carrying the member as an int64 or float64, still resumes, from the value it carries. A float64 is the member rounded to a double (`0.10000000000000001` travels as `0.1`), so on PostgreSQL the resume can repeat or skip the rows whose members lie between the two, as that release did.

`filter.KeyValueOrder` is that rule for any key, compiled once per key: `Read` reads a row's value, `Value` the value a cursor carries, and `Compare` orders two, which a memory backend uses to order rows, exactly as PostgreSQL does.

### Indexing and column storage

Indexing a path:

- The rendered expression is immutable, so an expression index on `filtersql.FieldExpr(dialect, field)` serves it.
- A decimal path compares and sorts through `dialect.DecimalOrder(filtersql.DecimalMember(field.Path))`, which is `FieldExpr` on PostgreSQL and `parse_decimal_key(doc -> '$.price')` on SQLite, so index that; an index on a SQLite function needs the functions on every connection that writes the table.
- Declare the path `indexed` to lower its cost.

A document column's storage is its `storage` tag: `jsonb` (default), `json`, `text`, or `scalar:<type>` for a struct the database holds as a scalar, such as a decimal library type without the `core.Decimal` method set, which then filters and sorts as that scalar and has no paths.

Run `filtertest.RunPaths(t, schema, backend)` to prove a backend's paths. A merge patch into a typed document member reads back through its path on every backend; a merge into an object the stored document does not hold, such as a nil pointer struct's, writes it whole with the patch's defaults ([typed document behavior](typed-documents.md)).

## Array elements

`$some` holds when one element of an array meets its condition, `$none` when none does, and `$every` when none fails it: an element the condition is unknown on fails it, as one it is false on does, and an array with no element matches. None of them is ever Unknown: an array that is NULL, empty, or (in a document) not an array has no elements. `$every` takes no empty condition (E2086), which every element meets.

### Arrays of scalars

An array column (`[]string`, `[]int64`, …) or an array path (`paths:"tags:[]string"`, a struct member of slice type) takes a condition on one element: the element type's operators but the NULL tests, combined by `$and` / `$or` / `$not`, every comparison holding for the same element. `{}` holds for any element of the type.

```text
{"scores":{"$some":{"$gte":5,"$lt":10}}}                 a score in [5, 10)
{"tags":{"$some":{"$or":[{"$like":"a%"},{"$eq":"b"}]}}}  a tag starting with a, or b
{"tags":{"$none":{"$in":["spam","test"]}}}               no tag is spam or test
{"scores":{"$every":{"$lt":100}}}                        every score below 100, or no score
{"doc.tags":{"$some":{}}}                                the member holds a string
```

An array path's value is its elements of the declared type, each read as a member of that type is: `9.5` and `"10.50"` are both decimals, `7.0` an int, `"7"` no int. Elements of another kind are no elements, and a member with none is absent, so `$null` holds for it and `$contains` on it is Unknown.

An array column keeps SQL's rules: `$contains` is Unknown on a NULL column and False on an empty one, unless it lists nothing. A NULL element of an array column, which a PostgreSQL array holds whatever the Go type is, is no element: the SQL renderings skip it, and `filtermem.Evaluate` reads it as SQL does, so `$every` neither counts it nor fails on it.

<!-- output of Example_arraysOfScalars -->
```text
{"scores":{"$some":{"$gte":5,"$lt":10}}}
postgres WHERE EXISTS (SELECT 1 FROM unnest("orders"."scores") AS elem1__(v) WHERE elem1__.v IS NOT NULL AND (elem1__.v >= $1 AND elem1__.v < $2)) … [5 10]
sqlite   WHERE EXISTS (SELECT 1 FROM json_each(CASE WHEN json_type("orders"."scores") = 'array' THEN "orders"."scores" END) AS elem1__ WHERE (CASE WHEN elem1__.type IN ('integer', 'real') THEN elem1__.value END) IS NOT NULL AND … [5 10]
{"doc.tags":{"$some":{"$like":"a%"}}}
postgres WHERE EXISTS (SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof("orders"."doc" -> 'tags') = 'array' THEN "orders"."doc" -> 'tags' END) AS elem1__(v) WHERE (CASE WHEN jsonb_typeof(elem1__.v) = 'string' THEN (elem1__.v #>> '{}') END) IS NOT NULL AND … [a%]
sqlite   WHERE EXISTS (SELECT 1 FROM json_each(CASE WHEN json_type("orders"."doc", '$."tags"') = 'array' THEN "orders"."doc" END, '$."tags"') AS elem1__ WHERE (CASE WHEN elem1__.type = 'text' THEN elem1__.value END) IS NOT NULL AND … [a*]
```

How each backend reads the elements:

- PostgreSQL unnests an array column and reads a path's elements with `jsonb_array_elements`; a `jsonb` array path of strings, bools or numbers keeps containment where the condition is two-valued ([JSON paths](#json-paths)).
- SQLite reads both through `json_each` over the JSON text, each element by its JSON type, a decimal element's literal as written. An array path's number elements are number members, and an array column's are its numbers, as `filtermem.ColumnValue` reads them.
- A memory backend evaluates the Go slice or the decoded JSON array with `filtermem.Evaluate`, each path element as `filter.PathValue` reads it.

`$contains` binds its list as one [set](../reference/filter-grammar.md#sets) parameter and counts: `((SELECT count(DISTINCT <typed element>) FROM <elements> WHERE <typed element> IN (<set>)) = (SELECT count(DISTINCT v) FROM (<set>) AS elem1__set))`, the two uses of `<set>` reading the one parameter.

- The distinct elements equal to a listed value number as many as the distinct listed values exactly when each has an equal element, so repeats in either are irrelevant.
- The statement's size and parameter count are independent of the list's: one EXISTS per value would pass SQLite's expression depth (1,000) and PostgreSQL's parameter limit.
- The set is hashed (PostgreSQL) or indexed (SQLite) once per statement; each row reads its own elements.
- On PostgreSQL an array column keeps `col @> $1`, and a `jsonb` array path of strings, bools or numbers keeps containment where the condition is two-valued ([JSON paths](#json-paths)).

An array path is no sort key, and its facets are terms only; schema generation refuses either.

### Arrays of objects

A JSON array of objects filters by its elements: every predicate inside one `$some` holds for one element, `$none` holds when no element satisfies them, and `$every` when no element fails them. An element without a member the condition compares, an object lacking it or an element that is no object, is one the condition is unknown on, so it fails `$every` and is no element `$none` of the condition's `$not` counts.

Element paths are declared like paths — the members tagged `quarry:"filter"` of a slice-of-struct document's element type, or an `elements:"by:string;priority:int"` tag on any JSON array — and named by their member path inside the element (`dims.w`).

<!-- output of Example_arraysOfObjects -->
```text
{"items":{"$some":{"sku":"a","qty":{"$gt":2}}}}
postgres WHERE EXISTS (SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof("orders"."items") = 'array' THEN "orders"."items" END) AS elem1__(v) WHERE ((CASE WHEN (jsonb_typeof(elem1__.v -> 'qty') = 'number' AND … <= 1000) THEN (elem1__.v ->> 'qty')::numeric END) > $1 AND elem1__.v @> $2::jsonb)) … [2 {"sku":"a"}]
sqlite   WHERE EXISTS (SELECT 1 FROM json_each(CASE WHEN json_type("orders"."items") = 'array' THEN "orders"."items" END) AS elem1__ WHERE ((CASE WHEN (json_type((CASE WHEN elem1__.type = 'object' THEN elem1__.value END), '$."qty"') IN ('integer', 'real') AND … IS NOT NULL)) THEN json_extract(…) END) > ?1 AND (CASE WHEN json_type(…, '$."sku"') = 'text' THEN json_extract(…) END) = ?2)) … [2 a]
```

PostgreSQL tests the element's `sku` by containment and reads `qty` as a number only where it is one; SQLite reads each member by its JSON type.

An element that is not an object has no members, so a mixed array (`["a", {"sku":"a"}]`) is tested on its objects, and a string element is a JSON string even when its text is an object's JSON. A `$some` / `$none` with no condition (`{}`) has no child and holds for any element; `$every` takes none (E2086).

In memory:

- `filtermem.Evaluate` tests the condition on each element of the document as a `filtermem.ElementRow`, which reads element paths on the decoded element, or on a `filtermem.Document`'s element in place.
- `filtermem.ElementRow` takes decoded JSON or a `filtermem.Document`, and refuses an element of any other type, as `filtermem.Evaluate` refuses an array a `filtermem.Row` holds as anything but `[]any`, or a document held as anything but decoded JSON.
- `filter.PathValue` reads a column's document, decoding a string as JSON text, so it refuses an element path.

An element predicate, on either kind of array, costs 10 (1 when the array is tagged `indexed`) plus its condition. `filtertest.RunArrays(t, schema, backend)` proves a backend's scalar arrays.
