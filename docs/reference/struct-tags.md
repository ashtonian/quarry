# Struct tags

Every struct tag quarry reads and the rules of each, how fields are walked through embedding, how a field's Go type decides its data type and storage, and the tags of a typed document's members.

## The tags

| Tag | Example | Used by | Meaning |
|-----|---------|---------|---------|
| `quarry` | `"filter,sort,patch,facet,group,aggregate,search,include"` | all | Subsystems the field joins; `"-"` excludes it. Any other value fails schema generation |
| `json` | `"name"` | all | External field name, as Go 1.27's encoding/json reads it: the tag's name, else the Go name; `"-"` hides the field from requests; `"-,"` names it `-` (`core.WithFieldNameTag` picks another tag) |
| `db` | `"name"` | all | SQL column; must be an identifier; options after `,` are ignored; `"-"` is not a column. Default: snake_case of the external name, or of the Go name for a field `json:"-"` hides (`core.WithColumnTag` picks another tag) |
| `filter_ops` | `"eq,ne,in"` | filter | Allowed operators; each must apply to the field (`filter.FieldOperators`: its type's, `filter.OperatorsFor`, and a [database enum](value-types.md#database-enums)'s equality, sets and NULL tests alone) |
| `patch_ops` | `"replace,remove"` | patch | Allowed operations; `remove` requires a type that holds NULL (`core.IsNullableType`: a pointer, slice, map, interface or a type such as `sql.NullInt64`), and not a slice `minitems` keeps non-empty |
| `enum` | `"active,offline"`, `"'net 30, eom',' padded'"` | filter, patch | Allowed values of a string field, or of each element of an array of strings, a struct member's path included, and of a typed document's member on every write ([document member rules](#document-member-rules)) |
| `minlen`, `maxlen` | `"3"` | patch | Fewest and most characters of a string, inclusive (per element on array fields). Characters are Unicode code points, as a `CHAR(n)` / `VARCHAR(n)` column and `char_length` count them. Of a `[]byte` field or document member they bound the decoded bytes, not the base64 text a body carries |
| `min`, `max` | `"0.01"`, `"1e6"` | patch | Least and greatest number, inclusive (per element on array fields). A decimal literal compared exactly with an int or decimal value, and at the field's precision with a float (`max:"0.1"` admits a `float32` field's 0.1) |
| `numeric` | `"12,2"` | patch | A decimal column's precision and scale, as its `numeric(12,2)` type declares them (`"12"` is a scale of 0; a negative scale rounds before the point): a value with more digits after the point, or more in all, is refused (E2077) |
| `minitems`, `maxitems` | `"1"`, `"8"` | patch | Fewest and most elements of a list, inclusive, as PostgreSQL's `cardinality` counts them: an array column's, or a list of any other element a document column holds as a JSON array (`[]Line` of structs, maps, lists or decimals) |
| `default` | `"draft"`, `"10"`, `"[]"` | patch | A typed document member's default, on the operations `default_on` lists: a string member's text as written, any other's JSON ([document member rules](#document-member-rules)). A row's field takes none: a column's default is `quarry.Default` or `quarry.GeneratedDefault` ([defaults](../guides/write-rules.md#defaults)), and schema generation refuses the tag there, naming them |
| `default_on` | `"create,replace"` | patch | The operations a member's `default` applies on, from `create`, `replace` and `patch`; all three without it. A row's field takes none: `quarry.DefaultOn` scopes a column's default |
| `required` | `"create,replace"` | patch | The operations whose writes must give a typed document member ([document member rules](#document-member-rules)) or a row's field ([required fields](../guides/write-rules.md#required-fields)) a value, from `create`, `replace` and `patch` |
| `indexed` | `"true"` | filter | Cost hint: an index serves the field. The key's columns and the column a declared `quarry.Unique` leads with count [without it](../operations/limits.md#parser-cost), whatever the tag says. `"true"` or `"false"`; any other value fails schema generation |
| `sort_default` | `"desc"` | sort | The default sort field and direction, `asc` or `desc`; on one sortable field at most. Any other value, a second field, or a field without `sort` fails generation |
| `relation` | `"device_tags,device_id,tag_id[,pk[,tenant_col]]"`, `"stock_tags,warehouse_id+sku,tag_id,warehouse_id+sku"`, `"stock_tags,tag_id,warehouse_id+sku"` | filter, patch, facet, include | A virtual relation field: the table holding the pairs, its owner and target columns (see Relations); every part must be an identifier |
| `relation_name` | `"tag_ids"` | hidden relation fields | Explicit external name when a virtual relation is hidden by the field-name tag (for example `json:"-"`); preserves acronym spellings. Ordinary visible field names are unchanged |
| `facet` | `"terms:20"`, `"range:0-50,50-100,100+"` | facet | Facet aggregation, on a field (or struct member) with the `facet` capability, by terms or by ranges. Anything else fails generation, and `BuildFacetQuery` refuses the same on a hand-built schema |
| `aggregate` | `"sum,avg"` | aggregate | The functions a list may apply to the field, from `count`, `sum`, `avg`, `min`, `max`; `count` comes with any, and no tag is every function its type takes ([groups and aggregates](../guides/groups-and-aggregates.md)). A function the type does not take, or the tag without the `aggregate` capability, fails schema generation |
| `elements` | `"by:string;priority:int"` | filter | Typed members of each element of a JSON array, filtered together with `$some` / `$none` / `$every` ([array elements](../guides/json-documents.md#array-elements)); a slice-of-struct document derives them from its element type's members tagged `quarry:"filter"` |
| `paths` | `"color:string:filter+sort+facet;size:int:filter+indexed;dims.w:float;tags:[]string"` | filter, sort, facet, group, aggregate | Typed members of a map / `any` document, filterable (with `sort` sortable, with `facet` a terms facet) as `<field>.<member>` ([JSON paths](../guides/json-documents.md#json-paths); with `group` or `aggregate`, [grouped and aggregated](../guides/groups-and-aggregates.md)) |
| `storage` | `"jsonb"` (default), `"json"`, `"text"`, `"scalar:decimal"`, `"enum"` | filter, sort, patch | `enum` declares a string field's column a [database enum](value-types.md#database-enums), its labels in the `enum` tag. Otherwise, how a document column holds its JSON ([json and text columns](value-model.md#documents-in-json-and-text-columns); a document a unique index covers takes `jsonb`: [unique constraints](../guides/write-rules.md#unique-constraints)) |
| `geo` | `"jsonb"`, `"geography"`, `"geometry"` | filter | Geo field storage |
| `geo_srid` | `"3857"` | filter | SRID of a native `geometry` column (jsonb / geography are 4326) |
| `geo_lat`, `geo_lon` | `"$.latitude"` | filter | Members of a JSONB point |
| `label`, `description` | `"Name"` | schema response | The field's documentation, as JSON Schema's `title` and `description`: the schema document's `label` and `description` |
| `json:",string"` | `json:"id,string"` | filter, patch | A bool, integer or float column travels as a JSON string holding its value, as encoding/json writes it ([quoted values](#quoted-values)) |

## Rules for individual tags

- `quarry`:
  - `patch` makes a client write the field in a create, replace and update, `create` in a create alone, and `server` the server alone (`ParseServerMergePatch`): one of the three at most ([who writes a field](../guides/write-rules.md#who-writes-a-field)).
  - The writes that must name a field are its `required` tag's; `required` here fails schema generation, naming the `required` tag that says the same (`required:"create,replace"` for a `patch` field, `required:"create"` for a `create` field).
  - `facet`, `group`, `aggregate` and `include` go beside `filter`, since a field is faceted, grouped, aggregated and included through its filter schema ([groups and aggregates](../guides/groups-and-aggregates.md)); `sort` and `search` stand alone.
- `patch_ops`: a create or a replace writes a field whole, so only where they allow `replace`: a replace holds any other, a create refuses it (E2091), and a field required on create or replace without `replace` fails definition.
- `enum`:
  - Plain values are comma-separated and trimmed; a value in single quotes keeps its commas and edge spaces, a doubled quote inside it is one quote (`'it''s'`), and `''` is the empty string.
  - An empty plain value, an unterminated quote, or an enum on any other type fails generation.
  - Beside `storage:"enum"` it lists a [database enum](value-types.md#database-enums)'s labels in the order its type declares them.
- `minlen`, `maxlen`: a non-negative integer; `minlen` above `maxlen`, or either on a field that is not a string, an array of strings or bytes, fails schema generation.
- `min`, `max`: `min` above `max`, or either on a field that is not a number or an array of numbers, fails schema generation.
- `numeric`:
  - PostgreSQL rounds a value with more digits after the point to the scale without a word, and SQLite, which has no such type, stores it.
  - A precision outside 1 to 1000, a scale outside -1000 to 1000, or the tag on a field that is not a decimal, fails schema generation.
- `minitems`, `maxitems`:
  - Checked on a list every write sets whole: a create, a replace, an upsert, a merge patch, a JSON Patch `replace` or `add` of the field, and a Go value's (E2077).
  - An element added, appended or removed is left to the store; on a document column SQL writes none (E2070).
  - The schema document publishes both.
  - A slice field with `minitems` above zero is not nullable: null and `remove` would empty it, so the schema drops `remove` and refuses null (E2077), while a pointer to a slice still clears to NULL.
  - A non-negative integer; `minitems` above `maxitems`, either on a field that is no list (a map, `[]byte`, a type that writes its own JSON), or on a relation, fails schema generation.
- `relation`: a key of several columns joins them with `+`: an owner key in the owner and `pk` parts, paired by position, a target key in the target part, whose columns the struct the field's slice holds types ([pair tables](../guides/pair-tables.md)).
- `facet`:
  - `terms[:<limit>]` counts values of a type every backend keys alike: string, bool, int, float, decimal, date, timestamp, time, uuid, macaddr, or an array of one. The limit is at least 1 and has no cap, as a tag is not request input (a request's own limit is).
  - `range:<lo>-<hi>,…,<lo>+` buckets a scalar int, float or decimal field: each range holds values from its minimum, inclusive, to its maximum, exclusive; bounds are finite, each minimum below its maximum, and no two ranges overlap.
- `paths`:
  - `[]<type>` declares an array of that type, filtered by `$contains` and its elements by `$some` / `$none` ([array elements](../guides/json-documents.md#array-elements)), never sorted, faceted by terms only.
  - Struct documents derive theirs from members tagged `quarry:"filter"` / `quarry:"sort"`, with `facet` beside `filter`.
- `storage`:
  - Written out on a struct, map or list type that writes itself (`driver.Valuer`), `jsonb`, `json` and `text` declare that the column holds the value's JSON, as `quarry.ColumnType` to a JSON type does ([types that write themselves](#types-that-write-themselves)); a column `ColumnType` declares JSON takes no other of them.
  - `scalar:<type>` marks a struct the database holds as that scalar — `string`, `int`, `float`, `decimal`, `bool`, `timestamp` or `uuid` — which filters and sorts as one (no paths).
  - A struct sort key (a `driver.Valuer` or `encoding.TextMarshaler`) must declare it, or generation fails naming the field and this tag. Undeclared, the database would order the column by its own rules, PostgreSQL a text column by its collation, while a cursor compares the value by code point.

## Where each tag is read

A field is one of five things to quarry, and each tag is read on some of them:

- **Field:** a row's field with a name requests use, a [relation](../guides/pair-tables.md) hidden by `json:"-"` included, since a relation names itself.
- **Hidden:** any other field of a row that `json:"-"` hides.
- **Member:** a member of a stored document, at any depth.
- **Embedded:** an embedded struct whose fields are promoted. It reads no tag: tag the fields.
- **Unexported:** a field reflection cannot read. It reads no tag.

| Tag | Field | Hidden | Member |
|-----|-------|--------|--------|
| `quarry:"filter"`, `"sort"`, `"facet"`, `"group"`, `"aggregate"` | yes | no | yes |
| `quarry:"server"` | yes | yes | no |
| `quarry:"patch"`, `"create"`, `"search"` | yes | no | no |
| `quarry:"include"` | relations | no | no |
| `enum`, `minlen`, `maxlen`, `min`, `max`, `minitems`, `maxitems`, `numeric` | yes | yes | yes |
| `storage`, `geo`, `geo_srid`, `geo_lat`, `geo_lon` | yes | yes | no |
| `patch_ops` | all but relations | yes | no |
| `filter_ops`, `facet`, `aggregate`, `indexed`, `label`, `required` | yes | no | yes |
| `default`, `default_on` | no | no | yes |
| `paths`, `elements`, `sort_default`, `description` | yes | no | no |
| `relation`, `relation_name` | relations | no | no |

Schema generation refuses a tag anywhere else, naming the field, the tag and where it is read, since a tag passed over is a rule nobody keeps: `quarry:"server"` on an embedded struct or a document's member would leave what it marks open to clients. To keep a client from a document's member, forbid its path with `patch.ForbidPaths`.

It refuses these too, which would do nothing where they are read:

- `filter_ops` and `elements` on a field without `quarry:"filter"`, and `patch_ops` on one no write may name.
- `geo_srid`, `geo_lat` and `geo_lon` without `geo`.
- `filter_ops` or `patch_ops` that name no operation (`","`), and a `storage` or `geo` value that names none.

It leaves alone:

- `quarry:"-"` on a hidden or unexported field, where what it says is so.
- A field another shadows, whose tags the outer field replaces.
- The members of a document field tagged `quarry:"-"`, whose type may be another resource's row.
- A key named with `core.WithForeignTagKeys`, as another library's.

## Misspelled and removed keys

Schema generation refuses a key on a row's field or a document's member, hidden and embedded ones included, that quarry does not read but that misspells one of the keys above:

- One equal to it ignoring case, `-` and `_` (`filterOps`, `minItems`).
- One inserted, deleted, replaced or swapped character from it (`filter_op`, `ptach_ops`).

Quarry would otherwise ignore it without a word, and a dropped `patch_ops` or `maxlen` widens what requests may do. The error names the field, the key written and the key meant.

It refuses the keys it no longer reads too, naming what replaced each:

- `immutable`, replaced by a field's `writable` in the schema document and `quarry:"create"` for a field only a create sets.
- The layout hints `group` and `order`, which nothing in quarry read, replaced by a key the application that lays out its fields reads itself.

What it leaves alone:

- The field-name and column tags are not compared, as other libraries' keys sit one character from them (`bson` beside `json`).
- A key another library reads that is near one of quarry's, such as a router's `path` beside `paths`, is left alone once named with `core.WithForeignTagKeys`.

## Fields and embedding

Every schema, the resource's columns, its cursors and its patch paths come from one walk of the type (`core.StructFields`), so they always agree. The walk sees the fields encoding/json writes.

- A struct embedded without a field-name tag has its fields promoted, through any depth, through pointers and through unexported struct types, so a server type can embed its wire type and keep every filter, sort and patch field.
- Fields `json:"-"` hides stay in the walk for columns and server-only paths, at any depth: having no name, a hidden field is never shadowed.

A name two fields claim goes to the field encoding/json writes: the shallower one, and at one depth the one whose tag names it. So a server type can shadow a field of the wire type it embeds, with another column or a narrower type, and requests reach the outer field.

Schema generation refuses the shapes encoding/json resolves silently:

- two promoted fields with one name at the same depth, both tagged or both untagged (encoding/json drops both);
- an embedded struct hidden whole by `json:"-"` (hide its fields one by one);
- an unexported embedded struct named by the field-name tag;
- two fields with one column, hidden fields included, at one depth or two.

### Unexported embedded pointers

A field promoted through an unexported embedded pointer is promoted for names, filters and sorts, but nothing fills it. A row scan fills a fresh row, where the pointer is nil, a patch writes a copy, where the caller's row shares it, and reflection can neither allocate that pointer nor point it at a copy.

- So `New` refuses a column it reads whose field is promoted that way, a computed column (`ReadExpr`) included, naming the column, the field and the embedded type.
- Schema generation refuses `quarry:"patch"` or `quarry:"server"` on such a field ([typed document behavior](../guides/typed-documents.md)).
- Export the embedded type, or embed it by value: reflection sets the fields an unexported struct embedded by value promotes, as encoding/json does.
- A column left out of `ReadColumns` is never scanned, so a resource can keep such a field as long as it neither reads nor patches it.

## Stored document member names

A stored document's members are named as encoding/json names them, by the `json` tag alone (`core.JSONFieldsOf`):

- The document type's other tags name nothing, and of them quarry reads only its [member rules](#document-member-rules).
- A struct it embeds with `json:"-"` holds nothing.
- A struct embedded inside itself contributes its fields once.
- An unexported embedded struct its tag names is a member unless its type, or a pointer to it, has a method encoding/json calls, which it cannot call through an unexported field and so leaves the member out. The methods are `MarshalJSON`, `UnmarshalJSON`, `MarshalJSONTo`, `UnmarshalJSONFrom`, `AppendText`, `MarshalText`, `UnmarshalText`, or `IsZero` under `omitzero`.
- A struct embedding two types with their own JSON methods, which collide, holds those types' fields as encoding/json writes them.
- A name two of its fields claim at one depth belongs to neither.

A document type with a tag reflect cannot read whole is refused, as a row type is.

### Document checks and refusals

Reading a row checks each JSON column's member names against its Go type in one pass, each name as decoding reads it, invalid UTF-8 replaced by U+FFFD. It refuses:

- A struct member spelled in another case, which decoding writes to a field it names. The error names that field: of the fields whose names differ from the member only in case, the shallowest, then the first declared. A `case:strict` field is matched only exactly, so its other spellings are unknown members, which decoding drops.
- A map key that does not read back as written (`"01"` for an integer key, `"0:0:0:0:0:0:0:1"` for a `netip.Addr`).
- A member given twice.

Merge patches name a document's members the same way, so a document type held in a map, a pointer, a slice or an array works wherever it sits. A document column's own struct type and element type are also walked with the rules above when the resource is built, for the member capabilities their `quarry` tags grant.

A document type holding, at any depth (through pointers, slices, arrays and map values), a member promoted through an unexported embedded pointer is refused when the resource reads its column or a patch path writes it:

- encoding/json writes that member while the pointer is set, and cannot decode it into the zero value a scan decodes into or the fresh value a patch does.
- The error names the column or field, the document type, the member's field and the embedded type.
- A type with its own JSON methods, or one that decodes itself from a JSON string through `UnmarshalText`, is not looked into.
- The column of an `sql.Scanner`, which decodes the driver's value itself, is refused only when `quarryplan.ScanJSON` names it (`quarryplan.RowScanner`).

A type that writes itself through a `MarshalJSON`, `MarshalJSONTo` or `MarshalText` declared on its pointer, such as `big.Int`, is stored and answered as the method writes it, whether the field holds `T` or `*T`, and so is such a value in a `map[string]any` you give a write. encoding/json cannot call the method for a value any other map holds, and writes the type's fields instead:

- A field a patch path writes whose type holds one there, at any depth (`map[string]T`), is refused when the resource is built. Hold `*T`, or declare the method on `T`.
- In a map of another type inside a Go value you give, hold `*T`.

## Data types from Go types

A field's data type comes from its Go type (`core.TypeOf`):

- String / int / float / decimal / bool / timestamp / date / uuid scalars, and the [time, interval and network value types](value-types.md#time-interval-and-network-values).
- A UUID is any named 16-byte array whose zero value marshals to the nil UUID's text (the standard library's `uuid.UUID`, `github.com/google/uuid`, `github.com/gofrs/uuid`).
- A named 16-byte array that marshals to other text, such as a ULID or a hexadecimal hash, is a string compared, sorted and paged by that text, stored as text, and a bare `[16]byte` is `any`.
- A decimal is any named type with the `core.Decimal` method set ([decimals](value-types.md#decimals)).
- Slices of those other than decimals are native `array`s (PostgreSQL arrays, JSON text on SQLite).
- Maps, `any`, `json.RawMessage` and other slices are `json` documents (`jsonb`).
- A slice of bytes encoding/json writes as base64 is `bytes` ([bytes](value-types.md#bytes)).
- Structs are `object` documents.

A nullable wrapper is its value's type, NULL while `Valid` is false: an `sql.NullInt64` field filters, sorts and patches as a nullable int, and may be a key or tenant column as a pointer may.

- A wrapper is a struct of a value and a `Valid bool` whose zero value is NULL (`core.NullWrapperOf`: `sql.NullInt64`, `sql.NullTime`, `sql.Null[T]`, `uuid.NullUUID`, `decimal.NullDecimal`, pgx's `pgtype.Int8`, `pgtype.Text`).
- The rule takes exactly those two fields, so `pgtype.Timestamptz`, which adds `InfinityModifier`, stays an `object`.
- It types the value field as itself, so `pgtype.UUID`'s bare `[16]byte` is `any`, not a `uuid`.
- Inside a document (an `object` member, a `json` slice's element) a wrapper is the struct encoding/json writes (`core.MemberTypeOf`).

## Declared storage types

Declare physical storage with `quarry.ColumnType(column, core.SQLJSON)` / `core.SQLJSONB`, or `core.WithColumnTypes(map[string]core.SQLType{...})` for a lower-level parser.

- Column names follow the configured column tag/mapper, including hidden and unread fields.
- Declared JSON strings, bytes and scalar slices use document operators and JSON binding; typed objects retain their member schemas.
- JSON columns cannot be sorted or searched.
- `core.SQLTextArray`, `core.SQLInt32Array` and `core.SQLUUIDArray` retain native array semantics, and over a list type that writes itself they keep the column the list's elements ([list types that write themselves](#types-that-write-themselves)).
- Each schema generator owns a copy of its declarations, so resources over the same Go type can use different storage profiles.

### Types that write themselves

A struct, map or list type that is a `driver.Valuer`, or whose pointer is, writes its own column value, JSON or not, and a read hands what the column holds to its `Scan`.

- Every write that sets such a column whole stores what `Value` writes of the whole value: a create, a batch, `ServerCreate`, `ServerCreateMap`, both halves of an upsert, a replace, `ServerReplace`, `ServerReplaceMap`, and a JSON Patch `add` or `replace` of the column.
- A body's object or array is decoded into the type first, so a member it leaves out takes its zero value: a create of `{"point":{"x":5}}`, for a struct writing `x:y`, stores `5:0`.
- Inside a document such a type is what encoding/json writes of it, and merges and takes operations below it as any member does.

Two kinds of column hold the value's JSON or a list's elements instead, and neither its `Value` nor its `Scan` is called for them:

- **A column declared JSON** holds the value as JSON, a typed document like any other. Declare it with `quarry.ColumnType(column, core.SQLJSONB)` (or `core.SQLJSON`), or with the field's storage tag, written out: `storage:"jsonb"`, `storage:"json"`, or `storage:"text"` for a column of text, which holds the JSON's text ([json and text columns](value-model.md#documents-in-json-and-text-columns)). The tag declares the column `core.SQLJSONB` or, for `json` and `text`, `core.SQLJSON` (`quarryplan.ColumnSQLType`). A tag that declares a scalar (`storage:"scalar:string"`) declares no JSON: the column holds the scalar `Value` writes.
- **A native array** holds the elements as an array, on PostgreSQL and CockroachDB.
  - The column is one when it is declared so (`core.SQLTextArray`), when its elements' type makes it one (a list of `rowtype.Interval`), or when the [catalog check](../operations/catalog-check.md) reads that it is.
  - So `lib/pq`'s `StringArray` needs no declaration over a `text[]` column, in any pgx execution mode.
  - SQL built before the check, or for a dialect given no catalog, takes an undeclared column for one that holds the type's own text: call `Provider.Check` first, or declare the column.
  - On SQLite, which has no arrays, a column declared one holds the elements as JSON text.

A list of decimals, structs or lists is a `json` document to quarry, not an `array`, so an array column of one, `numeric[]` say, keeps to the type's own `Value` and `Scan`. `Value` writes the array literal, and `Scan` is handed the array's text in pgx's `exec` and `simple_protocol` modes and its binary form in the others.

The request and response JSON is the value's JSON in every case, a list's elements or a struct's or map's members, and limits, validators and policies read it.

Any other column holds whatever text `Value` writes, which need not be JSON, so the database cannot reach inside it, and no write or read that would is sent to it:

- **A merge patch's object** for a struct or map column is E2077 when the patch parses, under `WithPatchFindings` too. Its message says the field is stored as the text its value writes for itself, which need not be JSON, and to write the field whole. It names neither the column, the type nor the declaration above, which are the server's.
  - Any other value a merge patch gives the column, a list's array or a Go value of the type (`ServerMergePatchMap`), writes it whole.
  - An upsert writes each member it names whole ([resolving conflicts](../guides/creates.md#resolving-conflicts)), so it never merges into one.
- **A JSON Patch operation below the column** of a struct, a map or a list of documents, on a path the resource declares below it (`/point/*` from `quarry.CustomizeSchemas`), is E2077 the same way, its source included for a `move` or a `copy`.
  - That holds unless an earlier operation of the patch writes the column whole: the operations after that one apply in Go to the value it wrote, which is then written whole through `Value`.
- **An append to a list of scalars** (`array_append`, or an `add` at `/tags/-`) is E2077 when the update is composed, before any statement, where the catalog says whether the column is a native array, unless an earlier operation writes the list whole.
  - Its message says the field is stored as text that need not be an array, and to write the list whole. What takes the append is a native array (`quarry.ColumnType(column, core.SQLTextArray)` for text): a list declared JSON is a document, whose elements no update reaches either (E2070).
  - Any other write of an element is E2070, as for a native array ([appending to an array](../guides/patch-validation.md#appending-to-an-array)).
- **A filter, a sort or a facet that reads inside the column** is refused the same way ([types that write themselves](../guides/json-documents.md#types-that-write-themselves)).
  - A struct, a map or a list of documents takes the NULL tests alone, which the schema document lists alone. Another operator is E2072 when the filter parses, and a path its type's member tags imply, which the document does not list, is E2071 to filter or facet by and E2079 to sort by.
  - A `filter_ops` naming another operator, a `paths` tag or an `elements` tag fails schema generation, its error naming the type and the declaration that lets the database read inside the column.
  - A condition on a list of scalars' elements (`$contains`, `$some`, `$none`, `$every`) is E2072, and its facet E2071, when the list is compiled, where the catalog says whether its column is a native array (`quarry.ColumnType(column, core.SQLTextArray)` declares one for text). The refusal says what the database cannot reach and names no declaration ([what a refusal says](../guides/error-handling.md#what-a-refusal-says)).

Declare the column JSON, or store a list as a native array, to merge into it, operate on its members or elements, or filter, sort or facet by them. A type with a `Value` and no `Scan` is read by the driver, which reads no list from text: give it a `Scan`, or declare the column ([`Valuers_ListsStoreTheirOwnText`, `Valuers_ListsLeaveElementsToTheColumn`, `Valuers_ElementsAreTheColumnsText`, `Valuers_WriteArrayLiterals`](../../internal/corpus/valuers/list_valuers.go), [`Valuers_WholeWritesStoreWhatValueWrites`, `Valuers_MembersOnlyAsJSON`](../../internal/corpus/valuers/valuer_columns.go), [`Valuers_FiltersOnMembersOnlyAsJSON`](../../internal/corpus/valuers/valuer_filters.go), [`Valuers_StorageTagsDeclareJSON`](../../internal/corpus/valuers/valuer_storage.go)).

## Quoted values

A bool, integer or float field tagged with encoding/json's `string` option, `json:"id,string"`, reads in responses as a JSON string holding its value: `"9007199254740993"`, not `9007199254740993`. A 64-bit integer then survives a client whose numbers are doubles, as JavaScript's are. Requests give the field in the same form:

- filter operands of `$eq`, `$ne`, `$gt`, `$gte`, `$lt`, `$lte`, `$in` and `$nin` are JSON strings: `{"id":"9007199254740993"}`, `{"id":{"$in":["1","2"]}}`. A flat query parameter's text is that string already (`?id=9007199254740993`). This holds for the primary key and tenant columns even when they are not tagged `quarry:"filter"`, and a relation's shorthands (`{"author":"7"}`) compare the target's key in its form;
- merge-patch members and JSON Patch values are JSON strings: `{"id":"9007199254740993"}`, `{"op":"replace","path":"/id","value":"42"}`. So are the keys of a writable relation whose target's key is quoted, in a merge patch and in `replace`, `add` and `remove` alike: `{"tags":["5","9007199254740993"]}`. A relation declared with the `relation:"…"` tag has no target resource, so its keys take the owner field's JSON form, where encoding/json ignores the option on a slice;
- the string holds the value's JSON text in JSON's own syntax — stricter than encoding/json's quoted decoding, so no `"+1"`, `"01"`, `" 1"` or `"NaN"` — and true or false for a bool. An integer may be any integral spelling (`"1.0"`, `"1e3"`), as quarry reads integers anywhere, where encoding/json refuses one. The number then normalizes as any of the field's numbers do: exactly, range-checked against its Go kind and its `min` / `max` bounds;
- a bare JSON number is refused with E2073 (filters) or E2077 (patches), naming the expected form, as encoding/json refuses to decode one into the field. A bool field also takes a bare JSON boolean, which is the same value;
- a JSON Patch `test` compares canonical text, so `"5.0"` tests equal to a stored 5, and its value meets the field's bounds as a replace's does. A `copy` or `move` between a quoted and an unquoted field is refused: the value would not decode into the other.

Code passes Go values:

- `ParseFilterMap`, `MergePatchMap`, `ServerMergePatchMap` and `ValidateOperations` take the field's Go number (`int64(5)`), or a pointer to one, as well as its quoted text, while a `json.Number` there is a decoded bare JSON number and is refused.
- Policy constraints and resolved memberships take Go values too.
- SQL binds the number and `filtermem.Evaluate` compares it, so the SQL dialects and the Go evaluator select the same rows (`filtertest.RunQuoted`).

The schema document marks each such field and patch path `"wire": "string"`, a relation path's for each key. `quarry/client` sends them as `client.Quoted[T]` (a relation's as `client.Relation[client.Quoted[K]]`) and the TypeScript SDK validates them as strings, checking a patch value's integer kind and bounds exactly.

Where the option changes nothing:

- encoding/json ignores the option on a type that marshals itself (`json.Marshaler`, encoding/json/v2's `MarshalerTo`, `encoding.TextMarshaler`, on the value or, for the addressable values a page encodes, its pointer), and so does quarry.
- On a string field, which encoding/json quotes a second time, the option changes nothing quarry reads.

Inside a JSON document a quoted member is stored as text that a number or bool path cannot compare, so a path onto one is refused: one derived from struct tags, one declared in the `paths` or `elements` tag, a sort path, and one `Resource.WithPaths` adds. Drop the option, or declare the member a string. `filter.ResourceSchema.WithPaths`, which has no Go types, cannot tell.

## Document member rules

A typed document's members take the rules a column takes: a default, the operations they are required on, and the constraint tags. Each is a tag beside the member's `json` tag:

```go
type Profile struct {
	Name   string `json:"name" required:"create,replace"`            // sent on a create and a replace
	Status string `json:"status" default:"draft" default_on:"create"` // "draft" on a create; a replace that leaves it out stores ""
	Limit  int    `json:"limit,omitempty" default:"10"`               // 10 on every operation
	Mode   string `json:"mode" enum:"auto,manual" default:"auto"`
	Owner  string `json:"owner" required:"create" default:"system" default_on:"replace,patch"`
}
```

The operations are the writes that set a document, or an object within one, whole:

- `create`: a create body, a batch, `ServerCreateMap` and an upsert's insert;
- `replace`: a replace body, `ServerReplace`, `ServerReplaceMap` and an upsert's update. An upsert's body is a create's too, so it is held to the create's rules first;
- `patch`:
  - A JSON Patch `add` or `replace` of the column, of an object below it or of an element.
  - A merge patch where the column holds no document, which writes the merged object whole.
  - A merge patch into an object below the column that the stored document does not hold, at any depth (a pointer's target, a map's entry, or a struct member its type leaves out when empty), which writes that object whole the same way ([typed document behavior](../guides/typed-documents.md)).

### Members a write leaves out

A member a whole write leaves out, or sends as a `null` its type holds none of:

- Takes its default for the write's operation.
- Else, where the operation requires it, the write is refused with E2077 at the member's path (`/profile/address/city`; `Finding.Member` under `WithPatchFindings`), one for each such member.
- Else it takes its zero value.

A struct held by value that the write leaves out is written as an object that names no member, so its own members' defaults fill it and its required members are refused, unless its zero value is one its tags leave out (`omitzero`). A fixed-size array held by value (`[2]Line`) is written as its elements, each as such a struct, so a member they require is refused at every element (`/pair/0/sku`, `/pair/1/sku`). So are a map's value and a list's element sent as `null`. A `null` a member holds, a pointer's, is its value.

A patch never fills, nor requires, the members of a stored object it merges into: the merge writes the members it names and keeps the rest.

- Only the stored row tells whether a merge writes an object whole, so a merge whose whole write would be refused is refused by the update, `ApplyValidatedPatch` or `ComposedPatch.Apply`, for a row that does not hold the object, and not when it parses.
- An update batch, which reads no row's document first, refuses such a merge (E2070).
- On a patch, a member it requires can neither be removed nor set to `null`, a `null` it holds included: a JSON Patch `remove`, a `replace` or `add` of `null`, a `move` from it, and a merge's `null` are E2077.

`ServerCreate` and `ServerReplace` take a Go value, which carries every member, so no default applies to it and a required member's zero value is stored.

### Decoding bodies in your server

A server that decodes a body into a type of its own, to validate it and run its hooks before `ServerCreateMap` or `ServerReplaceMap`, loses which members the client left out:

- encoding/json leaves each at its zero value.
- The type writes it unless it is tagged `omitempty` or `omitzero`, which would also turn an explicit zero into the default.

So it parses the body first and decodes the request's `Members` instead ([creates](../guides/creates.md#reading-a-create-body), [replaces](../guides/replaces.md#reading-a-replace-body)):

```go
req, err := widgets.Table().ParseCreate(body) // refuses what the create refuses, a missing required member included
if err != nil {
	return err
}
members, err := req.Members()
if err != nil {
	return err
}
var in WidgetInput
err = json.Unmarshal(members, &in)
if err != nil {
	return err
}
// validate in and run its hooks, then write what it holds
made, err := widgets.Table().ServerCreateMap(map[string]any{"id": in.ID, "profile": in.Profile})
```

`Members` holds each document as the write stores it, its defaults filled at every depth: for `{"id":"b","profile":{"name":"n","owner":"o"}}`, a create of the `Profile` above, it is `{"id":"b","profile":{"limit":10,"mode":"auto","name":"n","owner":"o","status":"draft"}}`, where decoding the body would leave `status`, `limit` and `mode` empty. The Go value the type then holds writes the row the parsed request writes.

A replace goes the same way through `ParseReplace` and `ServerReplaceMap` of the members `Members` names: a member the body left out is absent from `Members`, and `ServerReplaceMap`, given the same `PatchOption`s, resets it as the parsed request does, to its default on replace or NULL. `ServerReplace` takes the row type whole, so it would write such a member at its zero value.

### Writing default values

`default` is the member's value as its document holds it:

- A member whose kind is string, behind any pointers (`rowtype.Date` and other named strings included), takes the tag's text as written.
- Any other member reads it as JSON (`default:"10"`, `default:"true"`, `default:"{\"k\":\"v\"}"`).

A member whose type writes no zero value, such as `rowtype.Date`, which encodes no empty date, needs a value: a whole write that leaves it out with no default is refused as a required one is (`member "due" needs a value`), not with the encoder's error. Give it a default, or make it a pointer.

### Member constraints

The constraint tags (`enum`, `minlen`, `maxlen`, `min`, `max`, `numeric`, `minitems`, `maxitems`) hold a member on every write that sets it, at any depth, in a list's elements and a map's values:

- A whole write, `ServerCreate`, `ServerReplace` and `ServerMergePatchMap` of a Go value included.
- A merge patch's members.
- A JSON Patch value below the document. An element of a list, written at its index or appended, is held to the list's `enum` and bounds, a list field's own included.
- The value a JSON Patch `copy` or `move` writes, judged as the patch applies, once its source is read.

More on the constraint tags:

- A member a write leaves out, and one its type leaves out when empty, is not held; a `null` passes every constraint but a `minitems` above zero on a slice its type writes as `null`.
- A slice its type leaves out when empty (`omitempty`, `omitzero`) takes a `null` whatever its `minitems`. A whole write leaves the member out and a merge deletes it, as a JSON Patch `remove` does, since the counts bound a list that is there, and `required` keeps one that must stay.
- A refusal is the E2077 a column's constraint gives, its path the member's (`/profile/mode`) and its cause a `*patch.ConstraintError`; under `WithPatchFindings` a patch keeps it as a finding of the constraint ([keeping broken constraints](../guides/patch-validation.md#keeping-broken-constraints)).
- An element added to a list below a document is held to its elements' constraints, but the list's element counts are left to the store.
- A fixed-size array (`[2]int`) is held to its length by its type, with no tag: a write of another number of elements is E2077 at the array ([typed documents](../guides/typed-documents.md#what-each-input-does)).

The schema document publishes the members' rules in the section of each write ([schema discovery](../guides/schema-discovery.md)), and a `quarryopenapi` create or replace body states its own.

### What Define refuses

`Define` refuses, naming the document type and the member:

- a `default` that does not decode into its member, that breaks the member's constraints, or that leaves out a member its own type requires, on any operation it applies on;
- a member required and defaulted on one operation;
- an operation that is none of `create`, `replace` and `patch`, an empty or repeated one, and `default_on` without `default`;
- a non-string member's `default` that is not JSON;
- a constraint tag it cannot read or the member's type cannot hold: `enum` on what is no string or array of strings, and the bounds as a field's, `minitems` and `maxitems` on a list of any element, structs, maps or lists included, and no map.

A default the application may change later belongs where it is read: keep the member a pointer with `omitempty`, and resolve its default when reading. A `default` tag, by contrast, stores its value in each row.
