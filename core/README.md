# quarry/core

quarry's type model and its configuration, shared by the parser packages: field and SQL types, the walk of a struct's fields and tags, schema generation, the parser limits and JSON Pointers. Use this package to configure a typed parser or implement a custom schema adapter.

Three packages hold what the model only names:

- **Errors.** The errors a request fails with, and their codes, are [`quarry/quarryerr`](../quarryerr/README.md)'s.
- **Row value types.** The types a row field is declared with for SQL DATE, TIME, INTERVAL, INET, CIDR and MACADDR columns are [`quarry/rowtype`](../rowtype/README.md)'s.
- **Value rules.** The rules for a column's values (normalization, canonical text, order, keys, stored forms) are [`quarry/core/corevalue`](corevalue/README.md)'s.

Of the three this package imports `rowtype` alone.

## Where to start

- **Run something:** the [quick start](../README.md#quick-start). The focused [core example](example_test.go) is compiled and output-checked in the unit suite.
- **Declare a resource:** [schema, tags, options and the value model](../docs/guides/declare-a-resource.md).
- **Configure a parser or a generator:** a parser is configured by a `ParserConfig` built from `Option`s, and a schema generator by `GeneratorOption`s. Both are tabled with their defaults in [parser and generator options](../docs/reference/parser-options.md).
- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/core). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../docs/README.md).

## What it holds

