# Declare relations

How to declare the relations between resources in a model: the kinds of relation and their options, the tenant key, governed lists, keys of several columns and keys that hold the tenant.

A relation lets a request filter rows by the rows they are related to.

- Declare it in a model (`quarry.NewModel`) over definitions: `quarry.Related` names the owner's definition, the relation's name and a has-many, a belongs-to or a many-to-many to another definition. Requests filter by the related rows with the target's own filter.
- A `relation:"…"` struct tag declares a [pair table](pair-tables.md) instead: membership compared by the target's key alone, for a target the application declares no definition of or a request that only matches related keys.

Every relation predicate compiles to one correlated `EXISTS` / `NOT EXISTS`, so a row matches once however many related rows it has.

## Declaring a model

A model declares relations over definitions, with no provider, in the one place that names both sides: a package of the application that knows both, or `main`. Two packages whose resources relate therefore import neither each other. `Model.Bind` binds every member on a provider and returns resources that are complete: nothing changes them afterwards. A definition with no relations binds alone (`Definition.Bind`).

```go
// Each resource's package declares its definition, with no provider.
devices := quarry.MustDefine[Device]("devices", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
commands := quarry.MustDefine[Command]("commands", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
types := quarry.MustDefine[DeviceType]("device_types", quarry.TenantColumn("tenant_id"))
tags := quarry.MustDefine[Tag]("tags", quarry.TenantColumn("tenant_id"))

// The model relates them.
model := quarry.MustModel(
	quarry.Related(devices, "commands", quarry.HasMany(commands, "device_id", quarry.Indexed())), // commands.device_id = devices.id
	quarry.Related(devices, "type", quarry.BelongsTo(types, "type_id", quarry.PolicyScoped())),   // device_types.id = devices.type_id
	quarry.Related(devices, "tags", quarry.ManyToMany(tags, quarry.Junction{Table: "device_tags", Source: []string{"device_id"}, Target: []string{"tag_id"}, Tenant: "tenant_id"}, quarry.Indexed())),
	quarry.Related(commands, "device", quarry.BelongsTo(devices, "device_id")),
)

// main binds every member on the provider.
bound, err := model.Bind(provider)
if err != nil {
	return err
}
deviceResource := quarry.Of(bound, devices) // *quarry.Resource[Device], its relations declared
```

## What NewModel and Bind check

The two stages check what each can:

- **`NewModel`** runs every check of a relation that needs no provider: the names, the columns and their types on both sides, the options against the relation's kind, the read sets, and the tenant columns each resource then reaches ([Tenant key](#tenant-key)). It returns the first error; `MustModel` panics with it.
- **`Model.Bind`** runs, for each member, what `Definition.Bind` runs, with the relation fields present: a key or facet the provider's dialect cannot compare, a computed column the dialect refuses, and a capability the provider lacks (`ErrUnsupported`).
  - It gives every member the `BindOption`s among its options, such as `WithClock`, and gives one member those `For(def, opts...)` names, such as the key generator only that member declares (`WithKeyGenerator`).
  - It refuses a member's options as `Definition.Bind` does, naming the member, and refuses `For` naming a definition the model does not hold.

## What a bound model gives

- `Model.Schema(def)` is a member's schema document as its bound resource serves it, relation fields and revision included, with no provider: what a generator or a document builder reads.
- `Model.FilterSchema(def)` is a copy of the member's filter schema, relation fields included, with no provider (`Declaration.FilterSchema()` is a definition's own, without them). It holds the fields a request names, for a check that must run before any database is opened, such as one of the fields an authorization policy names.
- `Model.Declarations` lists the members, each as its `*quarry.Declaration`, in the order the relations first name them.
- `quarry.Of(bound, def)` is a member's `*Resource[T]`, and panics for a definition the model does not hold.
- `exchange.RegisterResources` registers every resource of a bound model with a schema registry, all or none.

A definition can belong to several models, each with relations of its own, as a test that binds a subset of an application's resources does. Each model's resources have that model's relations only, and the definition has none. A model is immutable and safe for concurrent use.

## Relation kinds and columns

