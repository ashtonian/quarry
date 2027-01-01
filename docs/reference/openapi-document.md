# The OpenAPI document

What the document `quarryopenapi.Build` returns says about a server's routes: each operation's parameters, bodies, answers and refusals, the components it names, how application types become components, and where it says less than the server does. Read it to generate a client from the document, to validate exchanges against it, or to explain a generated type.

- **Building and serving the document** is in [`quarryopenapi`](../../quarryopenapi/README.md).
- **The routes it describes** are in [HTTP routes](http-routes.md), and the native schema document in [schema routes](schema-routes.md).

## What the document describes

The default OpenAPI 3.1.1 document declares `QUERY` in `x-oai-additionalOperations.QUERY`. Call `Document.UseOpenAPI32` before serving to emit the native `query` field in OpenAPI 3.2.0 and serve it with `Content-Type: application/vnd.oai.openapi+json;version=3.2`. Both use the same list body and page schemas as POST and GET. Generators that ignore extensions can still use `POST {collection}/query`.

- **Operations.** One per route, tagged with the resource's table. Operation IDs are the verb and the resource's name: `listProduct`, `httpQueryProduct`, `queryProduct`, `getProduct`, `createProduct`, `replaceProduct`, `updateProduct`, `updateManyProduct`, `deleteProduct`, `deleteManyProduct`, `restoreProduct`, and `listSchemas`, `getSchema`.
- **Parameters.** An item route's key columns as path parameters, in key order. A create's `on_conflict` (an enum of `$key` and the declared unique constraints) and `resolution`; a batch's `id[]`. `Prefer` on every route. `If-None-Match` on a get and a list, and `If-Match` on a one-row route when the routes tag rows (`Route.Tagged`), required where the route requires a precondition (`Route.RequiresPrecondition`). Such a batch route requires an `If-Match` that is `*` alone, and such a create offers the same for a merge. A list's query:
  - `filter` (a JSON filter, `content: application/json` holding `<Name>Filter`).
  - Every flat filter parameter a field's declared operators give (`price_gte`, `category_in`, from `filter.FlatParam`).
  - `sort`, `cursor`, `page_size` (its default the resource's).
  - `include_total` (an enum of the schema document's `list.totals`, its description stating `list.totals_up_to` where the resource bounds a total's count).
  - `offset` (at most `list.max_offset`) where the resource offers offset paging.
  - `include_deleted` where the schema document keeps deleted rows (`list.deleted_rows`).
  - `facets`, `group_by`, `aggregate` (an enum of the fields' functions), `group_sort` and `group_limit` where a field is groupable or aggregatable, the first three stating `list.max_aggregated_rows`.
  - `fields`, and `include`/`expand` where the resource declares relations that take them (`expand` naming the paths of `list.expand_paths` too; an item's answer carries them in `_path_relations` and `_path_truncated`).
- **Bodies.**
  - A create takes `<Name>Create` or `<Name>CreateBatch` (at most the resource's `write.max_rows`).
  - A replace `<Name>Replace`, its held members admitted. It describes a replace under no policy: from a caller whose policy forbids a member it requires, the server takes a body without that member ([policies](../guides/policies.md#a-replace-under-a-policy)).
  - Each states the schema document's `create` or `replace` section: a member it requires among the object's `required`, its constraints (a fixed-size array's `exact_items` as both `minItems` and `maxItems` of an `array`, whatever its elements are) and its `default`, and a typed document's members as that section states them (`members`). It states them at any depth, through a list's `items` and a map's `additionalProperties`, each document type a component of its own ([application types](#application-types)).
  - An update `application/merge-patch+json` (`<Name>MergePatch`) or `application/json-patch+json` (`<Name>JSONPatch`, each operation on a path that takes it).
  - A query `<Name>ListBody`.
- **Answers.**
  - A page (`<Name>Page`: `items` of `<Name>Row`, `page_info` with its cursors, `total_count` and the flags `total_count_estimated` and `total_count_at_least`, `facets` keyed by facetable field, `groups` (the shared `RowGroups`) where a field is groupable or aggregatable, and `_relations` and `_expanded` where the resource's relations take includes and expansions).
  - A row.
  - `<Name>Created`, `<Name>Updated`, `<Name>Deleted`; a batch's `<Name>UpdatedBatch` and `<Name>DeletedBatch` with their `failed` entries, which require neither member, since `Prefer: return=minimal` leaves the rows out.
  - 204 and 304 where `Prefer: return=minimal` and `If-None-Match` give them.
  - `ETag`, `Location`, `Preference-Applied` and `Vary` where the route sends them.
- **Refusals.** Each status a route answers, from quarry's codes (`exchange.Status`) and the application's `Refusals`, is a component response named for the verb and status (`Create409`, `Get404`) that the routes of that verb share.
  - Its body is the shared `Problem` with `code` narrowed to the status's codes, which the response's description lists with their messages.
  - `Code` enumerates every quarry code.
  - A scope function's 401 E2139 and 403 E2140 are the application's to state with `Refusals`, the 401 with its `WWW-Authenticate`: the route table does not say what a scope function refuses.
  - A route that reads a body answers a body in another media type 415 E2123, whose response states the fields exchange lists the accepted types in: `Accept`, and `Accept-Patch` for a patch or `Accept-Post` for a create or a list query.
- **Failures.** Each operation also documents the failures a binding answers for it (`exchange.Failure`, `quarryhttp`'s `Fail`), in the same component responses. They are documented whatever the application's error handler does: one that answers such an error itself, in place of the binding, states its own answer with `Refusals`. The failures:
  - Every route 500 E2130.
  - A resource's routes, which wait on the database, 499 E2126, 504 E2127, 500 E2129 and 503 E2128, whose response states `Retry-After`.
  - A route that reads a body 400 E2125.
- **Components.**
  - Per resource: `<Name>` (the read shape, every member optional since a field mask may leave any out, with the `x-quarry` extension), `<Name>Row`, `<Name>Page`, `<Name>Filter`, `<Name>ListBody`, `<Name>Create`, `<Name>CreateBatch`, `<Name>Replace`, `<Name>MergePatch`, `<Name>JSONPatch`, `<Name>Created`, `<Name>Updated`, `<Name>Deleted`.
  - A relation's target not itself a part gets its read shape and filter, named for its table (`Suppliers`, `SuppliersFilter`).
  - Shared: `Problem`, `Code`, `Failure`, `PageInfo`, `FacetBucket`, `RowGroups`, `CreateIndexes`, `SchemaDocument`, `SchemaList`, and a component of each section type the schema document holds, named for its type in package `client` below `SchemaDocument` (`SchemaDocument.BodyFieldSchema`, `SchemaDocument.ValueSchema`). Each is described once and referred to wherever the document holds it, a typed document's `members`, `element` and `values` included, so a member is described at every depth. A generator names their types for them (`SchemaDocumentValueSchema`).
  - A component of each [application type](#application-types) the rows' documents hold.
- **Null.**
  - In an answer, a pointer, slice or map may be null unless its member's `omitempty` or `omitzero` leaves a nil out; that member is optional and never null.
  - The options differ, and the document follows `encoding/json`: `omitempty` leaves out every nil, and an empty slice or map too, while `omitzero` writes an empty one as `[]` or `{}` and asks the type's `IsZero` method where it has one.
  - In a body each of them may be null, since decoding reads null into it, and a merge patch keeps null for the members that take it.
- **`x-quarry`.** What JSON Schema cannot state about a resource rides on its read shape:
  - `resource` (the table).
  - `schema` (the path the schema routes serve its native document at).
  - `key` (the key's columns in path order).
  - `facetable` (the native document's facetable fields, none on a resource that serves no facets, as the list then takes no `facets` parameter).
  - `groupable` and `aggregates` (each aggregatable field's functions).
  - `searchable`.
  - `relations`, each with its `kind`, `target`, `includable`, `expandable` and `expand_limit`.

## Application types

A type a row's documents hold (a struct in a JSON column, a list or a map of them, and the types those hold) is described once and referred to with `$ref` wherever it is held, itself included. So a type that holds itself (`type Part struct { Parts []Part }`) is described at every depth. A generated client declares one type for it.

- **A component per use.** `Address` is the type as an answer writes it, `AddressCreate` as a create body gives it and `AddressReplace` as a replace body does.
  - They differ as the uses do: each body's requires the members its write requires and states their constraints and defaults, and takes null where decoding does.
  - A member a replace holds is the stored value, so it refers to `Address`.
  - A type has the component of each use it is in, whether or not they come out alike, so tagging a member never moves a client from one name to another.
- **Its name is the Go type's,** its first letter upper case, without its package. A generic instance's arguments follow it: `Page[billing.Note]` is `PageNote`, and `Pair[string, []Note]` `PairStringNote`.
- **Two names that meet are refused.** Where two types share a name (`billing.Address` and `shipping.Address`), or a type and a resource do (a type whose name is a mounted row's, which a document holds too), `Build` fails and names both.
  - Name one with `TypeName[billing.Address]("BillingAddress")`.
  - No package is prefixed for you: a prefix that appeared with the second `Address` would rename the first in every generated client.
  - A type claims all three names wherever it is used, so a new use of it never collides later.
- **Described where it is used** are:
  - A type without a name (a `struct { … }` in a field, or a generic instance of one).
  - A list, a map or an array, whose elements are described themselves.
  - A scalar.
  - A type that writes its own JSON, which is any JSON.
- **A list or a map that holds itself** (`type Tree map[string]Tree`) is a component. One of no name that holds itself has none to take, and `Build` asks for a `TypeName`, which makes a component of any of them.

A component's name changes when its Go type is renamed or its `TypeName` is, and by nothing else.

## Where the document says less than the server

- **JSON only.** The document describes the JSON encoding. A codec a binding adds (`quarryhttp.WithCodec`: MessagePack, CBOR) carries the same data model but is not described, and neither are [the forms of its own](http-encodings.md#values-in-an-encodings-own-form) it writes values in.
- **Problems are `application/json`,** quarry's `client.Error`, not RFC 9457 `application/problem+json`.
- **Path parameters are strings.** A key column's text, which the route parses as its column's type (`Table.ParseKey`); text the column cannot hold is a 404, as it names no row.
- **A byte field's length is its base64 text's.** `minlen` and `maxlen` count decoded bytes, which JSON Schema cannot, so the document states the lengths of the base64 text those many bytes have. Base64 spells one to three bytes in the same four characters, so a value up to two bytes outside a bound can satisfy the document; the server refuses it (E2077).
- **`page_size` has no maximum.** The server clamps a larger page size to the list's maximum (the resource's, or the one `exchange.WithListOptions` bounds it to) rather than refusing it, and the description says so. The default is the route's (`exchange.Route.PageSize`).
- **Read shapes require no member,** since a field mask may drop any.
- **A view resource is open.** Its filter, `sort`, `facets` and `fields` admit what a request's view may declare, which no static document can enumerate; its schema document (`getSchema`) states the view a request sees.
- **A decimal's digits.** A decimal is a JSON number or its text.
  - The document bounds a number by the field's `min` and `max` tags and by the range of its `numeric` tag, whichever is tighter; a tag whose range passes 308 digits before the point states no range, since a JSON reader refuses a longer number.
  - A text past a bound, and a number or a text with more digits after the point than the scale, the server refuses with E2077.
- **Filter semantics beyond shape.** The filter schema states each field's operators and operand shapes; limits counted across the whole filter (conditions, depth, cost) are the server's and refused with their codes.
- **A document's empty and null members.** A body gives a member the one spelling its component states. The server also takes a member's name in another case, a null for a member that holds none and is not required, as the member left out, and an empty value its type leaves out (`omitempty`, `omitzero`) though it breaks a constraint. It refuses a member the type does not have, which the component admits.
- **A patch's member rules.** A merge patch and a JSON Patch write a typed document's members whole only where the column holds no document, or at an object or an element a JSON Patch sets, which no body schema can tell from the stored row.
  - `<Name>MergePatch` admits any document there, and the schema document's `patch` section states the rules such a write holds its members to.
  - A field a patch may not clear (`required:"patch"`, marked `required` in the `patch` section) takes no `null` in `<Name>MergePatch`.
