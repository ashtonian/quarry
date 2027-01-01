# Search and facets

How a list searches free text and counts facets: the two search modes and what each matches, how a field is declared a facet, and what facets and search refuse.

## Search

`filtersql.ListSearch` adds a predicate without changing sort order. Tag string fields with `quarry:"search"`; search never orders the page. A custom expression must produce text for the chosen dialect.

By default a resource searches by substring (`quarry.SearchSubstring`), alike on every provider: a row matches when one of its searched fields holds the query as one string, both sides lowercased by Unicode's simple mapping.

- `%`, `_` and `\` in the query match themselves, a NULL field matches nothing, and an empty query searches nothing.
- A query longer than `MaxPatternLength` characters (default 1,024) is E2073 naming the search parameter, refused by `ParseList` and `ListQuery.Compose` (`filter.CheckSearchQuery`): PostgreSQL and CockroachDB lower-case the whole `ILIKE` pattern for every row they scan.

For a row named "cordless drill":

| Query | Substring (default) | `SearchLanguage("english")` |
|---|---|---|
| `cordless drill` | match | match |
| `CORDLESS` | match | match |
| `drill cordless` | no match | match |
| `drills` | no match | match (stem) |
| `dril`, `rill` | match | no match |

and `éclair` finds "Éclair" on every provider. SQLite matches through `quarry_fold` (`instr(quarry_fold(<field>), ?) > 0`, the query folded in Go); PostgreSQL and CockroachDB run `<field> ILIKE '%<query>%' ESCAPE '\'`, the database folding both sides. Outside Latin-1 the providers fold some letters differently: [search folds](../reference/capabilities.md#search-folds) lists each case. SQLite scans the rows the filter leaves, O(rows) per search; PostgreSQL and CockroachDB can serve the `ILIKE` from a trigram index ([quarrypgx](../../quarrypgx/README.md), [quarrycrdb](../../quarrycrdb/README.md)).

`quarry.SearchLanguage(lang)` searches by stemmed full text instead: `to_tsvector('<lang>', …) @@ plainto_tsquery('<lang>', …)`, every query word required in any order, on PostgreSQL and CockroachDB. `New` refuses it on SQLite (`ErrUnsupported`) rather than search by substring there. The schema document's search section states the mode (`"mode": "substring"`, or `"language"` with `"language"`), and the clients read it. Relevance ranking is not offered: search filters and never orders.

On PostgreSQL, serve it with the [search index](../reference/postgresql.md#search). Without one, a single stored text of more than about 110,000 distinct words fails every search that reads it; with one, the database refuses the write of such a text instead.

## Facets

`filtersql.ListFacets` builds aggregations for fields tagged `quarry:"filter,facet"` (`facet` goes beside `filter`, and `Define` refuses it alone); a list type that writes itself counts its elements only where its column holds them ([types that write themselves](json-documents.md#types-that-write-themselves)).

- Use `facet:"terms:20"` for the top terms or `facet:"range:0-50,50-100,100+"` for ranges.
- A terms facet takes a type every backend keys alike. CockroachDB keys no `float32` value as the others do, so a resource declaring one is refused on it: facet a `float64` field.
- A range facet takes a number field, and its ranges are half-open and disjoint, so a value counts in at most one bucket ([the facet tag](declare-a-resource.md)).
- `ListWithTotal` and facets share the filter, policy, and search population, excluding the page cursor.
- Execute the returned statements separately and scan the facet union with `filtersql.ScanFacetUnion`.
- The base page does not automatically execute counts, facets, or includes.

## Facets without a page

`Table.Facets(ctx, req, scope, opts...)` counts a facets request (`ParseFacets`) without a page, through the statement `quarryplan.Facets` compiles. It takes a list's options (`quarry.ListOption`) and reads where that list would: on the provider's reader outside a transaction, unless `quarry.Primary()` asks for the writer, so counts that must include the caller's own last write include it ([reader handles](../reference/providers.md#reader-handles)), and in the caller's transaction through `Resource.In`.

Its counts are one statement, which reads one snapshot without `quarry.OneSnapshot`, and hold no total for `quarry.ExactBelow` to count.

## What facets and search refuse

- A list's facets read at most the resource's `quarry.MaxAggregatedRows` of matched rows, 100,000 by default, and one more. A list that matches more is refused with E2061 on `facets`, naming the bound: [what facets cost](lists.md#cost-of-totals-and-facets).
- Facets name facetable fields; any other name is E2071, like an unknown filter field.
- `New` and `WithPaths` refuse a facet, as they refuse a sort key, over a column `quarry.ReadColumns` leaves out: its buckets would carry the withheld values.
- A filter, search or relation correlation over such a column is refused too (by `NewModel` for a relation a model declares), since which rows match discloses the values, unless `quarry.QueryOnlyColumns` names the column.
- A relation facet counts distinct owners per target, and `BuildIncludeQuery` returns distinct `(owner, target)` pairs, at most `WithMaxIncludePerRelation` per owner, so two junction rows pairing the same rows (typed edges) count once.
- Search covers string fields; schema generation refuses `search` on any other type unless a `ColumnMapper` supplies the expression.
- On PostgreSQL an array argument binds as its elements' canonical text (`[]string`), which the column's array type reads, so pgx sends it in every query mode, including `QueryExecModeExec` and the simple protocol.
