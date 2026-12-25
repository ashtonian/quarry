# Request-to-SQL examples

The SQL quarry compiles for a set of example requests: operators, flat query parameters, keyset pages, counts, facets, search and patches.

The examples compile against this resource ([source](../../example_guides_test.go)). Each block below is an example's output, which `go test` checks; `…` stands for text left out, long UUIDs and repeated predicates.

```go
type Product struct {
	ID          uuid.UUID      `json:"id"          db:"id"          quarry:"filter,sort"`
	Name        string         `json:"name"        db:"name"        quarry:"filter,sort,patch,search"`
	Category    string         `json:"category"    db:"category"    quarry:"filter,facet,patch" facet:"terms:10" enum:"tools,books,garden" indexed:"true"`
	Price       float64        `json:"price"       db:"price"       quarry:"filter,sort,facet,patch" facet:"range:0-50,50-100,100+"`
	Stock       *int64         `json:"stock"       db:"stock"       quarry:"filter,patch" filter_ops:"eq,gt,lt,null"`
	Tags        []string       `json:"tags"        db:"tags"        quarry:"filter,patch" indexed:"true"`
	Attrs       map[string]any `json:"attrs"       db:"attrs"       quarry:"filter,patch" indexed:"true"`
	SupplierID  uuid.UUID      `json:"supplier_id" db:"supplier_id" quarry:"filter" indexed:"true"`
	CreatedAt   time.Time      `json:"created_at"  db:"created_at"  quarry:"filter,sort" sort_default:"desc"`
	Collections []uuid.UUID    `json:"collections" db:"-" quarry:"filter,patch,include" relation:"product_collections,product_id,collection_id" indexed:"true"`
	Reviews     []uuid.UUID    `json:"reviews"     db:"-" quarry:"filter,include" relation:"reviews,product_id,id" indexed:"true"`
}
```

**Operators.** Membership, ranges, NULL tests, boolean composition, case-folded patterns, and a relative time resolved against the parser clock (fixed at 2026-10-14T12:00Z):

<!-- output of Example_filterOperators -->
```text
{"category":"tools","name":{"$in":["saw","drill"]}}
postgres WHERE ("products"."category" = $1 AND "products"."name" = ANY($2)) ORDER BY "products"."created_at" DESC, "products"."id" DESC [tools {saw,drill}]
sqlite   WHERE ("products"."category" = ?1 AND "products"."name" IN (SELECT +value AS v FROM json_each(?2))) … [tools ["saw","drill"]]
{"price":{"$gte":10,"$lt":100},"stock":{"$null":false}}
postgres WHERE (("products"."price" >= $1 AND "products"."price" < $2) AND "products"."stock" IS NOT NULL) … [10 100]
…
{"$or":[{"category":"books"},{"$not":{"price":{"$gt":50}}}]}
postgres WHERE ("products"."category" = $1 OR NOT ("products"."price" > $2)) … [books 50]
…
{"name":{"$ilike":"%pro%"},"created_at":{"$gte":"now-7d"}}
postgres WHERE ("products"."created_at" >= $1 AND "products"."name" ILIKE $2 ESCAPE '\') … [2026-10-07T12:00:00.000000000Z %pro%]
sqlite   WHERE ("products"."created_at" >= ?1 AND quarry_fold("products"."name") LIKE ?2 ESCAPE '\') … [2026-10-07T12:00:00.000000000Z %pro%]
```

**Flat query parameters** parse to the same filter (`filter.NewQueryParamParser`):

<!-- output of Example_flatQueryParameters -->
```text
?category=tools&price_gte=10&stock_lt=5
postgres WHERE ("products"."category" = $1 AND "products"."price" >= $2 AND "products"."stock" < $3) ORDER BY "products"."created_at" DESC, "products"."id" DESC [tools 10 5]
sqlite   WHERE ("products"."category" = ?1 AND "products"."price" >= ?2 AND "products"."stock" < ?3) ORDER BY "products"."created_at" DESC, "products"."id" DESC [tools 10 5]
```

**Keyset pages.** The first page of `sort=-price&page_size=2` fetches `limit + 1` rows so the page knows another exists; the next page, from its end cursor, seeks past the last row's key instead of an `OFFSET`:

<!-- output of Example_keysetPages -->
```text
first: WHERE 1=1 ORDER BY "products"."price" DESC, "products"."id" DESC LIMIT 3 []
items: 2 has_next_page: true
postgres WHERE (1=1 AND ("products"."price", "products"."id") < ($1, $2)) ORDER BY "products"."price" DESC, "products"."id" DESC [80 0190f3c2-…-000000000012]
sqlite   WHERE (1=1 AND ("products"."price", "products"."id") < (?1, ?2)) ORDER BY "products"."price" DESC, "products"."id" DESC [80 0190f3c2-…-000000000012]
```

