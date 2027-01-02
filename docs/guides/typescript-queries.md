# Query with the TypeScript SDK

How to build a filter and a sort with the [TypeScript SDK](../../sdk/ts/README.md), have the compiler refuse what the server would, count facets, and send a filter too long for a URL.

## Filtering

```typescript
import { and, filter, not, or } from "@ashtonian/quarry";

// Gold-tier books and games titled "The …", or anything under 5.
const expr = or<Product>(
  filter<Product>()
    .where("category", { $in: ["books", "games"] })
    .where("name", { $like: "The %" })          // % any run, _ one character, \ escapes
    .where("labels", { $contains: { tier: "gold" } }), // JSON document containment
  { price: { $lt: 5 } },
);
const inRange = filter<Product>().where("price", { $gte: 1 }).where("price", { $lte: 5 }).build();
// { price: { $gte: 1, $lte: 5 } }
const notArchived = and<Product>(inRange, not<Product>({ category: "archive" }));
```

### Builders and combinators

`filter<T>()` builds a conjunction of field conditions:

- It is immutable: each `where` returns a new builder, and copies its operand's plain data (objects, arrays, Dates), and `build()` returns a copy, so changing a value after passing it, or the expression `build()` returned, changes no builder.
- An operand that is not plain data, such as a class instance with a `toJSON`, is kept as the caller's value.
- A second `where` on a field merges its operators into the first; an operator the field already has, or a second condition beside a bare value, throws `RangeError`, so no call drops a condition already added.

`and(...)`, `or(...)` and `not(...)` take expressions or builders and return expressions, as the Go client's `And`, `Or` and `Not` do:

- Empty expressions match every row (`and()` is `{}`, an `or` holding one is `{}`).
- Nested groups of the same kind flatten.
- `or()` of nothing and `not({})`, which would match no row, throw `RangeError`.

### Operator semantics

Operator semantics are the server's:

- Equality and ordering are case-sensitive (strings order by code point).
- `$contains` is a literal substring on strings, document containment on JSON fields and element containment on arrays.
- `$has_key` tests a JSON document for a top-level key (jsonb `?`).
- Declared JSON paths are fields named `document.member`.
- A predicate on a missing (NULL) value never matches, so `$ne` / `$nin` / `$not` exclude it.
- A plain object on a JSON field is document equality, unless it holds an operator or only `$` members: the server reads that object as operators, so compare such a document with `$eq`.

