# quarrygen

Generates typed query catalogs from the public schema of a quarry resource: a `Fields` catalog of handles that build filters, sorts and includes, and a typed `Patch`.

- **An application** generates from its declarations, without opening a provider.
- **A remote SDK** generates from the schema JSON its server serves.

```sh
go run ./cmd/quarrygen -schema schemas.json -dir sdk -row devices=example.org/model.Device
```

From Go, an application-owned `main` calls `Write(dir, defs...)` with each definition's `Declaration()`. [Typed queries](../docs/guides/typed-queries.md) shows the generated catalog in use.

## Where to start

- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/quarrygen). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../docs/README.md).

## Settings

| Setting | Type | Default | Effect |
|---|---|---|---|
| dir | directory | required by Go API | Parent of each resource's sibling package |
| OwnPackage | bool | false | Emit one definition's Fields catalog into its row package in dir |
| Prune | bool | false | A write also removes each [orphan](#check-and-prune) |
| -dir | path | . | Output parent for the command |
| -schema | file | required: without it the command prints its usage and exits 2 | Served schema or schema-list JSON |
| -row | repeated binding | required per document | Bind resource=import/path.Type to the SDK's actual model |
| -check | bool | false | Write nothing and [compare](#check-and-prune) the catalogs with the files: exit 1 when one differs. Refused with -prune |
| -prune | bool | false | Prune, for the command |

## Choose an entry point

| Source | Call | Notes |
|---|---|---|
| The application's definitions | `Write(dir, defs...)` | Each `Definition`, which a `*quarry.Declaration` is, supplies its schema and its Go row identity. Only the schema declares capabilities |
| A package that queries its own definition | The `Write` method of `Options` with `OwnPackage` set | Emits the `Fields` catalog into the row's own package |
| A model with relations, without a database | `WriteModel` with the same `Model` the server binds | A standalone definition describes its own columns only; the model adds its declared relations |
| A subset of a model | The `WriteModel` method of `Options` | Select one member with `OwnPackage` to generate its `Fields` in place. All model members remain available to type its relation predicates |
| Served schema documents | `WriteSchema`, or the command | Bind each relation target's SDK row, including targets whose own catalog is generated separately |

- **Definition generation** takes a named struct row.
- **The schema-file command** uses exported SDK row names.
- **A resource with no query fields** still gets its typed `Patch`.

## Check and prune

A check generates the catalogs in memory and compares them with the files. Run it in CI with the flags the catalogs are written with:

```sh
go run ./cmd/quarrygen -schema schemas.json -dir sdk -row devices=example.org/model.Device -check
```

It changes no file, prints each one that differs and exits 1 when there is any:

- **stale (`Stale`):** the file holds other contents than its schema generates.
- **missing (`Missing`):** the catalog has no file.
- **orphaned (`Orphaned`):** the file is a generated catalog that no resource of the run generates, usually one whose resource was removed.

A write with `-prune` removes the orphans, each with its directory when that leaves it empty; without it they stay. From Go, `Check`, `CheckModel` and `CheckSchema` stand beside the three writers and return a `*DriftError`, whose `Files` hold each `DriftedFile` with its path and its `Drift`, one of the three above. `Options` has `Prune`.

Orphans are looked for only where the run writes: in the subdirectories directly under `-dir`, or in `-dir` itself with `OwnPackage`. Give each run a directory of its own, since a catalog another run writes there is an orphan of this one. A `catalog_gen.go` without the generator's header is neither reported nor removed.

## What a catalog holds

- **Fields.** Each generated field exposes exactly its declared operators, with additional ascending and descending order methods for sort fields.
  - Optional equality and pattern comparisons take pointers. A nil pointer yields the empty condition.
  - A groupable field's handle has `Group`, and `Bucket` over a number or a timestamp or date. A field has `Count`, `Sum`, `Avg`, `Min` and `Max` for the functions its schema lists ([groups and aggregates](../docs/guides/groups-and-aggregates.md)).
  - A range facet reports labels, and a numeric terms facet reports numeric keys of its declared kind.
- **Patch.** A generated `Patch` holds a nullable member for each merge-patch field. Writable relations expose membership operations, and an array or a JSON document that allows `array_append` has `Append`.
  - An array's `Append` takes its element type. A document's takes `any`, a JSON value: its schema names no element type.
  - The update route refuses an append to a document (E2070), since it compiles to no SQL. A route that applies the patch in Go with `Resource.ApplyValidatedPatch` accepts it.
- **Expand paths.** Where a resource offers expand paths (`list.expand_depth`), an expandable relation's handle composes one with `Then`, `Commands.Then(commandsq.Receipts)`, typed by the target's row.

### Names

- **Field names.** `StructFields` supplies the definition's configured field names for Go operands and patches. Sources supplying only a row type and schema use the row's JSON names.
- **Document operands** preserve inline structs, their tags and instantiated Go types.
- **Collisions.** An element member whose Go name overlaps a handle operation uses the `Member_` prefix, as in `Member_Contains`. A composite membership key whose Go name already names a field uses the `_Key` suffix.

### What a catalog costs to compile

A generated field is a type of the catalog's own and not one of the vocabulary's generic handle types. Its methods build each condition through the vocabulary's functions of no row type (`client.Compare`, `client.Nested`) and convert it to the row's `client.Cond`.

A catalog therefore compiles once, in its own package, and costs a program none of the handle types' methods for its row, which a catalog written by hand pays in every package that uses it ([what a row type costs to compile](../docs/reference/go-client-fields.md#what-a-row-type-costs-to-compile)). `TestGeneratedCatalog` holds a catalog to naming a row in no vocabulary type with more than one method.

## Run it

Run generation during development or CI, and check generated files into the consuming package.

- **Publication.** The generator renders and stages all changed catalogs before replacing any. A schema, rendering or staging error leaves every destination unchanged. It then renames each staged file atomically, in path order. If publication fails, the error names the destination and how many files were replaced. Correct the failure and rerun the same command to finish the set.
- **Only generated files are overwritten.** A catalog must carry the generator header to be replaced.
- **Exit status.** The command exits 0 once every catalog is written, or found as written by `-check`; 1 when the schema file cannot be read, a catalog cannot be generated or `-check` finds a difference (the reason on stderr); and 2 with its usage on stderr for a command line it refuses.
- **Security.** Generation performs no network access and executes no schema content.

## Troubleshooting

Each entry starts with the text the command prints, or the Go API returns; `<…>` stands for the name in the message.

- **`quarrygen: -schema is required` or `quarrygen: unexpected argument "<file>"` (exit 2).** The schema file was not named with its flag. Run `quarrygen -schema <file> …`; every flag goes before the first argument that is not one.
- **`quarrygen: -check writes nothing, and -prune removes files` (exit 2).** Both flags were given. Check in CI, and prune where the catalogs are written.
- **`quarrygen: the catalogs are not what their schemas generate:`.** A check found the files listed below it. Run the same command without `-check` to write the stale and missing ones, and with `-prune` to remove the orphans. If a write changes nothing, the check ran with another `-schema`, `-dir` or quarrygen version.
- **`open <file>: no such file or directory`.** The path is read relative to the working directory: from `go run ./cmd/quarrygen` at the repository root, a file beside the SDK needs its path from there.
- **`invalid character …` or `json: cannot unmarshal …`.** The file is not a schema document. Check that it holds the body of `GET <api>/schemas/{resource}` or `GET <api>/schemas`, not an error answer or an HTML page (a missing bearer token, a wrong base path).
- **`quarrygen: empty schema list`.** The file is a schema list with no document: the server registered no resource for discovery. Check the server's registry, then the URL the file was saved from.
- **`quarrygen: "<resource>" needs an SDK row import/path.Type`.** A `-row` value does not end in an exported type name after a package path. Give it as `<resource>=example.org/sdk.Device`.
- **`quarrygen: missing SDK row for resource "<resource>"`.** Every document in the file needs a `-row`. Add `-row <resource>=<import path>.<Type>`, or save a file holding only the documents to generate.
- **`generating <resource>: <field>: missing row for relation target <target>`.** A relation's predicates are typed by its target's row. Add `-row <target>=…` too, even when the target's own catalog is generated separately.
- **`generating <resource>: ambiguous or invalid Go field "<Go name>" for "<field>"`, `… Go element member …` or `invalid or ambiguous patch member "<member>"`.**
  - Two names in the document become the same Go identifier (`order_id` and `orderID` both `OrderID`), a name has no exported Go form, or a field is named `fields` or `patch`, which the catalog's `Fields` and `Patch` hold.
  - Rename one of them in the server's declarations; the generator does not rename a member on its own, since the SDK's names would change with the document's order.
- **`generating <resource>: unknown schema value type "<type>"`, `<field>: unknown operator "<op>"` or `invalid numeric kind "<kind>"`.** The document comes from a newer quarry than the generator. Generate with the quarrygen of the server's quarry version.
- **`quarrygen: invalid package name "<name>q"`.** The resource's name, lowercased with `q` appended, is not a Go package name (a `-` or `.` in it). Rename the resource, or generate from the Go API with `Options.OwnPackage` into the row's own package.
- **`quarrygen: multiple catalogs would write <path>`.** Two resources lowercase to the same package. Rename one, or generate them into separate `-dir` parents.
- **`quarrygen: <path> is not a generated catalog`.** A `catalog_gen.go` without the generator's header is in the way, and quarrygen overwrites only files it wrote. Move that file, or pick another `-dir`; nothing was replaced.
- **`row <package>.<Type> is accessible only from its own package`.** The row type is in package `main` or unexported, so the sibling catalog cannot import it. Move it to an importable package, or generate with `Options.OwnPackage` into the row's package.
- **`quarrygen: <resource> needs a named struct row, got <type>`, `type <type> is private to its package`, `struct field <name> is private to <package>` or `unsupported Go field type <type>` (Go API).** The definition's row, or a field's type, cannot be named from generated code. Use a named, exported struct whose fields' types, and their fields' and type arguments', are exported from their packages.
- **`quarrygen: nil definition`, `quarrygen: nil model`, `quarrygen: definition has no schema` or `quarrygen: selected definition does not belong to the model` (Go API).** The generator's caller passed a nil or unbuilt definition, or selected one from another `Model`. Pass the definitions the server binds, built, and select from the same model.

## Code map

| File | Responsibility |
|---|---|
| [`write.go`](write.go) | Definition input, package naming and file output |
| [`check.go`](check.go) | The check of the files against what a run generates, and the removal of orphans |
| [`types.go`](types.go) | Go operand types and imports |
| [`patch.go`](patch.go) | Merge-patch structs and nullable members |
| [`handles.go`](handles.go) | Schema capabilities and typed vocabulary methods |
| [`schema.go`](schema.go) | Served schema documents and SDK model bindings |
| [`handles_test.go`](handles_test.go) | Compiler checks on generated catalogs |
| [`check_test.go`](check_test.go) | What a check names and leaves, and what a prune removes and keeps |
| [`../cmd/quarrygen/main.go`](../cmd/quarrygen/main.go) | The command: its flags, the command lines it refuses, exit statuses |

- **Dependencies.** The generator reads quarry and its client vocabulary. Generated catalogs import the vocabulary and the row packages they use.
- **Tests:** `go test -tags unit ./quarrygen`, from the repository root.