**Count, facets and search** share the request's filter; the count and facets ignore the cursor. For the filter `{"price":{"$lt":200}}`, the search `cordless drill`, `include_total` and the facet `category`:

<!-- output of Example_countFacetsSearch -->
```text
where: ("products"."price" < $1 AND ("products"."name" ILIKE $2 ESCAPE '\')) [200 %cordless drill%]
count: SELECT COUNT(*) FROM "products" WHERE (…) [200 %cordless drill%]
facets: WITH quarry__base AS MATERIALIZED (SELECT "products"."category" AS facet__0 FROM "products" WHERE (…)) SELECT facet_field, facet_key, facet_count FROM (SELECT 'category' AS facet_field, k AS facet_key, c AS facet_count, 0 AS facet_ord, ROW_NUMBER() OVER (ORDER BY c DESC, k COLLATE pg_c_utf8) AS facet_rank FROM (SELECT facet__0 AS k, COUNT(*) AS c FROM quarry__base WHERE facet__0 IS NOT NULL GROUP BY facet__0 ORDER BY c DESC, facet__0 COLLATE pg_c_utf8 LIMIT 10) s0) facets__ ORDER BY facet_ord, facet_rank [200 %cordless drill%]
```

Facet rows come back in a fixed order:

- Facets as requested.
- A terms facet's buckets by count with ties in the field's type order, numbers by value (a decimal exactly, a relation's target key of one numeric column too) and other keys in code-point order. The same order decides which buckets a terms limit keeps.
- A range facet's buckets as declared.

A terms facet on a list column (`[]string`, `[]int64`, …) counts each distinct element once per row: `["a","a"]` is one row for `a`. A list page carries the facets as `facets`, keyed by field (`filter.FacetMap`); a backend that counts in Go orders them with `filter.FacetBuckets`, given the field.

A bucket's key is the value's canonical text, the same on every backend:

- A string as itself.
- A boolean as `true` / `false`.
- A date as `YYYY-MM-DD`.
- A UUID lower-cased.
- A timestamp as its canonical text (`corevalue.FormatTimestamp`), one bucket per instant whatever offset each row was written in ([timestamps](value-types.md#timestamps)).
- A number as its canonical decimal text (`core.DecimalText`: plain notation, no trailing fractional zeros, `0` for zero), so `7`, `7.0` and `7e0` are one bucket, `7`.

More on a number's key:

- A path member's number is its value exactly as written (`numeric` on PostgreSQL, `parse_decimal` of the member's literal on SQLite).
- A float column's is its shortest form at the field's precision, a `float32` field's as a float32.
- PostgreSQL's float text is that form while `extra_float_digits` is positive, its default; SQLite keys a float column through `parse_decimal` / `parse_decimal_float32` ([`quarrysql`](sqlite-functions.md)).
- A float's or a decimal's NaN or infinity has no bucket, nor has an infinite PostgreSQL timestamp.

Ties on a count order by the values the keys name (`corevalue.CompareCanonicalTexts`): numbers by value, other types by code point, which their canonical texts order as. `filtermem.FacetKeys(value, field)` gives a value's keys, each distinct element of a list once, for a backend that counts in Go.

SQLite finds the same rows with `instr(quarry_fold("products"."name"), ?2) > 0`, binding the query folded in Go.

**Patches** compile to one `SET` expression per column. A merge-patch object merges into the stored document; `null` deletes a key or clears a nullable column. A one-to-many takes no patch, so the last is refused:

<!-- output of Example_patches -->
```text
{"name":"Cordless drill","stock":null,"attrs":{"color":"blue","legacy":null}}
postgres SET "attrs" = (COALESCE(jsonb_path_query_first("attrs"::jsonb, 'strict $ ? (@.type() == "object")'), '{}'::jsonb) - $1::text[] || $2::jsonb), "name" = $3, "stock" = NULL [{legacy} {"color":"blue"} Cordless drill]
sqlite   SET "attrs" = parse_canonical(json_patch(COALESCE("attrs", '{}'), ?1), 'document'), "name" = ?2, "stock" = NULL [{"color":"blue","legacy":null} Cordless drill]
[{"op":"array_append","path":"/tags","value":"clearance"},{"op":"replace","path":"/price","value":19.99}]
postgres SET "tags" = array_append(COALESCE("tags", '{}'), $1), "price" = $2 [clearance 19.99]
[{"op":"add","path":"/reviews","value":["0190f3c2-…-000000000002"]}]
[E2076] path '/reviews' at index 0: path not allowed
```