With a row type, `filter<T>()` takes any member with any operator, and a list sorts by, includes, counts and masks any name. [Typed resources](#typed-resources) narrow each to what the server takes.

## Typed resources

A resource's schema document says what the server takes: each filter field's `operators`, the sortable fields, the includable and facetable relations and fields, the field mask's names, and the members a create and a replace body write. A generated SDK declares that per resource as a type extending `ResourceCapabilities`, and the same builders, combinators, list options and write bodies, given the declaration where they take the row type, compile only what it declares:

```typescript
import { createClient, type FieldCapability, filter, type ResourceCapabilities, sort, type WriteCapability } from "@ashtonian/quarry";

interface Reviews extends ResourceCapabilities {
  filter: {
    id: FieldCapability<string, "eq" | "in">;
    stars: FieldCapability<number, "eq" | "gte" | "lte">;
  };
  sort: never;
  include: never;
  facet: never;
  mask: "id" | "stars";
  expand: never;
}

interface Products extends ResourceCapabilities {
  filter: {
    name: FieldCapability<string, "eq" | "ne" | "like" | "in">;
    category: FieldCapability<"books" | "games", "eq" | "in">;
    price: FieldCapability<number, "gt" | "gte" | "lt" | "lte">;
    labels: FieldCapability<Record<string, string>, "eq" | "contains" | "has_key">;
    reviews: FieldCapability<string, "some" | "none", Reviews>;
  };
  sort: "name" | "price";
  include: "reviews";
  facet: "category";
  mask: "id" | "name" | "price" | "category" | "labels";
  expand: "reviews";
  create: {
    fields: {
      id: WriteCapability<string, true>;
      name: WriteCapability<string, true>;
      category: WriteCapability<"books" | "games", true>;
      price: WriteCapability<number, true>;
      labels: WriteCapability<Record<string, string>>;
      reviews: WriteCapability<string[]>;
    };
    refused: never;
  };
  replace: {
    fields: {
      name: WriteCapability<string, true>;
      category: WriteCapability<"books" | "games", true>;
      price: WriteCapability<number, true>;
      labels: WriteCapability<Record<string, string>>;
      reviews: WriteCapability<string[]>;
    };
    refused: never;
    held: "id";
  };
}

const products = client.resource<Product, string, Products>("products");

const page = await products.list({
  filter: filter<Products>()
    .where("category", { $in: ["books", "games"] })
    .where("reviews", { $some: { stars: { $gte: 4 } } })
    .build(),
  sort: "-price",
  include: ["reviews"],
  facets: ["category"],
  fields: ["id", "name", "price"],
  expand: ["reviews"],
  expandFields: { reviews: ["id", "stars"] },
});

await products.create({ id: "p20", name: "Atlas", category: "books", price: 12, reviews: ["r1"] });

// None of these compiles:
products.list({ filter: { price: 10 } });                 // price declares no eq, so no bare value
products.list({ filter: { name: { $gt: "m" } } });        // name declares no gt
products.list({ filter: { labels: { tier: "gold", $has_key: "env" } } }); // a document member beside an operator
products.list({ sort: "name,-price" });                   // a comma list: write sort<Products>().asc("name").desc("price")
products.list({ include: ["category"] });                 // category is no includable relation
products.list({ expand: ["category"] });                  // category is no expandable relation
products.list({ expand: ["reviews"], expandFields: { reviews: ["name"] } }); // name is no field Reviews masks
products.facets(["name"]);                                 // name is not facetable
products.create({ name: "Atlas", category: "books", price: 12 }); // id is required
products.create({ id: "p20", name: "Atlas", category: "toys", price: 12 }); // toys is no category
products.replace("p20", { id: "p20", name: "Atlas", category: "books" }); // price is required
```

### What a declaration types

`client.resource<T, K, C>(path)` takes the declaration as `C`: it types the options of `list`, `listAll` and `get`, the fields and options of `facets`, and the bodies of `create`, `createMany` and `replace` (`CreateInput<C, T>`, `ReplaceInput<C, T>`), while `T` still types the items a page carries, the rows and the patches. Without `C` a handle is its row type's, and every untyped call compiles as it does without declarations.

The type parameter `X` of `filter`, `sort`, `and`, `or`, `not`, `Filterable`, `FilterExpression`, `ListOptions`, `FacetOptions` and `SortField` is a row type or a declaration: a type that extends `ResourceCapabilities` is a declaration, any other type (`any` included) a row type.

| Declaration member | Schema document | What it types |
|---|---|---|
| `filter` | `filter.fields`, each entry's `operators` | The fields a filter names and each one's condition |
| `sort` | `sort.fields` | `SortField.field`, `sort<X>().asc` / `desc`, a sort string's term |
| `include` | the `includable` fields | `ListOptions.include` |
| `facet` | the `facetable` fields | `ListOptions.facets`, `facets(fields)` |
| `mask` | `mask.fields` | `ListOptions.fields`, and on the target's declaration the names of an expanded relation's `ListOptions.expandFields` |
| `expand` | the `expandable` relations and the `list.expand_paths` | `ListOptions.expand` and the relations of `ListOptions.expandFields` (`ExpandableField<X>`, `ExpandFields<X>`) |
| `create` | the `create` section: its `fields`, each with `required`, and `refused` | The body of `create` and `createMany` (`CreateInput<X, T>`) |
| `replace` | the `replace` section: its `fields`, `refused` and `held` | The body of `replace` (`ReplaceInput<X, T>`) |

Each of `sort`, `include`, `facet`, `mask` and `expand` is a union of names, `never` for none. A member a declaration leaves out keeps the base's `string`, which takes any name, and a declaration without `create` or `replace` creates any part of a row (`Partial<T>`) and replaces with the row type, so a declaration states all eight.

### Declaring filter fields

`filter` is a type literal (`{ … }`, not an interface, which has no index signature to extend the base's with) of `FieldCapability<V, Op, N>` by field name:

- `V` the value its operands take.
- `Op` the union of its operators.
- `N` what its `$some`, `$none`, `$is` and `$is_not` filter. A relation's `N` is its target's declaration, a JSON array of documents' a type literal of `FieldCapability` by element path (the document's `elements`); without `N` those operators take what they take on a row type's member (`ElementCondition<E>` on a scalar array).

### Declaring create and replace bodies

`create` and `replace` are the document's sections of the same names:

- `fields` is a type literal of `WriteCapability<V, R>` by member: `V` the value the body gives it (with `null` for a `nullable` member, a relation's keys for a relation), and `R` `true` when the body must name it (`required`), `false` by default.
- `refused` is the union of the members a response carries that the body may not name (E2091), `never` for none, and the replace section's `held` those it compares with the stored value (E2092 for another), typed as `T` carries them.

A create body then takes each required member, each other member of `fields` optionally (left out, it takes its default or NULL) and no refused one; a replace body the same, each held member optionally, so the row a get read replaces it when its members agree with the declaration. An object literal naming a member the section does not list does not compile, as it would be E2076.

### Typed filters and sorts

A typed filter takes:

- only declared fields, at every level of `$and`, `$or` and `$not`, which take the same typed expression;
- a bare value, which is `$eq`, only on a field that declares `eq`;
- an operator object holding only the field's declared operators, each with the operand it takes on a row type's member (`$in` a list of `V`, `$like` a string, `$exists` a boolean);
- on a JSON field, a bare document without `$` members; a document holding them is compared with `{ $eq: doc }`;
- under `$some`, `$none`, `$every`, `$is` and `$is_not`, the typed filter of `N`.

A typed sort string is one term, `"price"` or `"-price"`, or the text of a `sort<X>()` builder for the same declaration (`sort<Products>().desc("price").asc("name").toString()`). A comma list written by hand has no type that checks its terms, so it compiles only for a row type; write it as sort fields or with `sort<X>()`.

`ExpandableField<X>` and `ExpandFields<X>`, the types of `ListOptions.expand` and `ListOptions.expandFields`, are the relations a declaration expands and, by relation, the field mask of its expanded rows (`fields[rel]`), each name one its target's declaration masks; a relation's target is the `N` its filter field declares.

### Generic code over declarations

Code generic over `X` cannot tell whether `X` is a declaration, so the types it derives stay unresolved there. A `FilterExpression<X>` parameter still takes an object literal at each call, and `filter<X>().where(field, value)` takes a `field` of `K extends FilterField<X>` and a `value` of `FilterValue<X, K>`:

```typescript
function byField<X, K extends FilterField<X>>(field: K, value: FilterValue<X, K>): FilterExpression<X> {
  return filter<X>().where(field, value).build();
}
```

A value typed from a row type, `T[K]` with `K extends keyof T & string`, is not a `FilterValue<T, K>` in generic code and does not compile as `where`'s operand: type it `FilterValue<T, K>`, as above.

### Checking and regenerating declarations

The declarations check object literals as TypeScript checks any: an operator object or document held in a variable of a wider type (`Record<string, unknown>`) is checked by that type alone.

A declaration states the schema document it was generated from; the server validates every request against the document it serves now, and `validateBeforeSend` checks that one before sending. Regenerate the declarations when the server's grammar changes.

`src/filter/capabilities.test.ts` holds this package's fixture declarations to the recorded schema documents, every name list and relation target, and validates each name they type a mask or an expansion by against those documents, so its typed tests fail when the server's capabilities move.

## Facets

```typescript
const counts = await products.facets(["category"], { filter: { price: { $lt: 20 } } });
// { category: [{ key: "books", count: 89 }, …] }

const page = await products.list({ filter: { price: { $lt: 20 } }, facets: ["category"] });
// page.facets: the same counts beside every page of the list
```

`facets` sends a list for no rows (`page_size=0`): the list route counts the whole match and reads no page. It takes the transports `list` does, by `maxURLLength` and by `method`.

## Large filters

A filter travels in the list URL, and the proxies, CDNs and load balancers in front of a server cap URL length, commonly at 8 or 16 KB. A filter by a large set of keys passes that cap long before the server's own limits.

The same list request can instead travel as a JSON body, in a `POST` to the collection's `/query` or in a [`QUERY`](../reference/http-requests.md#http-query) of the collection itself. Go `exchange.Routes` serves both beside the list route (`Table.ParseListRequest`); `POST /{resource}` is the create route.

The client sends a list as a `GET` while its URL is at most 8,000 characters, under the 8 KB cap, and past that as a `POST` body. `maxURLLength` moves the bound and `listBodyMethod` picks the method. An application that serves its list route by hand and routes no body answers 404 or 405: set `maxURLLength` to `Infinity` for it, which keeps every list a `GET`.

```typescript
// Every list whose URL would pass 2000 characters is sent as a QUERY's body.
const client = createClient({ baseURL: "https://api.example.com", maxURLLength: 2000, listBodyMethod: "QUERY" });
const products = client.resource<Product>("products");

const page = await products.list({ filter: { id: { $in: ids } }, pageSize: 100 });

// Or choose the transport per call, whatever maxURLLength says.
const viaPost = await products.list({ filter: { id: { $in: ids } } }, { method: "POST" });
```

A list POST, a page walk's and `facets`' included, follows a 307 or 308 on the same origin with its original body. A 301, 302 or 303 could turn the request into a GET and lose the filter, so the call fails ([redirects](../operations/typescript-sdk.md#redirects)).

`QUERY` is safe and idempotent by its method, where a `POST` says nothing of being a read. It needs more of what lies between:

- **Browsers.** A page at another origin than the API's sends a `QUERY` only once a preflight allows it: the server's answer must name `QUERY` in `Access-Control-Allow-Methods`, and `Content-Type` and any credential header (`Authorization`) in `Access-Control-Allow-Headers`. Otherwise the call rejects with the `TypeError` `fetch` throws ([an example policy](../reference/http-requests.md#http-query)). The `POST` needs `Content-Type` allowed, for its JSON, but no method.
- **Proxies.** A proxy, gateway or CDN may refuse a method it does not know. Try it on your deployment first.

A refused list is the call's error on every transport, a 405 or 501 of a `QUERY` included: the client does not send it again by another method.

`listAll` and `facets` take the same option, and a walk follows cursors on each transport: a cursor from one continues on another. `patchMany` always sends its ids in the `PATCH` URL, past `maxURLLength` or not: the batch route has no body form for its keys.