| Area | Start from | Covered in |
|---|---|---|
| Parser limits | `ParserConfig`, `DefaultConfig`, `Option` | [Parser and generator options](../docs/reference/parser-options.md), [limits](../docs/operations/limits.md) |
| Schema generation | `NewSchemaGenerator`, `SchemaGenerator`, `GeneratorOption`, `NamingConvention`, `TableConvention` | [Parser and generator options](../docs/reference/parser-options.md) |
| Column types | `FieldType`, `SQLType`, `TypeInfo`, `TypeOf`, `Enum` | [Value model](../docs/reference/value-model.md), [value types](../docs/reference/value-types.md) |
| Fields and tags | `StructFieldsOf`, `StructFields`, `Field`, `Tags`, `Bounds`, `Capability` | [Struct tags](../docs/reference/struct-tags.md) |
| Relations | `RelationSchema`, `RelationKind`, `DeleteRule`, `KeyColumn` | [Relations](../docs/guides/relations.md) |
| Keys | `Key`, `IsKeyType`, `ErrIntervalKey` | [Keys](../docs/guides/keys.md) |
| Documents | `JSONFieldsOf`, `MemberRules`, `WriteOperations` | [Typed documents](../docs/guides/typed-documents.md) |
| The database catalog | `Catalog`, `CatalogColumn`, `ErrCatalogUnchecked` | [Catalog check](../docs/operations/catalog-check.md) |
| Request JSON | `JSONDecoder`, `StdlibJSON`, `CheckJSONDecoder` | [Another JSON library](../docs/reference/value-model.md#another-json-library) |
| JSON Pointers and decimals | `ParsePointer`, `FormatPointer`, `DecimalText`, `CompareDecimals` | pkg.go.dev |

A row field declared with one of `rowtype`'s types has a field type of its own:

- **`rowtype.Date`** is `FieldTypeDate`, distinct from timestamps ([civil dates](../docs/reference/value-types.md#civil-dates)).
- **`rowtype.LocalTime`, `rowtype.Interval`, `rowtype.Inet`, `rowtype.CIDR` and `rowtype.MACAddr`** are `FieldTypeTime`, `FieldTypeInterval`, `FieldTypeInet`, `FieldTypeCIDR` and `FieldTypeMACAddr` ([time, interval and network values](../docs/reference/value-types.md#time-interval-and-network-values)).
- **A nullable column** takes a pointer to the type.

## When it fails

core does no I/O and starts no goroutines, so it has no health check, metrics or logs of its own. Its failures are values:

- **A value a field's declaration refuses** (`Bounds.Check`, `EnumAllows`) is a plain error that says what is wrong with it, as one a value rule refuses is (`corevalue.NormalizeScalar`). The parsers (`filter`, `patch`) answer it as the request's fault, a `*quarryerr.Error` under a code of the [error codes](../docs/reference/error-codes.md). core itself imports no error type.
- **A plain error from schema generation or `(*ParserConfig).Validate`** is the server's configuration, raised at startup by `New` or the generator, naming the field or option to fix.
- **A request over a limit** is refused with its code (E2061, E2063, E2074, E2088, E2089, E2136), never parsed in part. Every request is bounded by the [parser limits](../docs/reference/parser-options.md).

## Security

Struct tags, column mappers, naming conventions and `WithColumnTypes` are trusted server configuration: they name the tables and columns SQL is built from, and generation refuses a name that is not an identifier. Request text is untrusted and reaches the parsers only through the limits above.

## Code map

| File | Responsibility |
|------|----------------|
| `decoder.go` | `JSONDecoder`, `StdlibJSON`, the strict decoder of requests, and `CheckJSONDecoder`, the documents it holds another to |
| `types.go` | `FieldType` and its `FieldType*` constants (`FieldTypeString` … `FieldTypeGeo`); `SQLType` and its constants (`SQLDate`, `SQLInet`, `SQLCIDR`, `SQLInterval`, `SQLInetArray`, `SQLCIDRArray`, `SQLIntervalArray`, `SQLJSON`, `SQLJSONB`, `SQLTextArray`, `SQLInt32Array`, `SQLUUIDArray`, `SQLEnum`); `Key`, `IsKeyType`, `ErrIntervalKey` |
| `retry.go` | `RetryPolicy` and its `Check`: how the PostgreSQL and CockroachDB providers run a transaction of their own again, which the pgx transport runs (`internal/pgxconn.Retrying`); the providers' defaults `DefaultRetryBackoff`, `DefaultRetryBackoffMax`, `DefaultSettleTimeout` and `DefaultCatalogTimeout` |
| `config.go` | `ParserConfig` and its limit rule (`Effective`, `Validate`), `DefaultConfig`, the parser options, `ListBodyLimit` and `PatchBodyLimit` (one body-limit rule) |
| `naming.go` | The naming conventions, each a function: `NamingConvention` (`SnakeCase`, the default, `CamelCase`, `PascalCase`, `LowerCase`) for columns and `TableConvention` (`PluralSnake`, the default, `Singular`, `PluralCamel`) for tables; `Pluralize` |
| `generator.go` | `SchemaGenerator`, `GeneratorOptions` and their options, `SQLColumnMapper`; `JSONTagKey`, the tag encoding/json names members by and the default field-name tag; `DefaultColumnTagKey` |
| `declare.go` | `FieldDeclaration` — a field declared in code (`DeclareField`, `WithFields`) as `FieldSetting`s, each one tag's key and value (`ColumnSetting` standing for the column tag's, whatever `WithColumnTag` names it), matched to the walked field it points to and merged with its tag's settings, a setting both give refused |
| `tag_keys.go` | The tag keys quarry reads (`TagKeys`), where it reads each, and the keys `SchemaGenerator.StructFields` refuses: one that misspells them, one no longer read and one on a field that does not read it |
| `document_tags.go` | `SchemaGenerator.CheckDocument`: the same refusals for the members of a stored document |
| `fields.go` | `StructFields` — one gowalker walk per struct type and tag pair, on `gowalker.WithJSONFields` under the field-name tag: encoding/json field names with embedded structs promoted, hidden fields kept unnamed for columns, every tag parsed once (`Tags`); read-only handles whose accessors copy what a caller could change. `Capabilities`, `Capability` and its `Capability*` constants (`CapabilityFilter`, …): the `quarry` tag's values, which the `paths` tag's member capabilities share. The `enum` tag: `ParseEnumTag`, `FormatEnumTag`, `EnumAllows` |
| `constraint.go` | The `Constraint*` names (each also the tag that declares it, and the constraint `patch.ConstraintError` names); `CheckEnumType` |
| `bounds.go` | `Bounds` — the `minlen` / `maxlen` / `min` / `max` / `numeric` / `minitems` / `maxitems` tags, read and checked against the type a column holds a field's value as (`Check`) or a document member's (`CheckMember`); element counts take a list of any element encoding/json writes as an array |
| `typeof.go` | `TypeInfo`; `TypeOf` — a column's Go type → storage model; `IsDocument`; `MemberTypeOf` — a document member's, and `DocumentTypeOf` as its length bounds read it; `NumericKind`; `IsUUIDType` / `UUIDText` |
| `nullable.go` | `IsNullableType` — whether a field's type holds NULL, probed once per type; `NullWrapper` / `NullWrapperOf` — a nullable wrapper's value and `Valid` fields |
| `wire.go` | `Wire`, `WireString`, `Field.Quoted` (encoding/json quotes the field), `Field.Wire` (its request form), `SchemaGenerator.MemberWire` (a document member's); `FromWire` / `ToWire` between the wire form and the canonical value |
| `decimal.go` | `Decimal`, `IsDecimalType`, canonical decimal text (`DecimalText`, `ParseDecimal`), exact decimal order (`CompareDecimals`, `CompareDecimalText`) |
| `stored.go` | `Deref`: a Go value behind its pointers and interfaces; `IsTypedScalar`: the types `TypeOf` classifies by the type itself |
| `enum.go` | `Enum`, `NewEnum`, `StorageEnum`: a database enum's labels in its type's order, which order its values (a label's `corevalue.Scalar` is its position) |
| `catalog.go` | `Catalog`, `CatalogColumn`: a database catalog's declared column types, which providers check resources against and dialects type parameters by; `ErrCatalogUnchecked`, a statement over a table no read has found |
| `column_type.go` | `WithColumnTypes`, `FieldType` (a field's Go type with its declared storage: its column type, or the JSON type a storage tag declares a document that writes itself), the JSON storage tags (`StorageJSONB`, `StorageJSON`, `StorageText`), and the declarations a value type's column takes (`IsValueType`, `CheckValueStorage`, `ImpliedSQLType`) |
| `custom_json.go` | `CustomJSON` / `MarshalsJSON`: whether a type codes itself as JSON, by either encoding/json version's methods, which `internal/shapes` lists once for these and for a stored document's leaves |
| `json_fields.go` | `JSONFieldsOf` — encoding/json's member naming for document types, on the naming engine `internal/shapes` builds (`gowalker.WithJSONFields` with ties dropped); no row tag read, a member's rule tags read once with it |
| `member_rules.go` | `MemberRules`; `WriteOperations`, the writes a member rule is scoped to (`WriteCreate`, `WriteReplace`, `WritePatch`, `AllWriteOperations`, `ParseWriteOperations`); and the `default`, `default_on` and `required` tags of a document member (`TagDefault`, `TagDefaultOn`, `TagRequired`), read once per type (`JSONFieldsOf`) |
| `pointer.go` | RFC 6901 pointers: `ParsePointer`, `FormatPointer` and `EscapePointerToken`, forwards to `internal/coretext` |
| `relation.go` | `RelationSchema`, `ParseRelationTag`, its column and type check and the check that a pair table can be written (`CheckPairs`); `RelationKind` (`ManyToMany`, the zero kind, `HasMany`, `BelongsTo`); `DeleteRule` (`DeleteRestrict`, `DeleteCascade`, `DeleteSetNull`, `DeleteOrphan`); `DefaultPrimaryKey` (`"id"`); `KeyColumn`, `PairRows` and `PairTenant`; relation tag grammar and its typing from a struct (`SchemaGenerator.RelationTag`), `IsIdentifier` |
| `doc.go` | Package documentation |

- **Imports:** stdlib (`uuid`, `encoding/json`, `database/sql`, `net/netip`, `net`), `github.com/ashtonian/pkg/gowalker`, `quarry/internal/{exactjson,shapes}` (the decode requests and rows share, compiled field shapes), `quarry/internal/{coretext,corebase}` (pointer syntax, number and decimal text), `quarry/rowtype` (the types a row field is declared with).
- **Imported by:** `quarry`, `quarry/exchange`, `quarry/filter`, `quarry/filter/filtertest`, `quarry/patch`, `quarry/quarryopenapi`, `quarry/quarryplan`, `quarry/quarrygen`, the providers (`quarry/quarrypgx`, `quarry/quarrycrdb`, `quarry/quarrysql`), `quarry/core/corevalue`, quarry's internal packages, the examples, and applications that use quarry's types.
- **Boundary:** of quarry's public packages it imports only `rowtype`, which imports none of them.
- **Tests:**

  ```bash
  go test -tags=unit ./core/...          # the type model, generation and pointers, and the value rules under core/corevalue; both examples
  go test -tags=unit -race ./core/...    # as the nightly run does
  ```
