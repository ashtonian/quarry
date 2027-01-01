# Filter grammar and operators

The filter grammar: a filter's JSON and flat-parameter forms, every operator and the field types that take it, how values normalize, and where the databases differ.

## Choose an entry point

Use `Table.ParseFilter` for a JSON filter or `ParseRequestFilter` for an HTTP request containing JSON and flat field parameters. Both return a parsed filter; pass its AST to `filtersql.ListFilterAST` to build a list without reparsing it. Use `filtersql.NewSQLBuilder` when you only need a WHERE clause.

## Filter grammar

JSON filters (`{"status":"active","price":{"$gte":10}}`) and flat query parameters (`status=active&price_gte=10`, via `filter.QueryParamParser`) compile to the same operator map and the same validation. Predicates follow SQL three-valued logic: a predicate on a NULL field is generally UNKNOWN, so ordinary `ne`, `nin`, and `$not` comparisons do not match NULL rows. Empty membership lists and explicit null tests have their own semantics below. Backend-specific differences are documented rather than hidden.

| Operator | JSON | Query parameter | Meaning |
|----------|------|-----------------|---------|
| `eq` / `ne` | `{"f": v}`, `{"f": {"$ne": v}}` | `f=v`, `f_ne=v` | Equality; on JSON fields a document comparison (key order and `1` vs `1.0` irrelevant) |
| `gt` `gte` `lt` `lte` | `{"$gt": 10}` | `f_gt=10` | Ordering; strings by code point (`COLLATE pg_c_utf8` on PostgreSQL, `BINARY` on SQLite), as keyset sorts are |
| `in` / `nin` | `{"$in": ["a","b"]}` | `f_in=a,b` | Membership; `[]` matches nothing / everything; the set binds as one parameter ([sets](#sets)) |
| `like` / `ilike` | `{"$like": "a%"}` | `f_like=a%25` | `%` any run, `_` one character, `\` escapes; `ilike` compares characters lower-cased (ASCII letters only on a PostgreSQL column declared `COLLATE "C"`) |
| `contains` | `{"$contains": x}` | `f_contains=x` | String: literal substring. JSON: jsonb `@>`. Array: holds every element |
| `some` / `none` | `{"$some": {"$gte": 5, "$lt": 10}}` | — | Array: one element meets the condition / none does ([array elements](../guides/json-documents.md#array-elements)). Relation: a related row matches / none does ([relations](../guides/relations.md)) |
| `null` / `not_null` / `exists` | `{"$null": true}`, `{"$not_null": true}` | `f_null=true`, `f_not_null=true` | IS NULL / IS NOT NULL; one capability — declaring any allows all three |
| `near` / `within` / `intersects` | `{"$near": {"lat": 1, "lon": 2, "distance": "5km"}}` | — | Geo, WGS 84: PostGIS, SQLite through `quarrysql`'s functions, and `filtermem.Evaluate` decide them alike on a JSONB point; native `geography` / `geometry` storage needs PostGIS |
| `$and` / `$or` / `$not` | `{"$or": [{…}, {…}]}` | — | Boolean composition |

A field's object value is an operator object when one of its keys is an operator or every key starts with `$`; any other object is a JSON document compared for equality. A misspelt operator (`{"meta":{"$contain":{…}}}`) is therefore E2072, never a document no row equals, and a document whose keys all start with `$` is written as the operand of `$eq` (`{"meta":{"$eq":{"$ref":"x"}}}`).

### Which fields a filter names

Both forms name the same fields (`ResourceSchema.RequestField`, enumerated by `RequestFields`, which the schema document lists):

- The request fields (`quarry:"filter"`).
- The resource's key, with the operators its type takes of `eq`, `gt`, `gte`, `lt`, `lte` and `in` (the *As the key* column [below](#type-capabilities), `filter.KeyOperators`). A boolean, network or [database enum](value-types.md#database-enums) key takes `eq` and `in` alone, as a field of its type takes no range.

The tenant and soft-delete columns are system fields only a [server policy](../guides/policies.md#policy-fields) names, the tenant column of a key with other columns included (one that is the whole key is a request field, as any key is). A request reaches deleted rows through `include_deleted` alone, and a filter on either column is E2071 in both forms.

Flat parameters ANDed together build one operator map per field, so two that set the same operator are E2072 naming both: `status=a&status=b` coalesces to `$in`, and `status_in=c` beside it would otherwise replace it. `status=a&status_in=c` keeps both predicates.

A flat parameter's text is read as the field's type, or for `f_contains` on an array as its elements' type: `scores_contains=5` is `{"scores":{"$contains":5}}`. The text is the value exactly as sent, whether it is alone, repeated (`name=a&name=b`) or a member of an `_in` or `_nin` list, and a space around it is part of it, as in a JSON string. So `name_in=a,%20b` looks for `a` and for `b` after a space, and `count_in=1,%202` is E2073: ` 2` is no number. A comma always separates two members of a list; a value that holds one goes in a repeated parameter or the JSON form.

Flat parameters are held to the limits of the JSON form they stand for: the names and values of a request's field filters to `MaxInputSize` together (E2063), and an `_in` or `_nin` list, or a repeated parameter, to `MaxArraySize` (E2088) ([parser limits](parser-options.md#parser-limits)).

### Operand normalization

Values normalize before any SQL is built:

- Integers exactly (range-checked against the Go kind, floats beyond ±2^53 rejected).
- Decimals to their canonical exact text ([decimals](value-types.md#decimals)).
- UUIDs to canonical form.
- Timestamps to RFC 3339 UTC with relative tokens (`now-7d`) resolved against the parser clock.
- JSON documents to a canonical form (their numbers within int64, or decimals a float64 holds exactly — E2073 otherwise, since SQLite would round them).

See the sections below and [relations](../guides/relations.md).

## Type capabilities

`filter_ops` (and `core.GeneratorOptions.DefaultFilterOps`) may name only the operators the field takes, `filter.FieldOperators(field)`: its type's (`OperatorsFor(type, relation)`), a [database enum](value-types.md#database-enums)'s equality, sets and NULL tests alone, and the NULL tests alone for a document of a [type that writes itself](../guides/json-documents.md#types-that-write-themselves) in a column not declared JSON. Anything else fails schema generation:

<!-- BEGIN rendered operators: edit the code, then go test -tags=unit -run TestDocTables ./internal/apitest/wire -update -->

| Type | Operators | Default when `filter_ops` is omitted | As the key |
|---|---|---|---|
| string | eq ne gt gte lt lte in nin like ilike contains null not_null exists | eq ne contains like ilike in nin | eq gt lt gte lte in |
| int | eq ne gt gte lt lte in nin null not_null exists | eq ne gt gte lt lte in nin | eq gt lt gte lte in |
| float | eq ne gt gte lt lte in nin null not_null exists | eq ne gt gte lt lte in nin | eq gt lt gte lte in |
| decimal | eq ne gt gte lt lte in nin null not_null exists | eq ne gt gte lt lte in nin | eq gt lt gte lte in |
| bool | eq ne in nin null not_null exists | eq ne | eq in |
| timestamp | eq ne gt gte lt lte in nin null not_null exists | eq ne gt gte lt lte | eq gt lt gte lte in |
| date | eq ne gt gte lt lte in nin null not_null exists | eq ne gt gte lt lte | eq gt lt gte lte in |
| time | eq ne gt gte lt lte in nin null not_null exists | eq ne gt gte lt lte | eq gt lt gte lte in |
| interval | eq ne in nin null not_null exists | eq ne in nin | eq in |
| inet | eq ne in nin null not_null exists | eq ne in nin | eq in |
| cidr | eq ne in nin null not_null exists | eq ne in nin | eq in |
| macaddr | eq ne in nin null not_null exists | eq ne in nin | eq in |
| uuid | eq ne gt gte lt lte in nin null not_null exists | eq ne in nin | eq gt lt gte lte in |
| bytes | null not_null exists | none | not a key |
| json | eq ne contains has_key null not_null exists | eq ne contains has_key exists null | not a key |
| array | contains some none every null not_null exists | contains some none every null | not a key |
| object | eq ne contains has_key null not_null exists | none | not a key |
| any | null not_null exists | none | not a key |
| geo | near within intersects null not_null exists | near within | not a key |
| string, `storage:"enum"` | eq ne in nin null not_null exists | eq ne in nin | eq in |
| relation | the target ID type's operators, without contains | eq ne in nin null not_null | not a key |

<!-- END rendered operators -->

### Semantics and backend differences

The operator contract is shared where supported, and the [capability matrix](capabilities.md#filters-by-type) links the corpus cases that run each type's filters on each provider. Backend differences and relation limits are explicit below:

- A predicate on a NULL field is NULL, so `ne`, `nin` and `$not` never match NULL rows.
  - `$every` counts a related row or element its filter is NULL on as failing it, where `{"$none":{"$not":…}}` would not count it ([relations](../guides/related-rows.md)).
  - `$in: []` matches nothing, `$nin: []` everything.
  - A NULL operand or set member (programmatic ASTs only; the parser refuses one), whether `nil`, a nil pointer or a `driver.Valuer` whose value is NULL such as `sql.NullString{}`, is read as the statement binds it (`corevalue.StoredValue`). A comparison with it is Unknown, as `x <> NULL` is, and as a set member it makes a miss Unknown, as `x IN (…, NULL)` does, on PostgreSQL, SQLite and in `filtermem.Evaluate` alike.
- Strings compare case-sensitively and order by code point.
  - LIKE patterns: `%` any run, `_` one character, `\` escapes; a trailing `\` is rejected.
  - `$like` is case-sensitive (SQLite: GLOB).
  - `$ilike` compares each character lower-cased, PostgreSQL's ILIKE under `pg_c_utf8`: `İ` matches `i`, while `ſ` is no `s`, `ς` no `σ` and `µ` (micro sign) no `μ`, which Unicode case folding would equate.
  - CockroachDB matches the same: its own ILIKE folds case as Unicode does, so quarry lower-cases both sides as PostgreSQL does instead.
  - SQLite matches the same through `quarry_fold`: its own LIKE lower-cases ASCII letters alone, so quarry compares `quarry_fold(<field>) LIKE ?` with the pattern lower-cased in Go by the same mapping (`corevalue.FoldText`).
  - PostgreSQL columns declared `COLLATE "C"` lower-case ASCII letters only.
  - `$contains` is a literal substring.
  - `MatchLike` is the reference matcher.
- A `$like` or `$ilike` pattern and a `$contains` substring are at most `MaxPatternLength` characters (default 1,024; an escape's `\` counts), E2073 naming the field beyond, from a JSON filter, flat parameters or a list body alike, so every provider and `filtermem.Evaluate` take the same patterns.
  - SQLite matches no LIKE or GLOB pattern longer than 50,000 bytes.
  - Its GLOB writes `*`, `?` and `[` in 3 bytes each and lower-casing lengthens some letters (`Ⱥ`, 2 bytes, to `ⱥ`, 3), so an unbounded pattern of 17,000 characters fails there and nowhere else ([parser options](parser-options.md)).
- A request string holding U+0000 or invalid UTF-8 (a value, pattern, set member, document key or member, search term) is E2073, and a cursor key holding one E2082. The text in a typed Go value of a server's own filter is held to the same rule.
  - PostgreSQL refuses both in text and jsonb, and SQLite stores them as sent and ends a pattern at U+0000 (`corevalue.CheckText`).
  - The query string carries either as written; a JSON body's decoder refuses invalid UTF-8 itself and reads `\u0000` as the character.
  - An update's target key (`ByID`, `ByIDs`, `ByKey`, a batch row's) holding either is `ErrKeyInvalid`, the server's error; `ParseKey`'s texts holding either are `ErrNoSuchKey`, since they name no row.
  - Stored values are read as they are.
- JSON documents:
  - `$eq` / `$ne` compare by value (key order and `1` vs `1.0` irrelevant, array order significant); `$contains` is jsonb `@>`.
  - `$has_key` is jsonb `?`: the document has the key at the top level (whatever its value, null included), a top-level array has it as a string element, or the document is that string.
  - `corevalue.JSONEqual` and `filtermem.JSONContains` / `JSONHasKey` are the reference semantics; SQLite compiles the needle into `json_each` predicates.
  - A plain object on a JSON field is equality, not an operator object.
  - A document declared `storage:"json"` or `"text"` is read as jsonb on PostgreSQL and CockroachDB, whose `JSON` is `JSONB`.
- Intervals compare by value on every provider, as PostgreSQL's own `=` does: a month is 30 days and a day 24 hours.
  - So `{"retention":"P30D"}` matches a row storing `1 mon`, `30 days` or `720:00:00`, `$ne`, `$in` and `$nin` agree with it, and so do an interval array's `$contains`, `$some` and `$none`.
  - The row reads back the fields it stores (`P1M` as `P1M`).
  - CockroachDB compares the value as an exact `DECIMAL`, since its own `=` disagrees on mixed signs, and SQLite through `parse_interval_key`; each is served by an index on that expression ([interval equality](value-types.md#interval-equality)).
- Arrays: `$contains` holds every listed element (order and multiplicity ignored; a lone value is a one-element list). `$some` / `$none` / `$every` test the elements one at a time ([array elements](../guides/json-documents.md#array-elements)).
- Geo (WGS 84):
  - `$near` is the geodesic distance on the WGS 84 ellipsoid, as PostGIS's `ST_DWithin` measures geography (Karney's algorithm, to nanometres); a stored latitude beyond a pole reads as geography coerces it (100 is 80).
  - `$within` and `$intersects` test a box or a polygon (one ring) planar in longitude and latitude, as `ST_CoveredBy` and `ST_Intersects` test geometry in SRID 4326: the boundary is included, so for a point the two agree.
  - Boxes must not cross the antimeridian.
  - A JSONB point's `lat` and `lon` members are numbers, or strings holding numbers, as `(doc->>'lat')::float8` reads them (hexadecimal, `NaN` and `Infinity` included; a point holding NaN or an infinity matches nothing), and a duplicated member reads its last value.
  - A point that is not an object, or lacks a member or holds a null one, is NULL.
  - SQLite decides every geo operator through `quarrysql`'s functions ([quarrysql](sqlite-functions.md)); it and `filtermem.Evaluate` refuse native `geography` / `geometry` storage (E2115).
  - A member holding anything else (a boolean, text float8 rejects, a number beyond its range) is no coordinate: the point is NULL, the filter is unknown for that row, and `$not` does not select it. Every provider and `filtermem.Evaluate` read it so ([geo indexes](../operations/indexes.md#geo-indexes)).
- Relations compile to correlated `EXISTS` / `NOT EXISTS`: `$eq x` — some related row is x; `$ne x` — none is; `$null: true` — no related rows.

### Canonical values and relative times

Values normalize at parse (the AST carries canonical values):

- Exact `int64` / `uint64`.
- Finite `float64`.
- Canonical decimal text.
- Canonical UUID strings.
- RFC 3339 UTC timestamps with relative tokens (`now-7d`, `now+1h`) resolved.
- Canonical JSON documents bounded by `MaxDepth` / `MaxArraySize`.

Every relative token of one request resolves against one reading of the parser clock (a resource's `quarry.WithClock`, or `ParserConfig.Clock` for a parser used on its own). That covers its JSON filter, its flat parameters, the policy `quarryplan.List` applies and each related table's policy, however often a relation names it, so `{"$gte":"now","$lte":"now"}` can hold and `now-1h … now` is an hour.

- A list request keeps the instant it was parsed at, and its includes resolve at it too.
- An update plan (`quarryplan.Update`, `quarryplan.UpdateBatch`) reads the clock once when it is built. Its `Owner`, `Current` and relation statements resolve the scope's policies at that instant, so `Current` locks the rows `Owner` compares and a membership change names the related rows the policy admitted.
- A parse or builder handed no instant reads its clock once.

A field tagged `json:",string"` — a filter field, the primary key, or a relation's target key under its shorthands — takes its comparison and set operands as JSON strings holding the value (`{"id":"9007199254740993"}`), as it reads in responses; a bare JSON number is E2073 ([quoted values](struct-tags.md#quoted-values)).

`filtertest` holds the conformance fixture — an entity with a field of every type, its rows and the expected rows per filter; a backend passes with `filtertest.Run(t, backend)`: every case must return exactly its rows, and any error fails it.

### Sets

A `$in` / `$nin` set, an array's `$contains` list ([array elements](../guides/json-documents.md#array-elements)) and a lookup's `WhereIn` list ([policy constraints](../guides/policies.md#policy-constraints)) bind as one array parameter, so a statement's parameter count is independent of the set's size (PostgreSQL caps a statement at 65,535 parameters). `MaxArraySize` alone bounds a set, and a set costs one condition whatever its size: raise `MaxArraySize` and `MaxInputSize` for an endpoint that filters by large sets.

| Backend | Column | [Path](../guides/json-documents.md#json-paths) |
|---|---|---|
| PostgreSQL | `col = ANY($1)` / `col <> ALL($1)`: each member binds as `$eq` binds it, and the parameter takes the column's array type; intervals `= ANY($1::text[]::interval[])` | `expr IN (SELECT unnest($1::text[]) AS v)` / `NOT IN`, the members' canonical text unnested to the type the path renders (`unnest($1::text[])::numeric`, `::boolean`) |
| SQLite | `col IN (SELECT +value AS v FROM json_each(?1))` / `NOT IN`; each member is read as an expression of no affinity (`+value`), as a bound parameter is | the same |

More on a column's set:

- On PostgreSQL each member binds as its canonical text but a float as the shortest text of the float64 it is (a `float32` member's widened value, so `{"$in":[0.1]}` finds what `{"$eq":0.1}` does in a `double precision` column).
- The PostgreSQL parameter takes the column's array type, so the column's own equality applies whatever type holds the field (a date a text column holds, a timestamp at the microsecond PostgreSQL rounds its text to, as `$eq` reads it) and its index serves the set.
- So on SQLite the column's affinity applies to a member as to `$eq`'s parameter and a set selects what `$eq` selects for each member, an integer a TEXT column holds included.
- On SQLite floats encode as REAL (`1.0`, never `1`), decimals compare by key, `parse_decimal_key(col) IN (SELECT parse_decimal_key(value) FROM json_each(?1))` ([decimals](value-types.md#decimals)), and intervals by theirs, `parse_interval_key` ([interval equality](value-types.md#interval-equality)).

A path's set joins its members as a relation, which PostgreSQL hashes in every plan. A column's `= ANY` is served by an index on the column. Without one, under a generic plan (pgx caches prepared statements, and PostgreSQL may plan one generically after five executions) it probes the array member by member for each row it scans, so index a column that large sets filter.

No provider stores an integer above int64 ([integer storage](providers.md#integer-storage)): a `uint64` member above it is E2073 on every provider, before any statement runs.
