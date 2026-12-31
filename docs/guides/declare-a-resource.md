# Declare a resource

How to declare a resource and bind it to a database: `quarry.Define` and `Bind`, fields declared in code instead of struct tags, and the operations a resource serves. Start here when adding a resource.

Declare each resource once (`quarry.Define`, [rules for writes](write-rules.md)) and bind one `quarry.Resource[T]` on the provider at startup (`Definition.Bind`, or `quarry.New` for both). Schema generation validates tags before requests arrive; explicit tags expose only the operations the endpoint supports. Customize schemas before serving requests, then treat them as immutable.

## Define and Bind

`quarry.Define[T](table, opts...)` declares a resource without a provider and returns a `*quarry.Definition[T]`. It runs every check `New` runs that needs no database:

- The table and every column option are SQL identifiers and the columns are T's.
- T's struct tags and the schemas they generate.
- Each option against the others.
- The read set ([`ReadColumns`](../reference/options.md)).

A definition can therefore live in the resource's own package as a package-level `quarry.MustDefine` (which panics with `Define`'s error), fail the program at start, and serve its schema document to a tool that opens no database, such as a client generator.

What a definition declares that does not name `T` is its `*quarry.Declaration`, which `Definition.Declaration()` returns: `Declaration.Schema()` is that document, and `Declaration.Table()` its table.

A definition takes facts about the schema (`ResourceOption`) and holds no dependency, so a package-level one makes nothing else package-level. Where a declaration needs something with effects, it says so, and `Bind` is given it:

