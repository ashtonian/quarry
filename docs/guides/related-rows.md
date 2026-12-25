# Filter, include and expand related rows

| Request | Means |
|---|---|
| `{"commands":{"$some":{"status":"pending","attempts":{"$gt":2}}}}` | some visible command is pending with more than two attempts — one command satisfies every predicate inside one `$some` |
| `{"commands":{"$none":{"status":"failed"}}}` | no visible command failed; devices without commands match |
| `{"commands":{"$every":{"status":"done"}}}` | no visible command fails the filter: every one is done, and devices without commands match. A command the filter is unknown on (its status NULL) fails it, as one it is false on does |
| `{"$and":[{"commands":{"$null":false}},{"commands":{"$every":{"status":"done"}}}]}` | some visible command, and every visible command done |
| `{"type":{"$is":{"name":{"$like":"pump%"}}}}` | the device's type is visible and matches; `$is_not` is its negation, so devices without a visible type match it |
| `{"commands":"c1"}`, `{"commands":{"$in":["c1","c2"]}}` | some visible command has that key; `$ne` / `$nin` are `$none` |
| `{"commands":{"$null":true}}` | no visible command (`$none: {}`); `$null: false` is `$some: {}` |

- `$some` / `$none` / `$every` apply to has-many and many-to-many relations, `$is` / `$is_not` to belongs-to.
- A NULL foreign key is tested with the foreign-key column's own `$null` (`{"type_id":{"$null":true}}`), which says nothing about whether the type is visible.
- The target's own relations may be used inside the target's filter, two levels deep (`devices → commands → receipts`, E2074 beyond). A key comparison on a relation (`{"receipts":"r1"}`, `$in`, `$ne`, `$nin`, `$null`) counts a level as the `$some` / `$none` it abbreviates does.
- A filter holds at most 8 relation predicates (E2089 beyond).
- A relation predicate costs the relation (8 indexed, 80 not) plus its nested filter's cost.
- Flat parameters (`?commands=c1`) and policy constraints that name a relation take the same path.

`$every` (Prisma's `every`, OData's `all`) is `$none` of its filter's `IS NOT TRUE`: `NOT EXISTS (… AND (<filter>) IS NOT TRUE)`. That is the same correlated subquery and floor as `$none`, so a related row the tenant, the deleted column or the target's policy hides is neither counted nor a counterexample.

- It is not `{"$none":{"$not":…}}`. A predicate on a NULL column is unknown, and so is its `$not`, so `$none` of a negation counts no command whose status is NULL. `{"commands":{"$none":{"$not":{"status":"done"}}}}` matches a device whose commands are done and NULL, which `$every` does not.
- It counts as the `$none` it is: a level of nesting, one relation predicate, and `$none`'s cost.
- It takes a filter of the target, never a key (`{"commands":{"$every":"c1"}}` is E2083, since "every command is c1" and "c1 is the only command" both read it), nor the empty filter (E2086), which every row satisfies.
- The relation's own index still serves the correlation; `IS NOT TRUE` can keep an index on the filter's column from serving the condition inside it.

<!-- output of ExampleModel -->
```text
{"commands":{"$some":{"status":"pending","attempts":{"$gt":2}}}}
WHERE (EXISTS (SELECT 1 FROM "commands" WHERE "commands"."device_id" = "devices"."id" AND "commands"."tenant_id" = $1 AND ("commands"."attempts" > $2 AND "commands"."status" = $3)) AND "devices"."tenant_id" = $4) … [t1 2 pending t1]
{"commands":{"$none":{"status":"failed"}}}
WHERE (NOT EXISTS (SELECT 1 FROM "commands" WHERE "commands"."device_id" = "devices"."id" AND "commands"."tenant_id" = $1 AND "commands"."status" = $2) AND "devices"."tenant_id" = $3) … [t1 failed t1]
{"commands":{"$every":{"status":"done"}}}
WHERE (NOT EXISTS (SELECT 1 FROM "commands" WHERE "commands"."device_id" = "devices"."id" AND "commands"."tenant_id" = $1 AND ("commands"."status" = $2) IS NOT TRUE) AND "devices"."tenant_id" = $3) … [t1 done t1]
{"tags":{"$some":{"label":"red"}}}
WHERE (EXISTS (SELECT 1 FROM "device_tags" "rel1__" JOIN "tags" ON "tags"."id" = "rel1__"."tag_id" WHERE "rel1__"."device_id" = "devices"."id" AND "rel1__"."tenant_id" = $1 AND "tags"."tenant_id" = $2 AND "tags"."deleted_at" IS NULL AND "tags"."label" = $3) AND "devices"."tenant_id" = $4) … [t1 t1 red t1]
```

