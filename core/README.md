# quarry/core

quarry's type model and its configuration, shared by the parser packages: field and SQL types, the walk of a struct's fields and tags, schema generation, the parser limits and JSON Pointers. Use this package to configure a typed parser or implement a custom schema adapter.

Three packages hold what the model only names:

- The errors a request fails with, and their codes, are [`quarry/quarryerr`](../quarryerr/README.md)'s.
- The types a row field is declared with for SQL DATE, TIME, INTERVAL, INET, CIDR and MACADDR columns are [`quarry/rowtype`](../rowtype/README.md)'s.
- The rules for a column's values (normalization, canonical text, order, keys, stored forms) are [`quarry/core/corevalue`](corevalue/README.md)'s.

Of the three this package imports `rowtype` alone.

## Usage and configuration

| Guide | Contents |
|---|---|
| [Schema, tags, options, and value model](../docs/schema-configuration.md) | Consumer guide |
| [Concurrency and trust boundaries](../docs/operations.md) | Consumer guide |

A parser is configured by a `ParserConfig` built from `Option`s, and a schema generator by `GeneratorOption`s; both are tabled with their defaults in [parser and generator options](../docs/schema-configuration.md#parser-and-generator-options).

Start with the [runnable package example](../README.md#quick-start). The focused [core example](example_test.go) is compiled and output-checked in the unit suite.

## API reference

Config:

- `DefaultConfig`.
- `ParserConfig` (one rule for its limits: zero is the default for depth, cost, conditions, array size, document depth and pattern length, zero or less is unlimited for input size and copy bytes, zero derives the list body size).
- `Option`.
- `(*ParserConfig).Effective` (the configuration every filter and patch parser reads, defaults filled in; nil is `DefaultConfig`).
- `(*ParserConfig).Validate` (refuses a negative limit, a document depth above 1,000, the deepest SQLite reads, and a pattern length above 12,500 characters, the longest SQLite matches, naming the option, and a decoder `CheckJSONDecoder` does).
- `(*ParserConfig).Decoder`.
- `(*ParserConfig).ListBodyLimit` (the bound a POST list body takes: `MaxListBodySize`, or one derived from `MaxInputSize`; nil-safe).
- `(*ParserConfig).PatchBodyLimit` (the bound a patch body takes: `MaxInputSize`, or 1 MiB when it is unlimited; nil-safe).
- The options `WithMaxDepth`, `WithMaxCost`, `WithMaxInputSize`, `WithMaxListBodySize`, `WithMaxConditions`, `WithMaxArraySize`, `WithMaxDocumentDepth`, `WithMaxPatternLength`, `WithMaxPatchCopyBytes`, `WithGeneratorOptions`, `WithJSONDecoder` ([options and defaults](../docs/schema-configuration.md)).
- No option sets `ParserConfig.Clock`: a parser used on its own sets the field, and a quarry resource's clock is `Bind`'s (`quarry.WithClock`).

Generation:

- `NewSchemaGenerator`.
- `SchemaGenerator` (`TableName`, `MappedExpr`, `ColumnName`, `FieldColumn`, `FieldNameTag`, `ColumnTagKey`, `StructFields`; its options are copied at construction and read through `DefaultFilterOps`, `DefaultPatchOps`, `SortMaxFields`, `SearchParam`, `MapsColumns`).
- `JSONTagKey` (the tag encoding/json names members by; the default field-name tag).
- `DefaultColumnTagKey`.
- `GeneratorOptions`.
- `GeneratorOption` (`WithSQLTableName`, `WithColumnTypes`, `WithColumnMapper`, `WithColumnConvention`, `WithTableConvention`, `WithFieldNameTag`, `WithColumnTag`, `WithSortMaxFields`, `WithSearchParam`, `WithForeignTagKeys`).
- `SQLColumnMapper`.
- `NamingConvention` (`SnakeCase`, the default, `CamelCase`, `PascalCase`, `LowerCase`).
- `TableConvention` (`PluralSnake`, the default, `Singular`, `PluralCamel`).

Types:

- `FieldType` (the `FieldType*` constants, `FieldTypeString` … `FieldTypeGeo`).
- `SQLType`:
  - `SQLInet`, `SQLCIDR`, `SQLInterval` and their arrays `SQLInetArray`, `SQLCIDRArray`, `SQLIntervalArray`: database types a resource declares for its dialect to read as text.
  - `SQLEnum`, a database enum column, which only its field declares, with `storage:"enum"`.
  - `Valid`, `IsArray`, `IsJSON`.
- `StorageJSONB` / `StorageJSON` / `StorageText` (the storage tags that say how a document's column holds its JSON; on a document type that writes itself they declare the column `SQLJSONB`, or `SQLJSON` for json and text, so it holds the value's JSON: `SchemaGenerator.FieldType`).
- `Enum` / `NewEnum` / `StorageEnum`: a database enum's labels in the order its type declares them, which order its values on every provider: `Labels`, `Position`, `Equal`. `TypeInfo.Enum` holds a field's, and a value that is no label is refused wherever one is read as the type: `corevalue.ScalarOf`, `corevalue.StoredScalarOf`, `corevalue.NormalizeKey`.
- `IsValueType` / `CheckValueStorage` / `ImpliedSQLType` (the declarations a value type's column takes).
- `TypeOf` (a column's type: a nullable wrapper is its value's).
- `MemberTypeOf` (a document member's type).
- `NullWrapper` / `NullWrapperOf`: a struct of a value and a `Valid bool` whose zero value is NULL; a column of one is its value's type, so it may be a key or tenant column as a pointer may. A struct with any other field is no wrapper: pgtype.Timestamptz, with its InfinityModifier, stays an object. A wrapper's value is typed as itself: pgtype.UUID's bare `[16]byte` is binary, not a UUID.
- `TypeInfo`:
  - `WritesItself`: whether the column holds what its document or list type's `driver.Valuer` writes, since it is neither declared a JSON type, by its column type or its storage tag, nor a native array, rather than the JSON or the elements quarry encodes.
  - `NativeArray`: whether it is a native array, by its declaration or its elements' type.
  - `StoredIn`: the type as a column the catalog describes holds it, which makes a list in an array column a native array.
- `IsDocument`.
- `NumericKind`.
- `IsNullableType`: whether a field of the type holds NULL. That is a pointer, slice, map or interface, or a type whose zero value writes NULL, accepts `Scan(nil)` and then writes NULL again, such as `sql.NullInt64`; a UUID or decimal type, though an `sql.Scanner`, is not. It is the one rule sort keys, the soft-delete column and patch paths share.
- `IsUUIDType` / `UUIDText` (any UUID type: a named 16-byte array whose zero value writes the nil UUID's text).
- `Decimal` / `IsDecimalType` (any decimal type with the `Coefficient` / `Exponent` method set, recognized by shape).
- `CustomJSON` / `MarshalsJSON` (a type that codes itself as JSON through encoding/json or encoding/json/v2 methods on T or *T: the one test every reader of a document applies).

Stored values:

- `Deref` (pointers and interfaces followed, nil for a nil one; more than 32 in a chain, such as a `*any` holding itself, is an error).
- `IsTypedScalar`: whether `TypeOf` classifies a type by the type itself rather than by its kind. Those types are `time.Time`, a UUID type, a decimal type and `rowtype`'s six, each a type whose canonical form quarry defines, which a reader of stored values keeps as it is: `corevalue.StoredValue`.

Decimals:

- `DecimalText` / `CompareDecimals` / `MaxDecimalDigits` (canonical exact decimal text and its order).
- `ParseDecimal` (`DecimalText` of a string, which it never boxes).

Pointers:

- `ParsePointer`, `FormatPointer`, `EscapePointerToken`.

Relations:

- `RelationSchema`:
  - `SourceColumns`, `TargetColumns`, `OwnerKey` and `TargetKeys`: column lists that pair by position, one column each for a one-column key.
  - `SourceTypes` and `TargetTypes`: the scalar type of each source and target column, which every statement compares it as.
  - `OwnerColumns`: its `OwnerKey`, or `DefaultPrimaryKey` alone.
  - `TargetKeyTenant`: the target column that holds the related row's tenant where the scope names it, and `NamedKey`: the positions of the others, which requests and responses name a row by.
  - `Check`: refuses lists that cannot pair and columns not typed by a scalar, naming them.
  - `Clone`.
  - `RelatedTable`: the table its nested predicates test.
- `PairRows` and `PairTenant` (what a SQL dialect's `RelationRows` hands a relation insert without a target table: the expressions its select list writes each pair column from, its FROM clause and conditions, and the tenant every pair is written for).
- `KeyColumn` (one side of an equality of key columns a statement renders: the table and column as the database's catalog declares them, and the SQL reading it there, which a SQL dialect's `EquatedKey` reads the column's type by; a bound value's names no table).
- `RelationKind` (`ManyToMany`, the zero kind, `HasMany`, `BelongsTo`).
- `DeleteRule`:
  - `DeleteRestrict`, `DeleteCascade`, `DeleteSetNull`, `DeleteOrphan`: what a hard delete of a has-many's owner does to its rows, `RelationSchema.OnDelete`, and whether the relation declared it, `OnDeleteDeclared`, with the columns `DeleteSetNull` may clear, `SetNull`.
  - A belongs-to's `Unenforced`, and `Inverse` where the model declares the has-many over its columns.
- `DefaultPrimaryKey` (`"id"`, a resource's or relation owner's key when none is declared).
- `ParseRelationTag` (a key's columns joined with `+`; its columns untyped).
- `SchemaGenerator.RelationTag` (a field's tag, its source columns typed by the struct's fields holding the owner key and its target by the slice's element, or, for a target key of several columns, by the element struct's fields holding them: `SchemaGenerator.RelationTargetFields`).
- `IsIdentifier`.

Keys:

- `Key` (a row's key: a value per key column, in key order, which `corevalue.NormalizeKey` reads by the one key rule).
- `IsKeyType` (a scalar: the types a key, a relation's columns and a membership compare; a document, array, geometry or opaque value is none).
- `ErrIntervalKey` (an interval key column, refused: PostgreSQL and CockroachDB compare `P1M` and `P30D` as one interval, which canonical text tells apart, so an interval does not name one row on every backend).

Documents:

- `JSONFieldsOf`: a struct type's members as encoding/json names them, by the json tag alone.
  - A type that codes itself as JSON still has its fields named.
  - The module's internal key validation of stored documents names members the same way, through `internal/shapes`.
  - Each member's rules read with it: its constraint tags (`Field.Enum`, `Field.Bounds`) and `MemberRules` (`Field.MemberRules`: the `default`, `default_on` and `required` tags, `TagDefault`, `TagDefaultOn`, `TagRequired`), a tag it cannot read kept as `Field.CheckMemberRules`.
- `WriteOperations` (`WriteCreate`, `WriteReplace`, `WritePatch`, `AllWriteOperations`, `ParseWriteOperations`: the writes a member rule is scoped to).
- `CheckEnumType`.

Fields:

- `StructFieldsOf`.
- `StructFields` (`Type`, `Len`, `Fields`: an iterator in declaration order, `External`, `ColumnTagged`, `FoldedMatch`: the field encoding/json decodes a member into by case folding).
- `Field`:
  - `GoName`, `Type`, `Route`, `External`, `Tags`, `Enum`, `Bounds`, `Value`, `Settable`.
  - `SettableThrough`: `Settable` with the caller pointing each embedded pointer on the route, as the patch applier points it at a copy it owns.
  - `CheckWritable`: refuses a field promoted through an unexported embedded pointer, which neither a row scan filling a fresh row nor a writer that must not write the caller's parent can set.
  - `Hidden`.
  - `RelationName`: the name filters and patches both address a relation field by.
  - `HasFieldNameOption`, `Quoted`, `Wire`.
- `Tags`.
- `Capabilities` (`Has`).
- `Capability` (the `Capability*` constants, `CapabilityFilter`, … — the `quarry` tag's values, which the `paths` tag's member capabilities share).
- `Bounds` (`IsZero`, `BoundsValues`, `CountsItems`, `Check`, `CheckMember`: a field's or a document member's `minlen` / `maxlen` / `min` / `max` / `numeric` (a `Numeric`: `Precision`, `Scale`) / `minitems` / `maxitems`, the tags the `Constraint*` constants name).

Those are one walk of a struct type shared by every schema.

- `ParseEnumTag` (an `enum` tag's values: comma-separated, or single-quoted to hold a comma, a leading or trailing space or an empty value).
- Its inverse `FormatEnumTag` (the tag that lists values, quoting only those that need it, as `quarryerr.EnumMismatchError` writes the tag a database enum's labels make).
- `EnumAllows` (whether a value is one of them, compared exactly: the one rule filter and patch both apply).

Catalog:

- `Catalog`: what a database's catalog declares of the columns of tables, by table and column name. The PostgreSQL and CockroachDB providers read it to check their resources (`quarry.Provider.Check`), and a dialect types the parameters its database cannot type itself by it (`filtersql.Dialect.WithCatalog`).
  - `Column`: one column's.
  - `Merged`: a later read's tables replacing the same tables'.
- `CatalogColumn`:
  - `Type`, as the database writes it.
  - `Domain`.
  - `Base`: the type a domain's values are, through any domain it is over.
  - `Enum`.
  - `Labels`: an enum base's labels in their sort order.
  - `Resolution`: the finest step a timestamp column stores by the precision its type declares, through any domain, a millisecond for `TIMESTAMPTZ(3)`, which `quarry.UpdatedAt` steps by.
- `ErrCatalogUnchecked`: a statement over a table no catalog read has found, for a dialect that types parameters by the catalog. `filtersql.Dialect.Typed` refuses it, and the SQL providers compile none; CockroachDB's dialect (`filtersql.Cockroach`) returns it too from each render that needs a column's type over such a table.

Request JSON:

- `JSONDecoder`, `StdlibJSON`.
- `CheckJSONDecoder` (refuses a decoder that accepts a repeated member, invalid UTF-8 or text after the value, that changes a number or a document, or that reads one nested without limit; [another JSON library](../docs/schema-configuration.md#another-json-library)).

Naming:

- `Pluralize`.

The declared-constraint names:

- `Constraint*` (`ConstraintEnum`, …), which `patch.ConstraintError` reports.

A field walk (`StructFieldsOf`, `JSONFieldsOf`, `SchemaGenerator.StructFields`) is compiled once per struct type and tag pair and shared by every generator, resource and stored-document check in the process, so it is read-only. Types are finite and never unloaded, so the walk caches are unbounded: each holds one entry per type it has been asked for.

A `*StructFields` and each `*Field` it yields are shared handles; what their methods return is either another shared handle or a value the caller owns.

- `Route`, `Enum` and `Bounds` allocate the caller a copy (`Enum` and `Bounds` only for a field that declares them).
- `Tags` is a plain value with no references, so the copy `Field.Tags` returns is the caller's.
- `slices.Collect(walk.Fields())` gives the caller its own slice.
- `Fields`, `Len`, `External`, `ColumnTagged`, `FoldedMatch`, `Tags`, `Value` and the other accessors allocate nothing: per-request lookups by name and column are map reads on the shared walk.
- `Settable` allocates only a nil embedded pointer's struct on the field's route, as `encoding/json` does when decoding.

## Code map

| File | Responsibility |
|------|----------------|
| `decoder.go` | `JSONDecoder`, `StdlibJSON`, the strict decoder of requests, and `CheckJSONDecoder`, the documents it holds another to |
| `types.go` | `FieldType`, `SQLType`, `Key`, `ErrIntervalKey` |
| `retry.go` | `RetryPolicy` and its `Check`: how the PostgreSQL and CockroachDB providers run a transaction of their own again, which the pgx transport runs (`internal/pgxconn.Retrying`); the providers' defaults `DefaultRetryBackoff`, `DefaultRetryBackoffMax`, `DefaultSettleTimeout` and `DefaultCatalogTimeout` |
| `config.go` | `ParserConfig` and its limit rule (`Effective`, `Validate`), `DefaultConfig`, the parser options, `ListBodyLimit` and `PatchBodyLimit` (one body-limit rule) |
| `naming.go` | Column and table naming conventions, each a function, `Pluralize` |
| `generator.go` | `SchemaGenerator`, `GeneratorOptions` and their options, `SQLColumnMapper` |
| `declare.go` | `FieldDeclaration` — a field declared in code (`DeclareField`, `WithFields`) as `FieldSetting`s, each one tag's key and value (`ColumnSetting` standing for the column tag's, whatever `WithColumnTag` names it), matched to the walked field it points to and merged with its tag's settings, a setting both give refused |
| `tag_keys.go` | The tag keys quarry reads (`TagKeys`), and the walked fields' keys that misspell one, which `SchemaGenerator.StructFields` refuses |
| `fields.go` | `StructFields` — one gowalker walk per struct type and tag pair, on `gowalker.WithJSONFields` under the field-name tag: encoding/json field names with embedded structs promoted, hidden fields kept unnamed for columns, every tag parsed once (`Tags`); read-only handles whose accessors copy what a caller could change |
| `constraint.go` | The `Constraint*` names (each also the tag that declares it, and the constraint `patch.ConstraintError` names); `CheckEnumType` |
| `bounds.go` | `Bounds` — the `minlen` / `maxlen` / `min` / `max` / `numeric` / `minitems` / `maxitems` tags, read and checked against the type a column holds a field's value as (`Check`) or a document member's (`CheckMember`); element counts take a list of any element encoding/json writes as an array |
| `typeof.go` | `TypeOf` — a column's Go type → storage model; `MemberTypeOf` — a document member's; `NumericKind`; `IsUUIDType` / `UUIDText` |
| `nullable.go` | `IsNullableType` — whether a field's type holds NULL, probed once per type; `NullWrapper` / `NullWrapperOf` — a nullable wrapper's value and `Valid` fields |
| `wire.go` | `Wire`, `WireString`, `Field.Quoted` (encoding/json quotes the field), `Field.Wire` (its request form), `SchemaGenerator.MemberWire` (a document member's); `FromWire` / `ToWire` between the wire form and the canonical value |
| `decimal.go` | `Decimal`, `IsDecimalType`, canonical decimal text (`DecimalText`, `ParseDecimal`), exact decimal order (`CompareDecimals`, `CompareDecimalText`) |
| `stored.go` | `Deref`: a Go value behind its pointers and interfaces; `IsTypedScalar`: the types `TypeOf` classifies by the type itself |
| `enum.go` | `Enum`, `NewEnum`, `StorageEnum`: a database enum's labels in its type's order, which order its values (a label's `corevalue.Scalar` is its position) |
| `catalog.go` | `Catalog`, `CatalogColumn`: a database catalog's declared column types, which providers check resources against and dialects type parameters by; `ErrCatalogUnchecked`, a statement over a table no read has found |
| `column_type.go` | `WithColumnTypes`, `FieldType` (a field's Go type with its declared storage: its column type, or the JSON type a storage tag declares a document that writes itself), the JSON storage tags, value-type storage checks |
| `custom_json.go` | `CustomJSON` / `MarshalsJSON`: whether a type codes itself as JSON, by either encoding/json version's methods, which `internal/shapes` lists once for these and for a stored document's leaves |
| `json_fields.go` | `JSONFieldsOf` — encoding/json's member naming for document types, on the naming engine `internal/shapes` builds (`gowalker.WithJSONFields` with ties dropped); no row tag read, a member's rule tags read once with it |
| `member_rules.go` | `MemberRules`, `WriteOperations` and the `default`, `default_on` and `required` tags of a document member, read once per type (`JSONFieldsOf`) |
| `pointer.go` | RFC 6901 pointers: `ParsePointer`, `FormatPointer` and `EscapePointerToken`, forwards to `internal/coretext` |
| `relation.go` | `RelationSchema`, its column and type check and the check that a pair table can be written (`CheckPairs`), `DeleteRule`, `KeyColumn`, `PairRows` and `PairTenant`, relation tag grammar and its typing from a struct (`SchemaGenerator.RelationTag`), `IsIdentifier` |
| `doc.go` | Package documentation |

## Build, run and test

From the repository root:

```bash
go test -tags=unit ./core/...          # the type model, generation and pointers, and the value rules under core/corevalue; both examples
go test -tags=unit -race ./core/...    # as the nightly run does
```

## Operations

core does no I/O and starts no goroutines, so it has no health check, metrics or logs of its own. Its failures are values:

- A value a field's declaration refuses (`Bounds.Check`, `EnumAllows`) is a plain error that says what is wrong with it, as one a value rule refuses is (`corevalue.NormalizeScalar`). The parsers (`filter`, `patch`) answer it as the request's fault, a `*quarryerr.Error` under a code of the [error catalog](../docs/http-errors.md#error-codes); core itself imports no error type.
- A plain error from schema generation or `(*ParserConfig).Validate` is the server's configuration, raised at startup by `New` or the generator, naming the field or option to fix.
- Every request is bounded by the [parser limits](../docs/schema-configuration.md#parser-and-generator-options); one over a limit is refused with its code (E2061, E2063, E2074, E2088, E2089), never parsed in part.

## Security

Struct tags, column mappers, naming conventions and `WithColumnTypes` are trusted server configuration: they name the tables and columns SQL is built from, and generation refuses a name that is not an identifier. Request text is untrusted and reaches the parsers only through the limits above.

## Dependencies

- *Imports*: stdlib (`uuid`, `encoding/json`, `database/sql`, `net/netip`, `net`), `github.com/ashtonian/pkg/gowalker`, `quarry/internal/{exactjson,shapes}` (the decode requests and rows share, compiled field shapes), `quarry/internal/{coretext,corebase}` (pointer syntax, number and decimal text), `quarry/rowtype` (the types a row field is declared with)
- *Imported by*: `quarry`, `quarry/exchange`, `quarry/filter`, `quarry/filter/filtertest`, `quarry/patch`, `quarry/quarryopenapi`, `quarry/quarryplan`, `quarry/quarrygen`, the providers (`quarry/quarrypgx`, `quarry/quarrycrdb`, `quarry/quarrysql`), `quarry/core/corevalue`, quarry's internal packages, the examples, and applications that use quarry's types
- *Package boundary*: shared Quarry types; of quarry's public packages it imports only `rowtype`, which imports none of them

## References

[Package overview](../README.md) · [Integration recipes](../docs/integrations.md)

A row field declared with one of [`quarry/rowtype`](../rowtype/README.md)'s types has a field type of its own: `TypeOf` reads `rowtype.Date` as `FieldTypeDate`, distinct from timestamps, and `rowtype.LocalTime`, `rowtype.Interval`, `rowtype.Inet`, `rowtype.CIDR` and `rowtype.MACAddr` as `FieldTypeTime`, `FieldTypeInterval`, `FieldTypeInet`, `FieldTypeCIDR` and `FieldTypeMACAddr`. Use a pointer to the type for a nullable column. The schema guide covers resource declarations for [civil dates](../docs/schema-configuration.md#civil-dates) and lists each grammar and the filters each type offers for [time, interval and network values](../docs/schema-configuration.md#time-interval-and-network-values).