| The definition declares | `Bind` is given (`BindOption`) |
|---|---|
| `quarry.GeneratedKeys()`: the server makes each created row's key | `quarry.WithKeyGenerator(g)`, a `quarry.KeyGenerator` |
| `quarry.GeneratedDefault(column)`: the server computes the column's default per row | `quarry.WithDefaultFunc(column, fn)`, a `quarry.DefaultFunc` |
| nothing: every resource has a clock | `quarry.WithClock(fn)`, optional: the wall clock in UTC by default ([lifecycle columns](lifecycle-columns.md#lifecycle-columns)) |

`Definition.Bind(provider, opts...)` builds the `*quarry.Resource[T]` on a provider with those dependencies. It refuses:

- A dependency the definition needs and is not given (`quarry.ErrBindOptionMissing`: `quarry: devices: the definition needs a bind option it was not given: GeneratedKeys needs WithKeyGenerator`).
- One it does not declare (`quarry.ErrBindOptionUndeclared`).
- One given nil or twice.

`Define` refuses parser options that set the clock (a hand-built `core.Option` setting `ParserConfig.Clock`), naming `WithClock`.

`Bind` then runs the checks that need a provider:

- A computed column's expression the dialect refuses (`ReadExpr`).
- A key or facet the dialect cannot compare.
- A column type it stores as text no row scan decodes.
- A declaration that needs a capability the provider lacks, refused with `quarry.ErrUnsupported` ([capability matrix](../reference/capabilities.md)): stemmed search (`SearchLanguage`) on SQLite.

`quarry.New(provider, table, opts...)` is `Define` then `Bind`, and takes both kinds of option (`quarry.Option`).

### Options given once

An option that sets one value is given once. `Define` refuses a second, whether its value differs or not, and names both as their calls are written:

```text
quarry: devices: TenantColumn("tenant_id") and TenantColumn("org_id") both set the tenant column, which is declared once
```

So options assembled from several places, such as generated ones and an application's own, never replace one another: a tenant column is not switched, and a row bound not lifted, by an option further down the list. Change the value where it is declared.

| Options | Given more than once |
|---|---|
| `PrimaryKey`, `UnverifiedKey`, `TenantColumn`, `Global`, `DeletedColumn`, `PageSize`, `MaxExpandRows`, `EstimateThreshold`, `EstimatedTotalsOnly`, `TotalsUpTo`, `TotalsUnbounded`, `MaxAggregatedRows`, `OffsetPaging`, `CreatedAt`, `UpdatedAt`, `VersionColumn`, `WriteLimits`, `Operations` | Refused |
| `ClientKeys`, `GeneratedKeys`, `ClientOrGeneratedKeys`, `DatabaseKeys` | Refused: one key source between them |
| `SearchSubstring`, `SearchLanguage` | Refused: one search mode between them |
| `ReadColumns`, `QueryOnlyColumns`, `ColumnType`, `ReadExpr`, `AcceptParams`, `ParserOptions`, `CustomizeSchemas`, `Unique`, `LiveUnique`, `Default`, `GeneratedDefault`, `DatabaseDefault` | Each adds to the ones before it; a column or constraint declared twice is refused |
| A relation's options (`OnDelete`, `ExpandLimit`, `Includable` and the rest) | Refused by `NewModel`, naming the relation |

A definition is immutable and safe for concurrent use. Each resource bound from it holds schemas and dependencies of its own, so:

- Two bindings of one definition, such as two tests', create rows with their own generators and stamp them with their own clocks.
- The relations a model declares on it reach neither the definition nor a resource bound from it outside that model.
- A patch one resource parsed is `quarry.ErrForeign` to another: its paths were checked against that resource's relations.

`Declaration.Schema()` is the document `exchange.RegisterResource` serves for a resource bound from the definition alone, revision included, and `Declaration.FilterSchema()` a copy of the filter schema it parses requests by; a model's document of it (`Model.Schema`) carries the relations the model declares.

A definition with relations is bound through its model ([declare relations](relations.md)): `Model.Bind(provider, opts...)` gives every member the `BindOption`s among `opts`, and `quarry.For(def, opts...)` gives one member its own, such as the key generator only it declares.

```go
// package device: no dependency here
var Devices = quarry.MustDefine[Device]("devices",
	quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"),
	quarry.CreatedAt("created_at"), quarry.UpdatedAt("updated_at"),
	quarry.GeneratedKeys(), quarry.GeneratedDefault("region"),
	quarry.Default("state", "active"), quarry.Unique("devices_serial_key", "tenant_id", "serial"),
)

// main, once the provider is open
devices, err := device.Devices.Bind(provider,
	quarry.WithKeyGenerator(keys),                  // the application's KeyGenerator
	quarry.WithDefaultFunc("region", regionOf),     // func(ctx) (any, error)
	quarry.WithClock(clock.Now),
)
```

## Declaring fields in code

A field's settings need not be struct tags. `quarry.Fields` takes declarations that [`quarryfield`](../../quarryfield/quarryfield.go) builds, for a row type the application does not own, such as one sqlc or protobuf generates, or to have the compiler check each field a declaration names:

```go
var d Device
quarry.MustDefine[Device]("devices",
	quarry.TenantColumn("tenant_id"),
	quarry.Fields(&d,
		quarryfield.Of(&d.ID, quarryfield.Filter(), quarryfield.Sort()),
		quarryfield.Of(&d.Name, quarryfield.Filter(), quarryfield.Patch(),
			quarryfield.MaxLen(200), quarryfield.Required(core.WriteCreate|core.WriteReplace)),
	),
)
```

- **One model.** Each option says what one tag says, and the walk that reads tags reads both. The same declaration made either way gives byte-identical schema documents, OpenAPI documents and `quarrygen` catalogs, and is refused by the same rules.
- **Declared once.** A setting comes from a field's tag or from code, never both: `Define` refuses `quarryfield.MaxLen` on a field whose tag has `maxlen`, and any capability option (`Filter`, `Patch`, …) on a field with a `quarry` tag, since that tag is the one list of its capabilities. Settings that do not overlap combine. A field is declared once, and an option given twice is refused. A refusal names the options that declared the field.
- **The row.** `quarry.Fields` takes any value of the row type, and each `quarryfield.Of` points to one of its fields, a field an embedded struct promotes among them, so the compiler checks every name.
  - The value is read for nothing but where its fields are.
  - A pointer elsewhere is refused (a member of a named struct field is no field of the row), and so is a row of another type than the resource's.
  - A field behind an embedded pointer needs the pointer set, such as `d := Device{Audit: &Audit{}}`.
- **What stays in tags.** A field's name in requests and responses, and whether it is written at all (`json:"-"`), are what `encoding/json` reads, so only the `json` tag (or `core.WithFieldNameTag`'s) says them. A document's members declare their own `default`, `required` and bounds in their types' tags. A relation's composite target key is read from its element struct's `db` tags or the column convention.

| Option | Tag |
|---|---|
| `Filter`, `Sort`, `Patch`, `Create`, `Server`, `Search`, `Facet`, `Include`, `Exclude` | `quarry` (`Exclude` is `"-"`) |
| `FilterOps`, `PatchOps`, `SortDefault`, `Indexed`, `Label`, `Description` | `filter_ops`, `patch_ops`, `sort_default`, `indexed`, `label`, `description` |
| `FacetTerms`, `FacetRanges` with `Between` and `AtLeast` | `facet` |
| `Column` | `db` (`core.WithColumnTag`'s) |
| `Enum`, `MinLen`, `MaxLen`, `Min`, `Max`, `Numeric`, `MinItems`, `MaxItems`, `Required` | `enum`, `minlen`, `maxlen`, `min`, `max`, `numeric`, `minitems`, `maxitems`, `required` |
| `Storage`, `EnumStorage`, `ScalarStorage` | `storage` |
| `Geo`, `GeoSRID`, `GeoMembers` | `geo`, `geo_srid`, `geo_lat` and `geo_lon` |
| `Relation` with a `Junction`, `RelationName` | `relation`, `relation_name` |
| `Paths`, `Elements` with `Path` values | `paths`, `elements` |

A `SchemaGenerator` used on its own takes the same row and declarations as `core.WithFields`.

## Served operations

`quarry.Operations(ops...)` names the verbs the resource serves a client, served as the document's `operations` for clients and admin interfaces to offer.

- Without the option a resource serves every verb it can, `list`, `facets`, `get` and, unless it is declared `UnverifiedKey`, `create`, `replace`, `update`, `delete` and, on a resource with a `DeletedColumn`, `restore`, in that order.
- The document lists the named ones in that order whatever order they were named in.
- `quarry.Operations()` names none: a resource registered for its schema document alone, such as a relation's target that no route serves, offers no verb, its document has no `operations`, and `exchange.Routes` refuses it.
- `Define` refuses a verb the resource does not serve, `restore` without a `DeletedColumn` and a write of a resource declared [`UnverifiedKey`](keys.md#a-key-the-schema-holds-unique) among them, and one named twice.
- The server's own code is not held to it, but for a write under `UnverifiedKey`.