A many-to-many with a target filter, the last, joins the target to the pair table inside the subquery.

- A target's [computed column](response-fields.md#computed-columns) (`quarry.ReadExpr`) filters as the target's expression for the owner's dialect, and fails the build where the subquery aliases the target's table, as a relation back to the owner's table does.
- Any other target field computed from something other than its table's column cannot be used through a relation (the build fails).
- A relation without a target resource takes no target filter (E2083).

## Outside SQL

Only SQL evaluates a relation predicate: its related rows are the rows the correlated `EXISTS` reads under the tenant, the deleted column and the target's policy. `filtermem.Evaluate` and `CompiledFilter.Evaluate` refuse a filter that holds one with `filter.ErrRelationUnresolvable`, the server's fault, which the binding answers 500 E2130.

## Include related keys

Declare `Includable()` on a has-many or many-to-many and a list may ask for its related keys: `include=commands,tags` puts each page row's visible related keys in the page's `_relations`. Those are a has-many's live children in the tenant, and a many-to-many's pairs whose target is live and in the tenant (or, policy-scoped, admitted by `Scope.Related`).

- A list includes at most `filtersql.MaxIncludes` (3) relations (E2083 beyond).
- A belongs-to's key is the row's own foreign-key column, so it has nothing to include.
- `_relations` groups related keys by the owner's key, so an includable relation correlates on that key, not on `References` columns.
- Owner and related keys of several columns are named by their text ([keys of several columns](relations.md#keys-of-several-columns)).

## Expand related rows

Declare `Expandable()` on a relation and a list may ask for the related rows one hop away. `expand=commands,type` puts each page row's related keys in `_relations`, as an include does, and each related row once in the page's `_expanded`, under its relation and its key's text, however many page rows name it.

The rows are the relation's target resource's rows as visible to the request:

- A has-many's live children in the tenant.
- A belongs-to's parent.
- A many-to-many's live targets in the tenant.
- For a policy-scoped relation, those `Scope.Related` admits.

A governed list's rows expand their own tenant's related rows.

Its limits:

- A has-many or many-to-many expands on the owner's key and a belongs-to by the target's key, so neither takes `References` (`NewModel` refuses it).
- A pair-table tag (`relation:"…"`) names no target resource and has no rows to expand.
- A relation of the target is expanded by a [path](#expand-paths), where the resource offers them.

```go
quarry.Related(devices, "commands", quarry.HasMany(commands, "device_id", quarry.Expandable(), quarry.ExpandLimit(10))),
quarry.Related(devices, "type", quarry.BelongsTo(types, "type_id", quarry.PolicyScoped(), quarry.Expandable())),
```

```
GET /devices?expand=commands,type&fields[commands]=status,attempts&page_size=20
```

```json
{
  "items": [{"id": "d1", "type_id": "pt"}],
  "page_info": {"has_next_page": false, "has_prev_page": false},
  "_relations": {"commands": {"d1": ["c1", "c2"]}, "type": {"d1": ["pt"]}},
  "_expanded": {
    "commands": {"c1": {"status": "pending", "attempts": 1}, "c2": {"status": "failed", "attempts": 5}},
    "type": {"pt": {"id": "pt", "name": "pump-type"}}
  }
}
```

`fields[<relation>]` is the expanded rows' field mask: names of the target's response fields ([field mask](response-fields.md#field-mask)), E2071 naming the parameter for any other name, and E2067 for a relation the list does not expand.

- The rows read the columns the mask names and the target's key, which names each row; a relation without a mask carries every field.
- The list's own `fields` masks its items alone, and the two are given together: `fields=name&fields[commands]=status` on a query, `{"fields": ["name"], "fields[commands]": ["status"]}` in a body.
- The bracket names a relation of the list's resource, not a type as JSON:API's sparse fieldsets (`fields[articles]`) do: two relations to one target take a mask each.

Each expansion is bounded twice:

1. An owner carries at most the relation's `ExpandLimit` (20 by default) rows, the first in key order as an include ranks them, and an owner cut there is named in `_truncated`.
2. A page carries at most `MaxExpandRows(n)` related rows (`quarry.DefaultMaxExpandRows`, 500), a resource option, shared evenly among the list's expansions. Each owner carries at most its relation's share over the page size (`MaxExpandRows / len(expand) / page_size`), and a page too large to carry one row per owner is E2067 on `page_size`.

What the shares come to:

- At the default page size of 50 rows, one expansion carries up to 10 rows an owner, two up to 5 each and three up to 3 each.
- One expansion takes pages of up to 500 rows, three of up to 166.
- An endpoint with page sizes of its own (`quarry.PageBounds`) shares the rows over the page it reads.

What else a list is held to:

- An expansion counts against `filtersql.MaxIncludes` (3) with the includes (E2083 beyond). A relation both included and expanded counts once and reads its keys under the expansion's cap.
- An unknown relation is E2071, and a field that is no expandable relation E2083.

The schema document states both bounds: each expandable field's `expand_limit`, and the resource's `list` (`default_page_size`, `max_page_size`, `max_expand_rows`).

- Those page sizes are the resource's, and the document does not state an endpoint's own, so no client can tell that a page is too large: neither client refuses one before it sends, and the server's E2067 is the answer.
- `client.Schema.ExpandPerItem` in Go and `expandPerItem` in TypeScript compute the rows per owner for a caller that asks, under the resource's page sizes.
- Given the rows of the page the endpoint reads, they agree with the server on every case of `testdata/expand_conformance.json` (`TestEmitExpandConformance`).

Go reads the rows with `quarry.ExpandedRows[Command](page, "commands")`: a `map[string]quarry.Partial[Command]` by the key text `_relations` names, each carrying the fields of the relation's mask (`Has`, `Fields`), from `List` and `ListPartial` alike. `quarryplan.List` refuses a request that expands: its plan holds no statement for the rows. `quarryplan.Facets` reads no expansion.

An expansion is one statement after the page (`expand <name>` in a statement error): each owner's pairs, read as its include reads them, with the target's rows they name. So the keys `_relations` names for an expanded relation and the rows `_expanded` carries come from one snapshot without `OneSnapshot()`, and every key has its row.

Each owner's pairs are read in key order to one past its cap: the pair past the cap only marks a cut list, so the statement returns at most the page's owners times the cap, whatever the relation holds.

How each provider reads the rows:

- On PostgreSQL the statement reads each related row once, where it reads the pairs:
  - A has-many's pairs are rows of the target's own table.
  - A many-to-many's, whose pairs are the junction's rows, and a belongs-to's, whose pair is the owner's own row, join the row each pair names to name it by the row's key and hold it to the visible rows, and read its columns there.
- On SQLite every relation's expansion reads the pairs by the relation's index and then the one row each kept pair's key names.

The related rows' columns, computed columns among them, read the target's table as its own statements do ([reserved column names](../reference/providers.md#reserved-column-names)).

Where an index orders each owner's pairs by the related key in code-point order, the owner's read stops there, and an owner with a million pairs costs what one with the cap does. So index the foreign key or the pair table's owner columns, then the related key, a string key's column in the code-point collation on PostgreSQL ([index and query design](../operations/indexes.md)).

A target row several owners name (a many-to-many's shared target, a belongs-to's parent) comes back once per owner and is carried once, all within the page's `MaxExpandRows`.

## Expand paths

A list asks for rows more than one hop away by a path, `expand=commands.receipts`, where its resource declares `quarry.ExpandDepth(n)`: the most relations a path names, from 1 (the default, `quarry.DefaultExpandDepth`: no paths) to `filtersql.MaxIncludes` (3). Each relation on a path is `Expandable()` on the resource the one before it reaches; only the list's resource declares the depth. A path may return to a resource (`commands.device`).

```go
devices := quarry.MustDefine[Device]("devices", quarry.TenantColumn("tenant_id"), quarry.ExpandDepth(2))

quarry.Related(devices, "commands", quarry.HasMany(commands, "device_id", quarry.Expandable())),
quarry.Related(commands, "receipts", quarry.HasMany(receipts, "command_id", quarry.Expandable())),
```

```
GET /devices?expand=commands.receipts&fields[commands.receipts]=ok
```

A path expands every relation it runs through, so this request carries `commands` too. The answer stays flat: each path is a key of `_relations`, `_truncated` and `_expanded` beside the relations, with its own mask `fields[<path>]`, and its owners are named as `_expanded` names the rows of the path one relation shorter.

```json
{
  "items": [{"id": "d1"}],
  "page_info": {"has_next_page": false, "has_prev_page": false},
  "_relations": {"commands": {"d1": ["c1", "c2"]}, "commands.receipts": {"c1": ["r1", "r2"]}},
  "_expanded": {
    "commands": {"c1": {"id": "c1", "device_id": "d1"}, "c2": {"id": "c2", "device_id": "d1"}},
    "commands.receipts": {"r1": {"ok": true}, "r2": {"ok": false}}
  }
}
```

**Bounds.** Paths and relations share the bounds of an expansion:

- Each relation a path runs through counts once toward `filtersql.MaxIncludes` (3) with the includes: `commands.receipts` is two of the three.
- `MaxExpandRows` is shared evenly among them.
  - A path's owners are the rows the path before it carries, so what a to-many relation's share leaves each owner is split with the to-many relations after it. With `h` to-many relations from it to the end of its longest path, an owner carries at most the `h`th root of that, and never more than the relation's `ExpandLimit`.
  - A belongs-to splits nothing.
  - A page too large to carry one row per owner of every path is E2067 on `page_size`.
- At the default page of 50 rows, `commands.receipts` gives 250 rows to each of its two expansions: a device carries at most 2 commands (the square root of 250/50) and a command at most 2 receipts. `page_size=10` gives 5 of each.
- Each owner's rows are the first in key order, and an owner cut there is named in `_truncated[<path>]`.

**Reads.** Each path is one statement, run after the path before it, and every hop shows only the rows visible to the request, as the first does. Without `OneSnapshot()` a write between two statements can show in the later one; each path's keys and rows still come from one snapshot. No hop takes a filter, sort or limit of the request's.

**Governed lists.** Each hop holds to the tenant of the row it starts from. A path that runs through rows of a resource with no tenant column into a tenant-scoped relation is E2083 on a list spanning tenants, since the shared row names no tenant to hold the next rows to. A list in one tenant expands it.

**Gets.** A get of one row names a path's owners beside the row's own keys: `_path_relations` (path, then owner, then keys) and `_path_truncated` (path, then owners), `Row.PathRelations` and `Row.PathTruncated` in Go. A get of several rows answers as a page does.

**Refusals.** Where the resource offers no paths, a dotted name is no field (E2071). Where it does, a first name that is no field is E2071, and any later name that is no expandable relation, or a path longer than the depth, is E2083.

The schema document states `list.expand_depth` and `list.expand_paths`, each path's relation kind, target and `expand_limit`, and the OpenAPI document's `expand` names them. Go reads a path's rows by its name, `quarry.ExpandedRows[Receipt](page, "commands.receipts")`, and `quarrygen` catalogs compose one as `devicesq.Commands.Then(commandsq.Receipts)`.

## Facet by related keys

Declare `Facetable()` on a has-many or many-to-many and `facets=tags` counts the matched rows per visible related key — distinct owners per key, the related rows scoped as includes and filters are.

- A facetable relation correlates on the owner's key, which it counts, and a related key of several columns is its bucket's text (`["1","a"]`).
- Text keys are grouped by code point, as includes name them, whatever the junction column's type or collation: a case-insensitive column's `Red` and `red` are two buckets, a citext column's as much as a NOCASE or nondeterministic-collation one's.
- A belongs-to facets through its foreign-key column instead.

## Target keys compared case-insensitively

A target's key column may compare case-insensitively: citext or a nondeterministic ICU collation on PostgreSQL, NOCASE on SQLite, `CITEXT` or the collation `und-u-ks-level2` on CockroachDB. `"ABC"` then names the row `abc`.

- Includes and expansions, a belongs-to's expansion among them, name each related row by the row's own key, `abc`, however the pair table spells it, and each row once an owner.
- Membership writes store the row's own key ([change membership](#change-membership)).

A pair table written outside quarry, or by an earlier version, can hold other spellings, and its column decides whether a spelling joins its row and how the cap counts two spellings of one row under one owner:

| Pair table's target column | A spelling joins its row | Two spellings of one row, one owner |
|---|---|---|
| SQLite, any, under a NOCASE key | Yes | One place of the cap |
| PostgreSQL citext, under a citext key | Yes | One place of the cap |
| PostgreSQL text, under a citext key | No: PostgreSQL compares citext with text as text | No spelling but the row's joins |
| PostgreSQL, the key's nondeterministic collation | Yes | A place of the cap each |
| CockroachDB `CITEXT`, under a `CITEXT` key | Yes | One place of the cap |
| CockroachDB, the key's collation (`STRING COLLATE "und-u-ks-level2"`) | Yes | A place of the cap each |
| CockroachDB `STRING`, under a `CITEXT` key | No: quarry reads the `CITEXT` key as a `STRING` where it meets the pair table, as PostgreSQL compares citext with text | No spelling but the row's joins |

Where each spelling takes a place, the owner's spellings past the first fill places its other rows would take. The owner carries fewer rows than the cap and, when a pair lies past the cap, is named in `_truncated`. No row is named twice.

Give the pair table's target column the target key's comparison (citext with citext, the key's own collation), with a unique index on the owner and target columns. The index then refuses a second spelling of a row under one owner, since a unique index compares as its column does.

- On SQLite, a pair that spells its row's key otherwise than the row does is checked against the owner's other pairs, so an owner whose L pairs are all misspelled reads O(L²) pairs; pairs spelled as their rows cost nothing more.
- Facets bucket the pairs by the pair table's spelling, by code point ([facet by related keys](#facet-by-related-keys)), so the `ABC` and `abc` pairs of one row are two buckets.

## Change membership

Declare `Writable()` on a many-to-many and a patch changes its membership with target keys:

- A merge patch `{"tags": ["red", "blue"]}` replaces the set.
- `{"tags": []}` or `{"tags": null}` clears it.
- A JSON Patch `add` / `remove` on `/tags` with a list of at least one key adds or removes keys.

How keys are read:

- A key is never null (E2118), and an integer key above int64 is E2077 on every provider before any pair changes ([integer storage](../reference/providers.md#integer-storage)). The parser decides each operation's value, so a membership change it accepts always renders.
- Keys travel as the target's key does: a target key tagged `json:",string"` takes them as JSON strings (`{"tags":["5"]}`), as responses write it and the relation's filter shorthands take it, and the schema document marks the path `"wire": "string"` ([quoted values](../reference/struct-tags.md#quoted-values)).
- A target key of several columns is an array of a value per column, in key order (`{"stock":[[1,"a"],[2,"b"]]}`), each value taking its column's type and wire form. The schema document lists the columns in the path's `key`.

How the write runs:

- `Update` runs the owner statement, then the membership statements for the keys it returned, in one transaction.
- A change of a row's memberships is a write of the row ([membership writes](updates.md#membership-writes)):
  - One whose memberships the patch moves, its columns written or not, is reported `Changed` and stamped and counted as a column write stamps and counts it (`UpdatedAt`, `VersionColumn`, the call's `Stamp` and `Increment`).
  - One whose memberships stay (an add of a held key, a remove of an absent one) is left as it was.
- Pairs are made only with targets the request may relate — live, in the tenant, or admitted by the target's policy — by selecting the owner and target rows rather than binding raw keys. A replace or remove reaches only pairs to such targets, so pairs the request cannot see stay.

A key names its target row as the target's key column compares it. Under a case-insensitive key (citext, NOCASE, a nondeterministic collation):

- `"ABC"` names the row `abc`.
- An add or a replace writes the pair with the row's own key, `abc`.
- A remove or a replace's removal reaches the pairs that join the rows the keys name, as a read joins them, whatever the pair table's own column compares.

A key no visible row has pairs nothing.

quarrysql's `Example_updateMembership` adds the tags red, blue (deleted) and green (another tenant's) to a device of tenant t1; the statement pairs the device with red alone:

<!-- output of quarrysql.Example_updateMembership -->
```text
pairs written: 1
d1 red t1
```

The owner keys and the target keys each bind as one array parameter, and keys of several columns as one row-value set (`(a, b) IN (SELECT …)`, [keys](keys.md)), so a statement's parameter count is the same for one key as for a thousand:

- On PostgreSQL, `= ANY($n)`, each key the text a filter's `$eq` binds it as.
- On SQLite, `IN (SELECT +value FROM json_each(?n))`, each key read as an expression of no affinity, as a bound parameter is, so the column's affinity applies to it and an integer key a TEXT column holds is found.

One operation names at most `PatchSchema.MaxRelationValues` keys (1000 by default, E2119 beyond, repeats counted once).

A has-many is never written through its parent (that would insert or delete child rows); a belongs-to is written through its foreign-key column like any other column. A writable pair table's tenant comes from the owner or the target.

See [pair tables](pair-tables.md), [query options](lists.md#configuration), [patch compilation](../reference/patch-sql.md), and [integration responsibilities](integrate.md).

## Relation scope

Every statement that reaches related rows takes one `filtersql.RelationScope` through its builder's one option (`WithRelationScope`, `ListRelationScope`, `WithFacetRelationScope`, `WithIncludeRelationScope`), so a page, its count, facets and includes reach the same rows:

| Builder | Option |
|---|---|
| `NewSQLBuilder` | `WithRelationScope(s)` |
| `ListQuery.Build` | `ListRelationScope(s)` |
| `BuildFacetQuery` | `WithFacetRelationScope(s)` |
| `BuildIncludeQuery` | `WithIncludeRelationScope(s)` |

`quarryplan.List` builds it from `quarry.Scope`: `Tenant` from `Scope.Tenant`, `RowTenant` from the resource's tenant column under `Scope.Governance`, `Related` from `Scope.Related`.

| Field | Type | Default | Meaning |
|---|---|---|---|
| `Tenant` | any | nil | The tenant every tenant-scoped relation is bound to, in its tenant column's type; nil or an empty string of any string type binds none, as `BuildBaseConstraints` reads them, so a missing header that reads as `""` fails closed (`ErrRelationTenantRequired`) instead of matching rows stored under the empty tenant |
| `RowTenant` | string | "" | Hold each tenant-scoped related row to the tenant of the owner row it hangs from, this column of the owner's table, for rows of several tenants ([governed lists](relations.md#governed-lists)); excludes `Tenant` and `Unscoped` |
| `Unscoped` | bool | false | Reach tenant-scoped relations without a tenant predicate — platform tooling only |
| `Related` | `map[string]*PolicyConstraints` | nil | The server's policy for each policy-scoped relation's target table, by table; a predicate on one without it is `ErrRelatedPolicyRequired` |
| `Now` | `time.Time` | zero | The instant `Related`'s relative tokens resolve against, the request's (`quarryplan.List` sets it); zero is the list's own instant in `ListQuery.Build`, one wall-clock reading per statement in the other builders |

The zero value scopes no tenant, nor does an empty `Tenant`: a relation declaring a tenant column fails closed.

`SQLBuilderOption`s for `NewSQLBuilder`:

| Option | Type | Default | Description |
|--------|------|---------|-------------|
| `WithStartParam(n)` | int | `0` | First placeholder is `n+1` (e.g. after an UPDATE's SET arguments); negative is an error from `Build` |
| `WithRelationScope(s)` | `RelationScope` | none | How the filter reaches related rows ([relation scope](#relation-scope)) |

Facet, include, and flat-query options:

| Option | Type | Default | Description |
|---|---|---|---|
| `WithFacetRelationScope(s)` | `RelationScope` | none | How relation facets reach related rows; a `RowTenant` is projected beside the owner's keys. Each relation facet joins its junction on its own relation's owner key (`RelationSchema.OwnerKey`), each distinct key projected once |
| `WithFacetFrom(from)` | string | the schema's table | The facets' base rows: an aliased table or a join whose columns the filter and the fields name. A relation facet still reads the owner's key as `Name.<pk>` |
| `WithIncludeRelationScope(s)` | `RelationScope` | none | How the include reads related rows; a `RowTenant` joins the owner's table, which `WithIncludeOwner` names |
| `WithIncludeOwner(owner)` | `*ResourceSchema` | none | The owner's schema, whose table a `RowTenant` reads |
| `WithMaxIncludePerRelation(n)` | int | `100` | Targets per owner, distinct keys capped in SQL. The cap must leave room for the truncation sentinel |
| `QueryParamAccept(names...)` | `...string` | none | Parameters the endpoint reads itself; left alone like the list parameters. `NewQueryParamParser` refuses a name that is a list parameter or a flat filter on a request field, suffix forms included (`filter.CheckAcceptedParam`): the parser would skip that filter |
| `QueryParamFieldsOnly()` | — | off | Read every parameter as a field filter, for values that hold nothing else: the list parameters (`Param*`) are not skipped, so a field named like one is filtered on, and any other name that is no filterable field is E2071 |
| `QueryParamConfig(cfg)` | `*core.ParserConfig` | `core.DefaultConfig()` | Limits and value configuration for flat filters |
| `ListQuery.WithFilterConfig(cfg)` | `*core.ParserConfig` | default parser config | Configure JSON filter parsing before using the builder |
| `ListQuery.WithSearchSchema(schema)` | `*SearchSchema` | nil | Supply searchable fields for `ListSearch`; `quarryplan.ListQuery` does this automatically |

A relation that declares a `tenant_col` fails the build unless a tenant is bound or an unscoped option is given — junction rows of other tenants never match.

A flat parameter that is neither a list parameter (`filter.Param*`), an accepted name nor a filterable field is E2071 on every entry point — `Table.ParseList` (`AcceptParams`), `Table.ParseRequestFilter` and `filter.NewQueryParamParser` (`QueryParamAccept`) — so a misspelt filter cannot return every row.

`filtersql.Postgres`, `filtersql.Cockroach` and `filtersql.SQLite` return the dialects, `filtersql.KindOf` tells one from another, and the set is sealed: `filtersql.Dialect` has unexported methods, so no type outside the module implements it of its own.

- A resource compiles for its provider's dialect, which the provider package sets (`quarrypgx`'s from its `Collation` and `ContainmentMaxValues` options); the filter builders take one directly.
- A type that embeds one of the three to override a method is not a dialect quarry supports, whatever it compiles to. The built-in methods call their own receiver's, so a statement quotes identifiers and binds values as the embedded dialect does whatever the outer type declares.
- Application SQL that differs between databases switches on `filtersql.KindOf`, as the computed-column example above does.

Every dialect-specific choice is a method of the dialect, never a test of which dialect it is:

- `filtersql.Dialect`'s for filters, lists, facets and includes, and `StoresAsText` for what a row scan decodes.
- The SQL a write renders is a method of each dialect that `patch.BuildPatchSQL`, the relation renderers and the providers' inserts reach through the `filtersql.Dialect` they are given. That is an internal contract (`internal/sqlwrite`) rather than a part of `filtersql.Dialect`, and a dialect that does not implement it renders no write.
- A type that embeds one of the three has `filtersql.Dialect`'s methods alone, so `patch.BuildPatchSQL` and the relation renderers refuse it.

A new SQL provider is:

- One type in `filter/filtersql` implementing `filtersql.Dialect` and that write contract, over a type of `internal/dialect` that gives its name, placeholders, identifier quoting and parameter limit.
- A provider package that sends the statements the SQL executor (`internal/sqlexec`) compiles and holds its transactions.

PostgreSQL dialect:

| Field | Type | Default | Description |
|---|---|---|---|
| `PostgresConfig.Collation` (a resource's: `quarrypgx.Collation`) | `filtersql.PostgresCollation` | `CollationPgCUTF8` | Code-point collation for string sorts, keyset seeks and string ranges: `CollationPgCUTF8` (`pg_c_utf8`, PostgreSQL 17+) or `CollationC` (`"C"`, PostgreSQL 14–16). Both order by code point; index the sorted columns with the same collation |
| `PostgresConfig.ContainmentMaxValues` (a resource's: `quarrypgx.ContainmentMaxValues`) | int | `0` (`DefaultContainmentMaxValues`, 256) | Largest `$in` set a jsonb path compares by containment, one GIN probe per member; a larger set joins its members unnested. Negative compares no set by containment (`$eq` still does) |
