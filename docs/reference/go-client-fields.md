# Go client field types

The typed field handles of [`quarry/client`](../../client/README.md): the handle each value type takes, the filter methods it has, how its operands are sent, and what a catalog written by hand costs to compile. For people writing or generating a Go SDK against a quarry server.

## Field types

A catalog field's type follows the operators its value type can declare on the server, so a misspelt field or an operand of the wrong type does not compile. The server still refuses an operator a field does not allow (E2072).

Every handle carries the row type `T` of the resource it belongs to, the row as the SDK declares it, and builds conditions of that row, a `Cond[T]`. `And`, `Or` and `Not` combine conditions of one row, and a list of `T`'s rows (`ListParams[T]`) takes `T`'s conditions and sort keys, so a condition on another resource's field does not compile where `T`'s is asked for.

A relation's and a reference's handle carries its target's row `R` as well: its `Some`, `None`, `Is` and `IsNot` take conditions of `R`.

| Type | Value | Filter methods |
|------|-------|----------------|
| `Field[T, V]` | key, enum, boolean | `Eq`, `Ne`, `In`, `Nin`, `Null`, `NotNull` |
| `Ordered[T, V]` | number, decimal (`Ordered[T, decimal.Decimal]`: any type that marshals its exact text) | `Field`'s, `Gt`, `Gte`, `Lt`, `Lte` |
| `Text[T]` | string | `Ordered`'s, `Like`, `ILike`, `Contains` |
| `Time[T]` (`Ordered[T, Moment]`) | timestamp | `Ordered`'s, with `At(t)`, `Now()`, `Ago(d)` or `FromNow(d)` operands |
| `Ordered[T, Quoted[V]]`, `Field[T, Quoted[V]]` | a bool, integer or float the server declares `json:",string"` (schema `"wire": "string"`) | as for `V`, with `Quote(v)` operands sent as JSON strings (`"9007199254740993"`) |
| `Document[T, V]` | JSON document | `Eq`, `Ne`, `Contains`, `HasKey`, `Null`, `NotNull` |
| `Array[T, E]`, `OrderedArray[T, E]`, `TextArray[T]` | array of keys / numbers, decimals, timestamps / strings: a column or a declared document member | `Contains`, `Null`, `NotNull`, `Some`, `None`, `Every` (a condition on one element); `Element()` is a `Field`, `Ordered` or `Text` of `ArrayElement[E]` whose comparisons, combined by `And`, `Or` and `Not`, build that condition; `Append(e)`, an `array_append` operation on an array column |
| `Elements[T, E, V]` | JSON array of objects of type `E` | `Document`'s, `Some`, `None`, `Every` (a condition of `E`, over the element's members) |
| `Relation[T, R, K]` | has-many or many-to-many, to `R`'s rows with keys of type `K` | `Field`'s on target keys, `Some`, `None`, `Every` (a condition of `R`; `Every` fails on a related row the condition is unknown on, and holds for a row with none); `Replace`, `Add`, `Remove` membership operations |
| `Reference[T, R, K]` | belongs-to | `Field`'s on the target key, `Is`, `IsNot` (a condition of `R`) |
| `Geo[T]` | geographic | `Near(point, meters)` (meters positive and finite), `Within(shape)`, `Intersects(shape)`, `Null`, `NotNull` |

`SortableField[T, V]`, `SortableOrdered[T, V]`, `SortableText[T]` and `SortableTime[T]` add `Asc` and `Desc`, an `Order[T]`; a sort-only field is a `SortKey[T]`. A `Sort[T]` is a list's order.

A handle is held by pointer: the constructors return one (`NewText[T]` a `*Text[T]`), and a catalog's struct declares its fields so. A handle built where it is used does not reach the heap (`TestHandles_BuiltInPlaceAreNotAllocated`).

### What a row type costs to compile

Go compiles a generic type's whole method set again for each type argument, in every package that names the type, whether the methods are called or not. A handle type therefore costs each row type that has a field of it two compiled functions a method: `Text[T]` 28, `SortableOrdered[T, V]` 26 for each `V`.

A catalog written by hand with one handle of every type costs a row type 359 functions (`TestStencilsPerRowType` in `internal/apitest/build` bounds it) and the compiler about 13 MiB of memory, in every package that names the catalog's type.

- **A catalog [quarrygen](../../quarrygen/README.md) writes costs none of this.** Its fields are types of its own, not generic, whose methods build each condition through the functions below: they compile once, in the catalog's package, and not again in each package that uses the catalog. Generate the catalogs of an application with many resources.
- **The functions of no row type** build what the handles build: `Compare`, `CompareList`, `Nested`, `Near`, `AllOf`, `AnyOf` and `Negate` return a `Filter`, `Asc` and `Desc` an `Ordering`, and `ListQuery` is a list request of them. `Cond[T]` is a `Filter` and `Order[T]` an `Ordering` marked with a row type, each converting to the other for free: `client.Cond[Device](client.Compare("name", client.OpEq, "pump-1"))`. A catalog built on them names its row once, in the conversion.
- **The handle types embed nothing.** Each declares every method it has, on a pointer: embedding one handle in another would compile the embedded type's methods a second time for each row type, and a value receiver doubles a method's functions. `TestHandles_ExtendTheirBases` holds each type to the methods of the types it extends.

The value types are the caller's: an operand is encoded with encoding/json and its own `MarshalJSON`, so a date, an interval, a MAC address or a UUID is whatever type marshals the text the server reads (a `string` will do), an address a `netip.Addr` and a network a `netip.Prefix`.

An element condition names no field: `tags.Some(client.Or(tag.Like("a%"), tag.Eq("b")))`, with `tag := tags.Element()`, encodes `{"tags":{"$some":{"$or":[{"$like":"a%"},{"$eq":"b"}]}}}`. Its row type is `ArrayElement[E]`, which only its array's `Some` and `None` take, so an element condition at the top of a filter, beside a field's or inside a relation, and a field's condition inside an array's `Some`, do not compile. The empty filter is any element: `tags.Some(client.Cond[client.ArrayElement[string]]{})`.

Server code builds its conditions and sorts with these types too (`quarry.Resource.Query`), so a condition it builds is the value this client sends.

A relative `Moment` is sent as the server's token (`now-1d`) and resolved by the server's clock, so the client's clock never skews it.

A `Quoted[T]` travels as encoding/json writes a `json:",string"` field: its JSON text inside a JSON string. Use it for operands, merge-patch members (`client.Nullable[client.Quoted[int64]]`) and JSON Patch values (`client.Replace("/id", client.Quote(int64(42)))`) of such a field, and to decode its responses, so a 64-bit integer stays exact end to end.
