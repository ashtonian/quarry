# Parser and generator options

The limits and switches of the request parsers (`core.ParserConfig`) and of schema generation, with their defaults, and the options that narrow them for one request.

## Parser limits

`Option`s build a `*ParserConfig` (start from `DefaultConfig()`); `quarry.New` accepts them through `quarry.ParserOptions`.

The limits hold what a client sends. A list the server builds for itself, through `ParseServerList` or a typed query, is held to `MaxDepth` and `MaxPatternLength` alone of the filter's ([the server's own lists](../guides/lists.md#the-servers-own-lists)), so none of them is raised for the server's reads.

The limits follow one rule, which filters and patches read alike through `(*ParserConfig).Effective`:

- Zero selects the default for `MaxDepth`, `MaxCost`, `MaxConditions`, `MaxArraySize`, `MaxDocumentDepth` and `MaxPatternLength`, so a hand-built `&core.ParserConfig{MaxDepth: 10}` keeps the other defaults and no value forbids nesting altogether (the smallest depth is 1).
- Zero or less is unlimited for `MaxInputSize` and `MaxPatchCopyBytes`.
- Zero derives `MaxListBodySize`.

`(*ParserConfig).Validate`, which `New` calls, refuses these, naming the option (`quarry: devices: parser options: WithMaxDepth(-1): a limit is never negative`):

- A negative `MaxDepth`, `MaxCost`, `MaxConditions`, `MaxArraySize`, `MaxDocumentDepth`, `MaxPatternLength` or `MaxListBodySize`.
- A `MaxDocumentDepth` above 1,000, the deepest document SQLite's JSON functions read.
- A `MaxPatternLength` above 12,500, the longest pattern SQLite matches.

A parser built directly (`filter.NewFilterParser`, `patch.NewParser`) with a negative limit refuses every request it bounds.

<!-- BEGIN rendered parser-options: edit the code, then go test -tags=unit -run TestDocTables ./internal/apitest/wire -update -->

| Option | Type | Default | Description |
|---|---|---|---|
| `WithMaxDepth(n)` | int | `5` | Filter boolean nesting, JSON filter document nesting, patch JSON Pointer segments and merge patch nesting, one bound for both. `0` is the default; negative is refused; the smallest depth is `1` |
| `WithMaxCost(n)` | int | `50` | `0` is the default; negative is refused. Estimated filter cost: about 1 per indexed condition, 10 per unindexed one, more for documents, relations, unanchored patterns and `$or`; a `$in` / `$nin` set costs one condition whatever its size |
| `WithMaxInputSize(n)` | int | `65536` | Filter / patch body bytes; `0` or less is unlimited, for filters and patches alike. A filter is bounded by it in a query string and in a POST list body alike, and flat filter parameters by the bytes of their names and values together, a repeated one counted each time (E2063). A request body is bounded however the parsers are: unlimited, a patch body read from a request is held to 1 MiB (`(*ParserConfig).PatchBodyLimit`), as a list body is (`ListBodyLimit`) |
| `WithMaxListBodySize(n)` | int | `0`: derived, `MaxInputSize` + `16384` (`81920` at the default input size), or `1048576` when `MaxInputSize` is unlimited | Bytes of a QUERY or POST list body ([`Table.ParseListBody`](http-requests.md#the-same-request-as-a-post-body)); a body over it is E2136, read no further. `0` derives it; negative is refused. A list body is always bounded, since nothing in front of a handler bounds a body as header limits bound a URL. The derived headroom holds the members beside the filter: a cursor (at most 4096 bytes), sort, search, name lists and the JSON around them. Set it explicitly to at least `MaxInputSize` plus that room, or a filter a GET carries is refused in a body. `(*ParserConfig).ListBodyLimit` returns the effective bound |
| `WithMaxConditions(n)` | int | `20` | Filter leaf conditions. `0` is the default; negative is refused |
| `WithMaxArraySize(n)` | int | `100` | `$in` / `$nin` members, array `$contains` elements, values in a JSON filter document. `0` is the default; negative is refused. A set or an array `$contains` list binds as one parameter whatever its size, so this alone bounds it; raise it with `WithMaxInputSize` for endpoints filtering by large sets |
| `WithMaxDocumentDepth(n)` | int | `64` | How deeply, arrays and objects alike, the document a written value leaves at its field may nest: a create or replace body's member, a merge patch member, a JSON Patch `add`, `replace`, `test` or `array_append` value, and what a `move` or `copy` places, counted from the field (a value at `/attrs/a/b` starts two levels down, an appended element one); deeper is E2074 naming the path. `0` is the default; negative or above `1000` is refused: SQLite's JSON functions read no document nested more than 1,000 levels, and a stored one would fail every statement reading the column through them. PostgreSQL's and CockroachDB's jsonb set no fixed depth |
| `WithMaxPatternLength(n)` | int | `1024` | Characters in a `$like` or `$ilike` pattern (an escape's backslash counts), a string's `$contains` substring (E2073 naming the field) and a search term (E2073 naming the search parameter), from a JSON filter, flat parameters or a list body alike. `0` is the default; negative or above `12500` is refused: SQLite matches no LIKE or GLOB pattern longer than 50,000 bytes, and renders a character in at most 4 (a GLOB escape writes `*`, `?` and `[` in 3, lower-casing lengthens `Ⱥ` from 2 to 3). PostgreSQL and CockroachDB set no pattern length; the bound also keeps their per-row `ILIKE` folding of a search term short. A policy's own operands are the server's and are not bounded |
| `WithMaxPatchCopyBytes(n)` | int64 | `1048576` | Bytes a patch's `copy` operations may add during typed apply; `0` or less is unlimited |
| `WithJSONDecoder(d)` | `JSONDecoder` | `StdlibJSON`, which nil selects too | The JSON implementation that decodes request documents: filters, patches, and list, create and replace bodies. They are JSON text whatever the request's encoding (a binding carries another to it, [`quarryhttp.WithCodec`](http-encodings.md)). `Define` refuses one [`CheckJSONDecoder`](value-model.md#another-json-library) does. What quarry writes and reads back itself does not go through it: typed patch application, a row's state, a stored JSON column and a cursor |
| `WithGeneratorOptions(o...)` | `...GeneratorOption` | none | Schema generation options a `Resource` generates its schemas with; each use adds to the earlier ones, a later option overriding one it conflicts with |

<!-- END rendered parser-options -->

## Generator options

`GeneratorOption`s configure a `SchemaGenerator` (`NewSchemaGenerator` or `WithGeneratorOptions`):

| Option | Type | Default | Description |
|--------|------|---------|-------------|
| `WithSQLTableName(name)` | string | `PluralSnake(type name)` | Table name for the type. A resource's table is the one `quarry.New` or `Define` is given, so its `ParserOptions` may not carry this option: they are refused |
| `WithTableConvention(fn)` | `TableConvention` | `PluralSnake` | Table naming. `PluralSnake` and `PluralCamel` pluralize by the regular English rules (`Analysis` → `analyses`, `Quiz` → `quizzes`, `userIDs` → `user_ids`); name the table of an irregular noun (`Person`, `Leaf`, `Child`) with `WithSQLTableName` |
| `WithColumnConvention(fn)` | `NamingConvention` | `SnakeCase` | Column naming when a field has no column tag |
| `WithColumnMapper(m)` | `SQLColumnMapper` | none | Maps a field's column to the SQL expression that reads it. `MapColumn(table, column, type)` gets the column the `db` tag or the column convention names (the one patch writes), the same in every view of the field |
| `WithColumnTypes(types)` | `map[string]SQLType` | none | Copied physical column declarations; authoritative JSON/native-array profile for filter, patch, sort and search schemas. A resource declares its own with [`quarry.ColumnType`](options.md), so its `ParserOptions` may not carry this option: they are refused |
| `WithFieldNameTag(tag)` | string | `"json"` | Tag holding external field names |
| `WithColumnTag(tag)` | string | `"db"` | Tag holding column names |
| `WithSortMaxFields(n)` | int | `3` | Sort fields a request may name |
| `WithSearchParam(p)` | string | `"search"` | Query parameter a search schema advertises (`search.param` in the schema document), which a resource's `ParseList` reads beside `search`; the list body member stays `search`. `New` refuses a `p` that is another list parameter, an `AcceptParams` name or a flat filter on a field ([search parameter](http-requests.md#search-parameter)) |
| `WithFields(row, fields...)` | `*T`, `...FieldDeclaration` | none | Fields of `T` [declared in code](../guides/declare-a-resource.md#declaring-fields-in-code); calls accumulate, and `quarry.Fields` sets it for a resource |
| `WithForeignTagKeys(keys...)` | `...string` | none | Tag keys another library reads, left alone though one is a character from a key quarry reads; calls accumulate |
| `GeneratorOptions.DefaultFilterOps` | `map[FieldType][]string` | filter package defaults | Default operators per type; each must apply to the type (`filter.OperatorsFor`) |
| `GeneratorOptions.DefaultPatchOps` | `map[FieldType][]string` | patch package defaults | Default patch operations per type |

`WithColumnMapper(m)`: the mapper's SQL is trusted and emitted as written, so it quotes any name a statement must quote (a reserved word, a mixed-case column).

## Patch schema limits

A patch schema carries the two limits a patch is held to beside the parser's. Set them on a resource's schemas in `quarry.CustomizeSchemas` (`s.Patch`, `s.ServerPatch`), or on a schema built with `patch.NewPatchSchema` before it serves requests:

| Field | Type | Default | Description |
|--------|------|---------|-------------|
| `PatchSchema.MaxOperations` | int | `patch.DefaultMaxOperations` (`50`) | Operations in one patch, a merge patch's members and merged objects counted (E2066); `0` is unlimited. A create or a replace body is not counted |
| `PatchSchema.MaxRelationValues` | int | `patch.DefaultMaxRelationValues` (`1000`) | Keys one operation on a relation path names, repeats counted once (E2119, `Details` `count` and `limit`); `0` is unlimited. Served in the schema document as `max_relation_values` |

## Identifiers and quoting

Table names and columns must be SQL identifiers (`[A-Za-z_][A-Za-z0-9_]*`); `TableName`, `ColumnName` and `MappedExpr` return an error otherwise, so a bad tag fails at schema generation. `MappedExpr` leaves the column unchecked when a `ColumnMapper` renders it. A resource's column must not begin with `quarry__`, in any case, which `New` refuses ([reserved column names](providers.md#reserved-column-names)). A table may take any name, one a statement gives its own rows among them ([table names](providers.md#table-names)).

Every statement quotes the tables and columns it names (`"user"."order"`) and qualifies each column it reads by its table, so a reserved word (`user`, `order`, `group`) or a mixed-case column reads as a name. An `UPDATE`'s targets, and the stored values its `SET` and change predicate read, are its one table's columns.

- A quoted name is case-sensitive: on PostgreSQL the `db` tag and the table name must be spelt as the catalog holds them — lower case for a column created unquoted, as written for one created quoted (`createdAt`).
- SQLite compares names without regard to case.
- Qualifying matters on SQLite, which reads an unqualified quoted name that matches no column as a string literal: a misspelt column is an error at execution, never a constant.

## The field-name tag

`WithFieldNameTag` changes schema field names, and typed patch application reads and writes each top-level field under that name. The option does not teach `encoding/json` a different struct-tag convention: a row is still encoded under its `json` names, and so are the members of a struct inside a JSON column.

## Request-specific options

Parser limits, the JSON decoder, the clock and schema-generation options are `core.Option` / `core.GeneratorOption` values, listed above; `New` passes its resolved parser config to every sub-parser. The root package adds the options of a patch or create body's parse:

| Option | Type | Default | Description |
|--------|------|---------|-------------|
| `quarry.WithPatchConstraints(pc)` | `quarry.PatchOption` | none | Holds the operations to `patch.PatchPolicyConstraints` inside `ParsePatch`, `ParseMergePatch`, `MergePatchMap`, `ValidateOperations`, `ApplyPatch`, the create parsers and the replace parsers, [a replace's resets included](../guides/policies.md#a-replace-under-a-policy) ([policy](../guides/policies.md#patch-policies)) |
| `quarry.WithPatchValidators(validators...)` | `quarry.PatchOption` | none | The request's `patch.PatchValidator`s, after the policy's: checks that close over who is asking. Repeated, they add up in order |
| `quarry.WithPatchFindings()` | `quarry.PatchOption` | off: a broken constraint refuses the body | Keeps the declared constraints a patch breaks, and the document members it could leave as their type never writes them, on it (`ParsedPatch.Findings`) for the update's `quarry.Judge` to decide; without one the write is `ErrUnjudged`. A create's and a replace's body are refused as ever ([findings](../guides/patch-validation.md#keeping-broken-constraints)) |

Builder options (`filtersql.List*`, `filtersql.With*`, `patch.With*`) are in [the list query builder](list-query.md#list-query-options) and [patches](../guides/patches.md#configuration).

## Per-call filter cost

`Table.ParseFilterWithCost(query, maxCost)` applies a positive server-selected budget to one filter parse. It preserves the Resource's schema, JSON decoder, clock and other limits without mutating shared configuration. Use `ParseFilter` and `ParseRequestFilter` for untrusted requests under the configured request budget; never accept a larger cost limit from request input. Stored filters can use a separately approved server-policy budget. It is for a filter document that a budget should still bound, such as one a user saved; a filter the server writes itself needs none ([the server's own lists](../guides/lists.md#the-servers-own-lists)).
