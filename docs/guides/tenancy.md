# Tenancy

A resource declares whose rows it holds, and so what a scope's tenant (`Scope.Tenant`) does to them. The schema document names the declaration as `tenancy` (`quarry.Tenancy`):

| Declaration | `tenancy` | A scope naming a tenant | A scope naming none |
|---|---|---|---|
| `quarry.TenantColumn(c)` | `tenant` (`quarry.TenancyTenant`) | Reaches the tenant's rows alone, and a create stamps the tenant | `ErrTenantRequired`, unless `Scope.Governance` (a list's) replaces the floor |
| `quarry.Global()` | `global` (`quarry.TenancyGlobal`) | Reaches every row; the tenant binds where the resource's relations reach tenant columns ([Tenant key](relations.md#tenant-key)) | Reaches every row |
| neither | `none` (`quarry.TenancyNone`) | `quarry.ErrTenantUnbound`, unless `Scope.Governance` (a list's) holds the rows | Reaches every row |

`ErrTenantUnbound` refuses every verb and builder before any statement is built: a resource that leaves out `TenantColumn` would otherwise drop the tenant and reach every tenant's rows. It is the server's mistake, coded 500 E2122 with the catalog message alone ([HTTP and errors](../reference/error-codes.md)).

A single-tenant application passes no tenant and declares neither; a shared table in a multi-tenant one, such as a catalog every tenant reads, declares `Global()`, and its relations to tenant-scoped resources are held to the request's tenant. `Define` refuses `Global()` with `TenantColumn`.

```go
products := quarry.MustDefine[Product]("products", quarry.Global())
stock := quarry.MustDefine[Stock]("stock", quarry.TenantColumn("tenant_id"))
model := quarry.MustModel(quarry.Related(products, "stock", quarry.HasMany(stock, "product_id", quarry.Indexed())))
// Under Scope{Tenant: "a"}, products lists every product, and {"stock":{"$some":{…}}} reads tenant a's stock alone.
```

A multi-tenant application makes the declaration mandatory by opening its provider with `RequireTenancy()` (`quarrysql`, `quarrypgx` and `quarrycrdb` each have it).

- `Definition.Bind`, `Model.Bind` and `New` then refuse a resource that declares neither, with `quarry.ErrTenancyUndeclared` naming its table, so a resource that leaves out `TenantColumn` fails startup rather than its first scoped request.
- Without the option a resource may declare neither, as a single-tenant application's do, and a scope naming a tenant on one still meets `ErrTenantUnbound`.
- The option is the code's, not a `Config` key: whether the application holds several tenants' rows is the application's to declare, not a deployment's to turn off.

```go
p, err := quarrypgx.Open(ctx, cfg, quarrypgx.RequireTenancy())
// quarry.New[Note](p, "notes") is refused: quarry: notes: declares neither TenantColumn nor Global, and the provider requires tenancy.
```

A scope's tenant is never dropped. Each resource declares whose rows it holds, and the schema document states the declaration as `tenancy` ([tenancy](tenancy.md)). Each declaration answers each scope one way, on every verb and builder, before any statement runs:

| Resource | Scope names a tenant | Scope names none |
|---|---|---|
| `TenantColumn(c)` (`tenant`) | Held to the tenant | `ErrTenantRequired`, unless `Scope.Governance` |
| `Global()` (`global`) | Every row; the tenant binds where relations reach tenant columns | Every row |
| Neither (`none`) | `ErrTenantUnbound` (500 E2122), unless `Scope.Governance` | Every row |

A single-tenant application passes no tenant and declares neither. A multi-tenant one declares every resource, so one that leaves out `TenantColumn` fails its first scoped request instead of reaching every tenant's rows. Opened with `RequireTenancy()`, which each provider package has, its provider fails that resource at startup instead: `Bind`, `Model.Bind` and `New` refuse a resource that declares neither (`ErrTenancyUndeclared`).
