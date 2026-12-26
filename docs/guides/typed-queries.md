# Typed queries in Go

Generate field handles from your definitions with [quarrygen](../../quarrygen/README.md). A resource's Query builds immutable requests with those handles.

A query is refined by:

- **Where** combines conditions.
- **OrderBy** appends sort keys.
- **Take** sets the page size.
- **After** advances a cursor.
- **Offset** skips rows of a resource that offers [offset paging](lists.md#offset-paging).
- **Include** and **Expand** take generated relation handles.

It is read by:

- **Request** calls the resource's list parser on the client vocabulary's encoded values.
- **Page** executes the sealed request under the supplied scope.
- **First** returns a row, a found flag and an error.
- **All** yields rows and errors through a cursor iterator. Each iteration resolves relative filter operands once, and each page rechecks time-dependent scope policies.
- **Count** counts the full matching population with an exact total and a zero-row page. It returns a `RowCount` whose `AtLeast` reports a count the resource's `TotalsUpTo` stopped at.
- **Facet** takes a facetable handle and returns typed buckets in the provider's order. The handle's key type is a string, a type that reads its text (`time.Time`, `uuid.UUID`), or one the key decodes into as JSON, such as a number; a key it does not take is an error that names both.
- **Into** takes a projection struct type and selects the columns for its JSON members through the resource's field mask.

What the reads share:

- First, Count and Facet validate any supplied page size and cursor before narrowing or counting the query.
- Typed reads accept list options, including Primary for read-after-write consistency and OneSnapshot for a consistent page with its related rows. A walk opens a snapshot per page when requested.
- Typed reads and their totals follow the resource's tenant declaration, including Global and ErrTenantUnbound.

It writes through:

- **Matching** uses a nonempty query filter as a write target. It refuses a cursor, offset or page size, since filter writes affect the full scoped population. The resource's write limits still apply.
- **Merge** encodes the generated Patch value for the destination's merge-patch parser.