| Declaration | Relates | Correlation |
|---|---|---|
| `HasMany(target, fk)` | an owner to the target rows whose `fk` holds its key; `fk` is a column, or a `[]string` of one per key column ([but the tenant's](#keys-that-hold-the-tenant)) | `target.fk = owner.<key>`, column by column; `References(cols...)` names other owner columns |
| `BelongsTo(target, fk)` | an owner to the target row its `fk` names; `fk` is a column, or a `[]string` of one per target key column ([but the tenant's](#keys-that-hold-the-tenant)) | `target.<key> = owner.fk`, column by column; `References(cols...)` names other target columns |
| `ManyToMany(target, junction)` | owners and targets through a pair table, a `Junction` (`Through(table, source, target)` builds one without a tenant column, each side a column or a `[]string`) | `junction.Source = owner.<key>`, `target.<key> = junction.Target`, column by column |

`NewModel` checks every column against both definitions' types.

- The columns a relation correlates on are keys of any scalar type: the owner's (its key or `References` columns) and the target's (its key and, for a has-many or belongs-to, the foreign key or `References` columns).
- Each is compared as a filter compares its type ([keys](keys.md)): a decimal by value, so a foreign key stored as `1.50` joins the key `1.5`, a timestamp at its instant.
- A document, array or geometry column has no equality to join by and is refused, naming the column.
- A has-many's or belongs-to's paired columns are of one type, a string and a UUID alike, so the join compares them as that type.

A relation's name must be a name no server policy already resolves on the owner: a request field, a system field, or any [policy field](policies.md#policy-fields), the owner's columns among them. Otherwise the relation would change what a policy on that name constrains.

A relation may lead back to its own table (an asset's parent); the query aliases it so it does not shadow the owner.

## Relation options

| Option | Effect |
|---|---|
| `Indexed()` | An index leads with the correlation columns (the foreign key, or the pair table's owner columns): the relation costs 8 instead of 80 against `MaxCost` (default 50). A belongs-to correlates on the target's key and is always indexed. |
| `PolicyScoped()` | The related rows are those the server's policy for the target table admits (`Scope.Related[<table>]`), not the request's tenant: rows another tenant shares, such as platform device types. A list using the relation without that policy fails with `filtersql.ErrRelatedPolicyRequired`. |
| `References(columns...)` | The columns a foreign key holds when they are not the referenced resource's key, paired with the foreign key's columns by position. An includable, facetable or expandable has-many correlates on the owner's key, and an expandable belongs-to on the target's key, so neither takes `References` |
| `Includable()` | A list may include the related rows' keys (`include=<name>`): a has-many's children, a many-to-many's targets, as visible to the request ([include related keys](related-rows.md#include-related-keys)). A belongs-to's key is the owner's own foreign-key column |
| `Expandable()` | A list may return the related rows beside its own (`expand=<name>`), each under its own field mask (`fields[<name>]`): a has-many's children, a belongs-to's parent, a many-to-many's targets, as visible to the request ([expand related rows](related-rows.md#expand-related-rows)) |
| `ExpandLimit(n)` | The most rows of the relation an expansion carries per owner (`quarry.DefaultExpandLimit`, 20); only beside `Expandable()` |
| `Facetable()` | A list may count its rows per related key (`facets=<name>`): distinct owners per visible child or target ([facet by related keys](related-rows.md#facet-by-related-keys)). A belongs-to facets through its foreign-key column |
| `Writable()` | A patch may change a many-to-many's membership with target keys ([change membership](related-rows.md#change-membership)) |
| `OnDelete(rule)` | What a hard delete of a has-many's owner does to the related rows. A has-many's alone |
| `Unenforced()` | A belongs-to the schema holds no foreign key of: every provider writes a row naming no target row, and deletes a target row others name. A belongs-to's alone |
| `Describe(label, description)` | The label and description schema discovery serves for the relation field, as the `label` and `description` tags do for a column |

More on three of them:

- **`Writable()`**:
  - A pair is written as its key columns and tenant alone: any other column of the pair table takes its default.
  - The `Junction`'s `Tenant` may be one of its `Source` columns, the one that holds the owner's tenant column, and is then written once. `NewModel` refuses a column named for two parts of a pair that may differ.
  - A hard delete of an owner removes its pairs ([deletes](deletes.md#pairs-and-the-rows-that-reference-a-row)).
- **`OnDelete(rule)`**, what the hard delete does to the related rows:
  - `quarry.Restrict` (the default) refuses the delete.
  - `quarry.Cascade` deletes them.
  - `quarry.SetNull` sets their foreign key to NULL, but their tenant column.
  - `quarry.Orphan` leaves them.
  - The catalog check holds the rule, the default included, to the related table's foreign key, so a has-many over a table with no foreign key to the owner declares `OnDelete(quarry.Orphan)` ([deletes](deletes.md#pairs-and-the-rows-that-reference-a-row)).
- **`Unenforced()`**:
  - Without it, every provider holds the row named to exist, in the writer's tenant, and the catalog check needs the foreign key.
  - With it, the catalog check refuses one.
  - A has-many over the same columns agrees by declaring `OnDelete(quarry.Orphan)` ([references](#references)).

Related rows are live rows only (the target's `DeletedColumn`) and, unless policy-scoped, rows of the request's tenant (the target's `TenantColumn`). A pair table's `Tenant` column is bound to the request's tenant, as one value with every other tenant column the request reaches ([Tenant key](#tenant-key)). A governed list's rows span tenants, and each row's related rows are its own tenant's ([Governed lists](#governed-lists)).

## Tenant key

One request has one tenant, and every statement binds it as one value: `Scope.Tenant` is checked and normalized once, when the statement is built, against every tenant column the resource reaches. Those are:

- Its own `TenantColumn`.
- Each relation target's (unless the relation is `PolicyScoped`).
- At any depth, the tenant columns of the targets' own relations, since a relation predicate nests its target's filter with that target's relations (`{"commands":{"$some":{"logs":{"$some":{…}}}}}`).

A policy-scoped target's own tenant column is its policy's, but its relations still bind the tenant.

| Tenant columns reached | Bound value | `Scope.Tenant` refused with `ErrTenantInvalid` |
|---|---|---|
| Strings only | The text as given | Never |
| A UUID, alone or beside strings | The UUID's canonical text (lowercase, hyphenated) at every column, so a string column beside a UUID one holds that canonical text | Text that is not a UUID |
| Integers of any widths and signedness | An `int64` (a `uint64` when every column is unsigned), the decimal digits with an optional minus sign | Text that is not decimal digits, or a value out of range of any reached column's Go kind (`3000000000` beside an `int32` column) |
| None, or only pair tables | The text as given | Never |
| A string or UUID beside an integer | — | `NewModel` refuses the declaration |

`NewModel` refuses a relation that would make any resource reach a string or UUID tenant column and an integer one, whichever relation comes last in the model: a relation on a target refuses itself when an owner already relating to that target would reach both.

A model's tenant graph is complete when `NewModel` returns, and every resource bound from the model shares it, read-only. A `WithPaths` view is a value for one request with its resource's relations; a model relates definitions, so a view is no relation's owner or target.

A resource without a tenant column binds a scope's tenant only when it declares `Global()`; one that declares neither refuses it (`ErrTenantUnbound`, [tenancy](tenancy.md)).

A pair table's `Tenant` column has no Go type. It holds the request's one tenant in the one type: the type of the typed tenant columns the resource reaches, or the text when it reaches none.

- A global owner whose relations reach an integer tenant column binds an integer to every one of its pair tables, so declare those pair tenant columns with the integer type in the database.
- To keep a pair table's tenant as text, keep integer tenant columns out of that resource's reach.

## Governed lists

`Scope.Governance` replaces the tenant floor: the list reads the rows the governance tree admits, of any tenant — a grant of another tenant's row, a parent tenant's view of its children's.

A tree with no constraint anywhere in it (`{}`, `{Or: [{}]}`, empty groups at any depth) constrains nothing and is no governance. The list keeps the tenant floor, and without `Scope.Tenant` is `ErrTenantRequired`, so a user whose grants compile to nothing reads their own tenant's rows, never every tenant's.

A row's relations are its own tenant's. Every tenant-scoped related row, at every depth — a target's `TenantColumn`, a pair table's `Tenant` — is compared with the tenant column of the listed row it hangs from (`filtersql.RelationScope.RowTenant`) instead of being bound to one tenant.

Documents governed to tenant A's rows and B's `b1`, filtered by `{"notes":{"$some":{"body":"urgent"}}}`:

<!-- output of ExampleScope_governed -->
```text
WHERE (EXISTS (SELECT 1 FROM "notes" WHERE "notes"."document_id" = "documents"."id" AND "notes"."tenant_id" = "documents"."tenant_id" AND "notes"."deleted_at" IS NULL AND "notes"."body" = $1) AND ("documents"."tenant_id" = $2 OR "documents"."id" = $3)) …
[urgent A b1]
```

- A granted row of tenant B is filtered, counted, faceted and included by B's related rows, and a row of tenant A hanging from it (A's note on B's document, A's pair to it) is not its relation.
- `Scope.Tenant` is neither required nor used.
- Under the floor every listed row is the request's tenant, so the two agree: a governance tree that admits only the request's tenant lists exactly what the floor lists, and a nil or empty tree is the floor (`ErrTenantRequired` without `Scope.Tenant`).
- Includes join the owner's table to read each owner's tenant (`filtersql.WithIncludeOwner`), and facets project it beside the owner's key, both under the list's `RelationScope.RowTenant`.
- Updates and creates refuse governance (`ErrWriteScope`).

The comparison is between two columns, so their types must meet.

- A UUID tenant column and a string one compare by the UUID's canonical text, `CAST(… AS TEXT)` on the UUID side, which a string tenant column beside a UUID one holds ([Tenant key](#tenant-key)).
- Integer columns of any width compare as they are.
- A pair table's `Tenant` column declares no type and is compared as it is with the owner's: give it the type of the owner's tenant column, or PostgreSQL refuses the statement (`operator does not exist: text = uuid`).

A resource without a tenant column has rows of no tenant: its governed lists hold relations to `Scope.Tenant`, as the floor does.

## Read columns

A relation pairs owner and target rows by one column on each side, or by a column on each side per key column for a [key of several columns](#keys-of-several-columns):

- The owner's key or `References` column and a has-many's foreign key on the target.
- A belongs-to's foreign key on the owner and its target's key or `References` column.

Filtering by the relation discloses both columns' values by which rows match, and an include or facet returns the pairs outright, so `NewModel` holds each side to its own resource's `ReadColumns`:

| Relation | Each correlation column must be |
|---|---|
| Filtered only | Read, or named in that resource's `QueryOnlyColumns` |
| `Includable()` or `Facetable()` | Read |

A many-to-many correlates on both resources' keys, which are always read; its pair table is no resource. A refused relation is not declared, and the error names the resource and the column to read, or to name in `QueryOnlyColumns`. An includable has-many whose foreign key the target only queries:

<!-- output of ExampleNewModel_readColumns -->
```text
quarry: teams: relation "members": members does not read column "team_id"
```

## Keys of several columns

A resource keyed by several columns (`quarry.PrimaryKey("warehouse_id", "sku")`, [keys](keys.md)) relates as any other, the foreign key or each side of the pair table naming a column per key column, in key order:

```go
stock := quarry.MustDefine[Stock]("stock", quarry.PrimaryKey("warehouse_id", "sku"))
key := []string{"warehouse_id", "sku"}
model := quarry.MustModel(
	quarry.Related(stock, "moves", quarry.HasMany(moves, key, quarry.Indexed(), quarry.Includable())),
	quarry.Related(stock, "tags", quarry.ManyToMany(tags, quarry.Through("stock_tags", key, "tag_id"), quarry.Writable())),
	quarry.Related(moves, "stock", quarry.BelongsTo(stock, key)),
	quarry.Related(tags, "stock", quarry.ManyToMany(stock, quarry.Through("stock_tags", "tag_id", key), quarry.Writable())),
	quarry.Related(bins, "stock", quarry.HasMany(stock, "warehouse_id")),
)
```

`HasMany`, `BelongsTo` and `Through` take a column (`"warehouse_id"`) or a `[]string`; `References` and `Junction`'s `Source` and `Target` take lists.

- Each list pairs by position with the key it holds, and the correlation is the AND of the pairs' equalities: `"moves"."warehouse_id" = "stock"."warehouse_id" AND "moves"."sku" = "stock"."sku"`.
- A relation whose lists are one column each compiles exactly as before.
- A has-many need not hold the whole of the target's key: `bins` relates the stock rows whose `warehouse_id` is its key.

### Declarations NewModel refuses

`NewModel` refuses these, naming the relation and the columns:

- A list of another length than its key (one that leaves out [the tenant's column](#keys-that-hold-the-tenant) aside).
- A column named twice.
- A column its table lacks.
- A pair of columns of different key kinds (a string or UUID beside an integer).

`HasMany(moves, "sku")` on stock is `relation "moves": foreign key (sku) pairs by position with stock's key (warehouse_id, sku), so it names as many columns`.

### Filters, includes and key text

| Use | A relation whose owner key has several columns | A relation whose target key has several columns |
|---|---|---|
| `$some`, `$none`, `$every`, `$is`, `$is_not`, `$null` | As any relation | As any relation |
| Key shorthands (`{"stock":"…"}`, `$eq`, `$ne`, `$in`, `$nin`) | As any relation | Refused (E2083): one value cannot name the key; filter the target with `$some` |
| Include, facet | Owners named by key text | Targets named by key text |
| Membership patch | Owner keys are the update's target (`ByKey`, `ByKeys`) | Each key is an array of a value per column: `{"stock":[[1,"a"],[2,"b"]]}` |

A key of several columns is named in an include and a facet by its text, `corevalue.KeyText`: the compact JSON array of its columns' texts, `["1","a"]`, which PostgreSQL's `array_to_json` and SQLite's `json_array` write for the same row and Go writes for a `quarry.Key`.

- So `_relations.moves` maps `["1","a"]` to `["10","11"]`, and a facet on `tags.stock` counts the bucket `["1","a"]`.
- `corevalue.KeyText(key)` of `Table.Key(item)` finds a page row's entry.
- A one-column key is its value's text, as before.
- The schema document lists a membership path's target key columns (`key`: each column's `data_type`, `wire` and `number_kind`), from which the TypeScript SDK validates each key.

## Keys that hold the tenant

A table keyed within its tenant (`quarry.PrimaryKey("tenant_id", "id")` beside `quarry.TenantColumn("tenant_id")`) is related by the rest of its key: the request's tenant names the tenant column, so a request and its response leave it out.

```go
tags := quarry.MustDefine[Tag]("tags", quarry.PrimaryKey("tenant_id", "id"), quarry.TenantColumn("tenant_id"))
devices := quarry.MustDefine[Device]("devices", quarry.PrimaryKey("tenant_id", "id"), quarry.TenantColumn("tenant_id"))
sites := quarry.MustDefine[Site]("sites", quarry.PrimaryKey("tenant_id", "id"), quarry.TenantColumn("tenant_id"))
model := quarry.MustModel(
	quarry.Related(sites, "devices", quarry.HasMany(devices, "site_id", quarry.Includable())),
	quarry.Related(devices, "site", quarry.BelongsTo(sites, "site_id")),
	quarry.Related(devices, "tags", quarry.ManyToMany(tags,
		quarry.Junction{Table: "device_tags", Source: []string{"device_id"}, Target: []string{"tag_id"}, Tenant: "tenant_id"},
		quarry.Writable(), quarry.Includable(), quarry.Facetable())),
)
```

| Use | A related row of tenant `t1` keyed `("t1", "red")` |
|---|---|
| Key shorthands | `{"tags":"red"}`, `{"tags":{"$in":["red","blue"]}}` |
| Membership patch | `{"tags":["red","blue"]}` |
| Include, facet, expansion | `_relations.tags` holds `red`, a facet on `tags` counts the bucket `red`, and `_expanded.tags` maps `red` to the row |

- The rule is the target's key without its tenant column, in key order. A key that still has several columns is an array of a value per remaining column, and its text their JSON array, as any [key of several columns](#keys-of-several-columns).
- It holds wherever the relation binds the scope's tenant. A `PolicyScoped` relation reads the rows its policy admits, of any tenant, so its keys are whole. So are those of a target whose key is the tenant column alone.
- Every statement correlates, groups and orders by the whole key. A membership patch writes the request's tenant into the pair, whatever the request names.
- A [governed list](#governed-lists) reads rows of several tenants, which may share an id, and `_expanded` is one map for the page. So its includes, facets and expansions name a related row by its whole key, `["t1","red"]`; its filters take `red`, each row's relations being its own tenant's. `Scope.Governance` decides which: a client that reads one resource through both governed and ungoverned lists sees both shapes of key, and reads each by the list it came from.
- The tenant column of a key with other columns is no request field ([keys](keys.md)). One that is the whole key, as of a table with one row per tenant, is the rows' only name and stays one.

### Naming the tenant columns

A declaration may name the tenant columns or leave them out. `HasMany(devices, "site_id")` and `HasMany(devices, []string{"tenant_id", "site_id"})` are one relation, as are a `Junction`'s `Source` and `Target` with the pair table's tenant column and without it.

- The column left out is the one that holds the tenant in the foreign key's table, or the pair table's (`Junction.Tenant`, or the `Source` column holding the owner's tenant).
- It is left out only where both sides hold the request's tenant.

A pair table that names no tenant column names one per key column:

```text
quarry: owners: relation "sites": pair table owner_sites's target (site_id) pairs by position with sites's key (tenant_id, id), so it names as many columns; only a pair table that names its tenant column (Junction.Tenant) leaves tenant_id out
```

### SetNull on delete

`OnDelete(quarry.SetNull)` clears the columns of the foreign key that can hold NULL, and never the rows' tenant column, so the rows stay their tenant's. `NewModel` refuses the rule where no column is left to clear, and the [catalog check](../operations/catalog-check.md) refuses a foreign key that clears more:

| Database | The foreign key of `SetNull` over `(tenant_id, site_id)` |
|---|---|
| PostgreSQL | `ON DELETE SET NULL (site_id)` |
| SQLite, CockroachDB | None: `SET NULL` takes no column list there, and clears the tenant column too. Declare `Restrict` or `Cascade`, or `Orphan` over a table with no such foreign key |

A SQLite trigger that clears `site_id` before the delete does the same beside a `NO ACTION` foreign key, but the check reads no trigger, so it refuses `SetNull` there on purpose rather than vouch for what it cannot see. Declare `Restrict`, the rule that key carries out: the check passes, and the trigger clears the column before the key is checked.

## References

A belongs-to names a row of its target: `quarry.BelongsTo(suppliers, "supplier_id")` declares that each product's `supplier_id` names a supplier, as the schema's foreign key holds it. Every write is held to it on every provider: a create, a replace, an update and each of their batches.

```go
quarry.Related(products, "supplier", quarry.BelongsTo(suppliers, "supplier_id"))
quarry.Related(readings, "sensor", quarry.BelongsTo(sensors, "sensor_id", quarry.Unenforced())) // kept after the sensor goes
```

- A row whose columns name no row of the target is refused with a `*quarryerr.ConstraintError` of kind `quarryerr.ConstraintReference`, coded E2099 (`quarryerr.CodeReferenceViolated`), which `exchange.Problem` answers 409, and nothing of its batch is written.
- When both resources are tenant-scoped and the relation is not `PolicyScoped`, the row named must be the writer's tenant's: a product naming another tenant's supplier is refused as one naming none. Otherwise the row named need only exist: a `Global` resource's row, or a `PolicyScoped` relation's, whose rows the server's policy shares across tenants.
- A NULL in any of the columns names no row and is written, as a foreign key's `MATCH SIMPLE` holds it. A soft-deleted target row still exists, so a row may name it.
- An update or a replace that leaves the columns as they were does not look the row up again.
- A hard delete of a row another row names is refused the same way, unless a has-many over the same columns, the belongs-to's inverse, declares the `OnDelete` that carries it out ([pairs and the rows that reference a row](deletes.md#pairs-and-the-rows-that-reference-a-row)). So is an update that rewrites the columns a row names, where they are a `Unique`'s rather than the key, unless another row holds the old values.

The columns a belongs-to references, the target's key or its `References` columns, must be the target's key or a `quarry.Unique` it declares, since a foreign key references a unique key. `NewModel` refuses any other, a `quarry.LiveUnique` among them, whose partial index no foreign key can reference.

Where the tenant is held, the foreign key pairs the tenant columns too, so the `Unique` may hold the target's tenant column beside them: `References("code")` within a tenant references `quarry.Unique("suppliers_tenant_code", "tenant_id", "code")`, whose codes repeat across tenants.

The providers leave the reference to the schema's foreign key, which the [catalog check](../operations/catalog-check.md) holds to the declaration: one from the belongs-to's columns to the referenced ones, on a connection that enforces it.

- The tenant columns are paired too where the tenant is held.
- Its `ON DELETE` restricts (`NO ACTION` or `RESTRICT`) unless the inverse has-many declares the rule it carries out.
- The `quarryerr.ConstraintError` of a refused write names the foreign key on PostgreSQL and CockroachDB, its columns and the members a body of the write gave them by (`supplier_id`), a relation's for its pair table's. SQLite reports no foreign key, so nothing is named there.

`quarry.Unenforced()` declares a belongs-to the schema holds no foreign key of, such as a reading kept after its sensor goes, or a reference the application reconciles later. Every provider writes whatever the row names, and deletes a row others name, and the catalog check refuses a foreign key that covers its columns.

The has-many over the same columns, where the model declares one, must agree: an enforced belongs-to's declares a rule other than `Orphan`, and an `Unenforced` one's declares `OnDelete(quarry.Orphan)`. `NewModel` refuses a disagreement, so a model states each relation's enforcement once.
