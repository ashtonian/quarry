# quarry/quarryfield

Declares a row type's fields in code, saying what its struct tags would. Use it for a type the application does not own, such as one sqlc or protobuf generates, or to have the compiler check every field a declaration names. Otherwise declare fields with [struct tags](../docs/reference/struct-tags.md).

```go
var d Device
quarry.MustDefine[Device]("devices",
	quarry.Fields(&d,
		quarryfield.Of(&d.ID, quarryfield.Filter(), quarryfield.Sort()),
		quarryfield.Of(&d.Name, quarryfield.Filter(), quarryfield.Patch(), quarryfield.MaxLen(200)),
	),
)
```

A declaration is an argument to `quarry.Fields` with the row it points into, or to `core.WithFields` for a `SchemaGenerator` used on its own. [Declaring fields in code](../docs/guides/declare-a-resource.md#declaring-fields-in-code) holds the rules: what may be declared twice, what a declaration may point to and what stays in tags.

The package reads no environment or configuration, and imports only quarry's `core`, `filter` and `patch` packages.

## Where to start

- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/quarryfield). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../docs/README.md).

## Options

`Of` declares the field a pointer names, with options. Each option stands for one tag:

| Options | Tag |
|---|---|
| `Filter`, `Sort`, `Patch`, `Create`, `Server`, `Search`, `Facet`, `Group`, `Aggregate`, `Include`, `Exclude` | `quarry` |
| `Aggregate(funcs...)`, given functions | `aggregate` |
| `FilterOps`, `PatchOps`, `SortDefault` | `filter_ops`, `patch_ops`, `sort_default` |
| `Indexed`, `Label`, `Description` | `indexed`, `label`, `description` |
| `FacetTerms`, `FacetRanges` (of `Range`s, `Between` and `AtLeast`) | `facet` |
| `Column` | `db` |
| `Enum`, `MinLen`, `MaxLen`, `Min`, `Max`, `Numeric`, `MinItems`, `MaxItems` | `enum`, `minlen`, `maxlen`, `min`, `max`, `numeric`, `minitems`, `maxitems` |
| `Required` | `required` |
| `Storage`, `EnumStorage`, `ScalarStorage` | `storage` |
| `Geo`, `GeoSRID`, `GeoMembers` | `geo`, `geo_srid`, `geo_lat` and `geo_lon` |
| `Relation` (with a `Junction`), `RelationName` | `relation`, `relation_name` |
| `Paths`, `Elements` (of `Path`s) | `paths`, `elements` |

## When a declaration is refused

Declarations are resolved when `Define` generates a resource's schemas, at startup, and never on a request. A refused one is `Define`'s error, naming the field and the options that declared it.

- **`… it points to no field of the row that quarry reads`.** The pointer is not to a field of the row given to `Fields`:
  - It points into another value, to a member of a struct field or to an unexported field.
  - Or the field is behind an embedded pointer the row leaves nil.
- **`… is declared twice in code`.** Give one `Of` per field, with every option.
- **`… both declare it; declare each setting once`.** The field's tag and an option give the same setting. Delete one.
- **`fields of <type> are declared, but the row type is <type>`.** `Fields` was given a row of another type than `Define`.

## Security

A declaration grants what a request may do with a field, as a tag does: nothing is filtered, sorted or written unless declared. The row given with the declarations is read for where its fields are, never for their values.

## Code map

| File | Responsibility |
|---|---|
| [`quarryfield.go`](quarryfield.go) | `Of`, the options and the values they take (`Junction`, `Path`, `Range`) |
| [`quarryfield_test.go`](quarryfield_test.go) | The field a pointer declares, what is refused, and an option for every tag |

`internal/apitest/declare` declares one resource both ways and compares the schema document, the OpenAPI document and the `quarrygen` catalog byte for byte.
