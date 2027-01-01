//go:build integration

package reads

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/filter/filtertest"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
)

// Array members and columns on each backend: SQLite holds the document and
// both arrays as JSON text, PostgreSQL a jsonb document, a text[] and a
// bigint[] column.
func arrayMatrix(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, runArrayMatrix)
}

// runArrayMatrix runs the array cases and facets on b.
func runArrayMatrix(t *testing.T, b kit.SQLBackend) {
	_, db := b.Open(t)
	schema, err := filtertest.ArraySchema()
	require.NoError(t, err)
	table := kit.SchemaTable(schema)
	b.Load(t, db, table, kit.RecordRows(t, table, filtertest.ArrayRecords()))
	t.Run("cases", func(t *testing.T) {
		filtertest.RunArrays(t, schema, b.FilterIDs(t, db, schema))
	})
	t.Run("facets", func(t *testing.T) {
		got := kit.FacetCounts(t, db, b.Dialect, schema, slices.Sorted(maps.Keys(filtertest.ArrayFacets))...)
		assert.Equal(t, filtertest.ArrayFacets, got)
	})
	t.Run("facet orders", func(t *testing.T) {
		assertFacetOrders(t, db, b.Dialect, schema, filtertest.ArrayFacetOrders, filtertest.ArrayFacets)
	})
}

// assertFacetOrders requests every order's facet with its limit in one
// facet query and checks the keys each returns, in order. FacetBuckets must
// order the fixture's counts the same way.
func assertFacetOrders(t *testing.T, db *sql.DB, dialect filtersql.Dialect, schema *filter.ResourceSchema,
	orders map[string]filtertest.FacetOrder, counts map[string]map[string]int64) {
	t.Helper()
	var reqs []filtersql.FacetRequest
	for _, name := range slices.Sorted(maps.Keys(orders)) {
		reqs = append(reqs, filtersql.FacetRequest{Field: name, Limit: orders[name].Limit})
	}
	got := map[string][]string{}
	for _, r := range kit.FacetQuery(t, db, dialect, schema, reqs) {
		for _, b := range r.Buckets {
			got[r.Field] = append(got[r.Field], b.Key)
		}
	}
	want := map[string][]string{}
	for name, o := range orders {
		want[name] = o.Keys
		var inGo []string
		for _, b := range filter.FacetBuckets(schema.Fields[name], counts[name], o.Limit) {
			inGo = append(inGo, b.Key)
		}
		assert.Equal(t, o.Keys, inGo, "FacetBuckets(%s)", name)
	}
	assert.Equal(t, want, got)
}

// Numeric facet keys on each backend: REAL columns, a JSON text document and
// a JSON text list on SQLite; a jsonb document, double precision, real,
// bigint and real[] columns on PostgreSQL and CockroachDB. Every facet
// counts in one facet query, keyed as BuildFacetQuery and FacetKeys give
// them, but the float32 ones on CockroachDB, which refuses them
// (kit.RefusesFloat32Terms).
func numberKeys(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		_, db := b.Open(t)
		schema, err := filtertest.NumberKeySchema()
		require.NoError(t, err)
		table := kit.SchemaTable(schema)
		b.Load(t, db, table, kit.RecordRows(t, table, filtertest.NumberKeyRecords()))
		want := maps.Clone(filtertest.NumberKeyFacets)
		for name := range want {
			f := schema.Fields[name]
			if !kit.RefusesFloat32Terms(b.Dialect, core.TypeInfo{Type: f.DataType, Elem: f.Elem, NumberKind: f.NumberKind}) {
				continue
			}
			delete(want, name)
			_, err := filtersql.BuildFacetQuery(schema, b.Dialect, "1=1", nil, []filtersql.FacetRequest{{Field: name}})
			require.ErrorIs(t, err, filtersql.ErrUnsupportedDialect, name)
		}
		got := kit.FacetCounts(t, db, b.Dialect, schema, slices.Sorted(maps.Keys(want))...)
		assert.Equal(t, want, got)
	})
}

// rangeBoundRecord is an integer column faceted into ranges whose bounds
// are fractional.
type rangeBoundRecord struct {
	ID string `json:"id" db:"id" quarry:"filter"`
	N  int64  `json:"n"  db:"n"  quarry:"filter,facet" facet:"range:0-2.5,2.5-7.5,7.5+"`
}

// A range facet compares an integer column with its bounds by value, the
// bound neither truncated nor rounded to the column's type: 2 falls below
// 2.5, 3 and 7 between 2.5 and 7.5, and 8 above it, on every backend.
func rangeFacetFractionalBounds(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		_, db := b.Open(t)
		schema, err := filter.GenerateFilterSchema[rangeBoundRecord](core.NewSchemaGenerator())
		require.NoError(t, err)
		table := kit.SchemaTable(schema)
		records := []rangeBoundRecord{{ID: "a", N: 2}, {ID: "b", N: 3}, {ID: "c", N: 7}, {ID: "d", N: 8}}
		b.Load(t, db, table, kit.RecordRows(t, table, records))
		got := kit.FacetCounts(t, db, b.Dialect, schema, "n")
		assert.Equal(t, map[string]map[string]int64{"n": {"0-2.5": 1, "2.5-7.5": 2, "7.5+": 1}}, got)
	})
}

// Facets over paths on each backend: every kit.PathFacets facet over
// PathRecords in one facet query, and each order's keys.
func pathFacets(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		schema := kit.PathSchema(t, "")
		_, db := kit.LoadPathRecords(t, b, schema)
		got := kit.FacetCounts(t, db, b.Dialect, schema, slices.Sorted(maps.Keys(filtertest.PathFacets))...)
		assert.Equal(t, filtertest.PathFacets, got)
		assertFacetOrders(t, db, b.Dialect, schema, filtertest.PathFacetOrders, filtertest.PathFacets)
	})
}

// facetOwner is the owner_id of owner n of facetDB's items, a UUID.
func facetOwner(n int) string {
	owner := fmt.Sprintf("00000000-0000-4000-8000-%012d", n)
	return owner
}

// facetDB is a fresh database of b holding quarrytest.FacetSchema's items:
// tenant t1's five rows, three active and two pending, and tenant t2's one.
// inStock marks t1's active rows in stock, the rest out of it.
func facetDB(t *testing.T, b kit.SQLBackend, inStock bool) *sql.DB {
	t.Helper()
	db := b.DB(t)
	table := kit.SQLTable{Name: "items", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[int64]("id"), kit.Column[string]("tenant_id").Required(), kit.Column[string]("status").Required(),
		kit.Column[uuid.UUID]("owner_id").Required(), kit.Column[float64]("price").Required(), kit.Column[string]("name"), kit.Column[bool]("in_stock").Required(),
	}}
	var rows [][]any
	for i, r := range []struct {
		tid, status string
		owner       int
		price       float64
	}{
		{"t1", "active", 1, 10},
		{"t1", "active", 1, 30},
		{"t1", "active", 2, 75},
		{"t1", "pending", 1, 120},
		{"t1", "pending", 3, 200},
		{"t2", "active", 9, 99}, // wrong tenant; must not appear in t1 facets
	} {
		owner := uuid.MustParse(facetOwner(r.owner))
		rows = append(rows, []any{int64(i + 1), r.tid, r.status, owner, r.price, nil, inStock && r.tid == "t1" && r.status == "active"})
	}
	b.Load(t, db, table, rows)
	return db
}

// tenantFacets runs reqs over tenant t1's items on db.
func tenantFacets(t *testing.T, b kit.SQLBackend, db *sql.DB, reqs ...filtersql.FacetRequest) []filter.FacetResult {
	t.Helper()
	facets := kit.FacetsOfTenant(t, b, db, quarrytest.FacetSchema(), "t1", filtersql.RelationScope{}, reqs...)
	return facets
}

// A facet query counts the rows its filter selects: tenant t1's, never
// tenant t2's.
func buildFacetQueryRoundTripTenantScoped(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		got := kit.BucketCounts(tenantFacets(t, b, facetDB(t, b, false), filtersql.FacetRequest{Field: "status"}, filtersql.FacetRequest{Field: "owner_id"}, filtersql.FacetRequest{Field: "price"}))
		assert.Equal(t, map[string]map[string]int64{
			"status":   {"active": 3, "pending": 2},
			"owner_id": {facetOwner(1): 3, facetOwner(2): 1, facetOwner(3): 1},
			// 10 and 30 in 0-50, 75 in 50-100, 120 and 200 in 100+.
			"price": {"0-50": 2, "50-100": 1, "100+": 2},
		}, got)
	})
}

// A facet's limit keeps its top buckets.
func buildFacetQueryRoundTripPerFacetLimit(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		results := tenantFacets(t, b, facetDB(t, b, false), filtersql.FacetRequest{Field: "owner_id", Limit: 1})
		want := []filter.FacetResult{{Field: "owner_id", Buckets: []filter.FacetBucket{{Key: facetOwner(1), Count: 3}}}}
		assert.Equal(t, want, results)
	})
}

// Facet rows come back in one order on every run: facets as requested; a
// terms facet by count, ties in the field's type order, its limit keeping
// the lowest tied values; a range facet as declared, whatever its counts.
func buildFacetQueryRoundTripOrder(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		results := tenantFacets(t, b, facetDB(t, b, false), filtersql.FacetRequest{Field: "price"}, filtersql.FacetRequest{Field: "owner_id", Limit: 2}, filtersql.FacetRequest{Field: "status"})
		want := []filter.FacetResult{
			{Field: "price", Buckets: []filter.FacetBucket{{Key: "0-50", Count: 2}, {Key: "50-100", Count: 1}, {Key: "100+", Count: 2}}},
			{Field: "owner_id", Buckets: []filter.FacetBucket{{Key: facetOwner(1), Count: 3}, {Key: facetOwner(2), Count: 1}}}, // owner 3 ties owner 2 and sorts after it
			{Field: "status", Buckets: []filter.FacetBucket{{Key: "active", Count: 3}, {Key: "pending", Count: 2}}},
		}
		assert.Equal(t, want, results)
	})
}

// Boolean facet keys must be the JSON literals on every backend: a bare
// text cast yields "1"/"0" on SQLite vs "true"/"false" on PostgreSQL,
// and  consumers compare against the JSON form (the admin SPAs'
// facetCount(facets, field, true) stringifies to "true"). Regression for
// the termsKeyExpr boolean CASE normalization.
func buildFacetQueryRoundTripBooleanKeysAreJSONLiterals(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		got := kit.BucketCounts(tenantFacets(t, b, facetDB(t, b, true), filtersql.FacetRequest{Field: "in_stock"}))
		assert.Equal(t, map[string]int64{"true": 3, "false": 2}, got["in_stock"])
	})
}

// BuildFacetQuery keeps and orders the buckets FacetBuckets does: numeric
// ties by value on an int and a float column, a decimal path and an int
// array's elements; strings by code point.
func buildFacetQueryRoundTripNumbersTieByValue(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db := b.DB(t)
		table := kit.SQLTable{Name: "items", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[int64]("id"), kit.Column[int64]("qty"), kit.Column[float64]("ratio"), kit.Column[string]("label"),
			kit.Column[json.RawMessage]("doc").Holding(kit.Postgres, "JSON"), kit.Column[[]int64]("scores"),
		}}
		b.Load(t, db, table, [][]any{
			{int64(1), int64(9), 9.5, "9", `{"price":9}`, []int64{9, 10}},
			{int64(2), int64(10), 10.25, "10", `{"price":"10.0"}`, []int64{10, 100}},
			{int64(3), int64(100), -1.0, "100", `{"price":100}`, []int64{9}},
			{int64(4), int64(-1), 100.0, "-1", `{"price":-1.5}`, []int64{100}},
		})
		schema := &filter.ResourceSchema{Name: "items", Fields: map[string]*filter.FieldSchema{
			"qty":   {ExternalName: "qty", Table: "items", Column: "qty", DataType: core.FieldTypeInt, Facetable: true},
			"ratio": {ExternalName: "ratio", Table: "items", Column: "ratio", DataType: core.FieldTypeFloat, Facetable: true},
			"label": {ExternalName: "label", Table: "items", Column: "label", DataType: core.FieldTypeString, Facetable: true},
			"doc.price": {ExternalName: "doc.price", DataType: core.FieldTypeDecimal, Facetable: true,
				Path: &filter.JSONPath{Table: "items", Column: "doc", Segments: []string{"price"}, Storage: filter.StorageJSON}},
			"scores": {ExternalName: "scores", Table: "items", Column: "scores", DataType: core.FieldTypeArray, Elem: core.FieldTypeInt, Facetable: true},
		}}
		reqs := []filtersql.FacetRequest{{Field: "qty", Limit: 3}, {Field: "ratio", Limit: 3}, {Field: "label", Limit: 3}, {Field: "doc.price", Limit: 3}, {Field: "scores"}}
		results := kit.FacetQuery(t, db, b.Dialect, schema, reqs)
		one := func(ks ...string) []filter.FacetBucket {
			out := make([]filter.FacetBucket, len(ks))
			for i, k := range ks {
				out[i] = filter.FacetBucket{Key: k, Count: 1}
			}
			return out
		}
		want := []filter.FacetResult{
			{Field: "qty", Buckets: one("-1", "9", "10")},
			{Field: "ratio", Buckets: one("-1", "9.5", "10.25")},
			{Field: "label", Buckets: one("-1", "10", "100")},
			{Field: "doc.price", Buckets: one("-1.5", "9", "10")},
			{Field: "scores", Buckets: []filter.FacetBucket{{Key: "9", Count: 2}, {Key: "10", Count: 2}, {Key: "100", Count: 2}}},
		}
		assert.Equal(t, want, results)
		for _, r := range results {
			if len(r.Buckets) == 0 {
				continue
			}
			counts := map[string]int64{}
			for _, bucket := range r.Buckets {
				counts[bucket.Key] = bucket.Count
			}
			assert.Equal(t, r.Buckets, filter.FacetBuckets(schema.Fields[r.Field], counts, 0), "%s: FacetBuckets orders the query's buckets", r.Field)
		}
	})
}

// A relation terms facet on a numeric target key breaks count ties, and
// cuts at its limit, by the keys' values, as FacetBuckets does: 2 before
// 10, 9 before 10.5. A string key keeps code-point order.
func buildFacetQueryRelationFacetNumbersTieByValue(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db := b.DB(t)
		pairs := func(table, target string, ft core.FieldType, rows ...[]any) {
			b.Load(t, db, kit.SQLTable{Name: table, Columns: []kit.SQLColumn{
				kit.Column[string]("item_id").Required(), {Name: target, Kind: core.TypeInfo{Type: ft}, NotNull: true},
			}}, rows)
		}
		b.Load(t, db, kit.SQLTable{Name: "items", Key: []string{"id"}, Columns: []kit.SQLColumn{kit.Column[string]("id")}}, [][]any{{"a"}, {"b"}, {"c"}})
		pairs("item_ranks", "rank_id", core.FieldTypeInt, []any{"a", int64(10)}, []any{"b", int64(2)}, []any{"c", int64(1)}, []any{"a", int64(1)})
		pairs("item_prices", "price", core.FieldTypeDecimal, []any{"a", "10.5"}, []any{"b", "9"}, []any{"c", "-1"}, []any{"a", "-1"})
		pairs("item_weights", "weight", core.FieldTypeFloat, []any{"a", 10.25}, []any{"b", 9.5}, []any{"c", -1.0}, []any{"a", -1.0})
		pairs("item_codes", "code", core.FieldTypeString, []any{"a", "10"}, []any{"b", "9"}, []any{"c", "-1"}, []any{"a", "-1"})
		related := func(table, column string, t core.FieldType) *filter.FieldSchema {
			field := &filter.FieldSchema{
				ExternalName: column, DataType: t, Facetable: true,
				Relation: &core.RelationSchema{
					JoinTable: table, SourceColumns: []string{"item_id"}, TargetColumns: []string{column}, OwnerKey: []string{"id"},
					SourceTypes: kit.TextKey(), TargetTypes: []core.TypeInfo{{Type: t}},
				},
			}
			return field
		}
		schema := &filter.ResourceSchema{
			Name: "items", PrimaryKey: []string{"id"},
			SystemFields: map[string]*filter.FieldSchema{
				"id": {ExternalName: "id", Table: "items", Column: "id", DataType: core.FieldTypeString},
			},
			Fields: map[string]*filter.FieldSchema{
				"rank_id": related("item_ranks", "rank_id", core.FieldTypeInt),
				"price":   related("item_prices", "price", core.FieldTypeDecimal),
				"weight":  related("item_weights", "weight", core.FieldTypeFloat),
				"code":    related("item_codes", "code", core.FieldTypeString),
			},
		}
		results := relationFacets(t, b, db, schema, []filtersql.FacetRequest{{Field: "rank_id", Limit: 2}, {Field: "price", Limit: 2}, {Field: "weight", Limit: 2}, {Field: "code", Limit: 2}})

		want := map[string][]filter.FacetBucket{
			"rank_id": {{Key: "1", Count: 2}, {Key: "2", Count: 1}},
			"price":   {{Key: "-1", Count: 2}, {Key: "9", Count: 1}},
			"weight":  {{Key: "-1", Count: 2}, {Key: "9.5", Count: 1}},
			"code":    {{Key: "-1", Count: 2}, {Key: "10", Count: 1}},
		}
		assert.Equal(t, want, facetBuckets(results))
		all := map[string]map[string]int64{
			"rank_id": {"1": 2, "10": 1, "2": 1},
			"price":   {"-1": 2, "10.5": 1, "9": 1},
			"weight":  {"-1": 2, "10.25": 1, "9.5": 1},
			"code":    {"-1": 2, "10": 1, "9": 1},
		}
		for name, counts := range all {
			assert.Equal(t, want[name], filter.FacetBuckets(schema.Fields[name], counts, 2), "FacetBuckets(%s)", name)
		}
	})
}

// A pair whose key is NULL names no row, so a relation facet makes no bucket
// of it and keeps every place of its limit for the keys: here the NULL
// pairs are the most owners' and the keys as many as the limit.
func buildFacetQueryRelationFacetPairsOfNoKey(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db := b.DB(t)
		text := core.TypeInfo{Type: core.FieldTypeString}
		b.Load(t, db, kit.SQLTable{Name: "items", Key: []string{"id"}, Columns: []kit.SQLColumn{kit.Column[string]("id")}}, [][]any{{"a"}, {"b"}, {"c"}})
		b.Load(t, db, kit.SQLTable{Name: "item_tags", Columns: []kit.SQLColumn{kit.Column[string]("item_id").Required(), {Name: "tag", Kind: text}}},
			[][]any{{"a", nil}, {"b", nil}, {"c", nil}, {"a", "x"}, {"b", "x"}, {"c", "y"}})
		b.Load(t, db, kit.SQLTable{Name: "item_sites", Columns: []kit.SQLColumn{kit.Column[string]("item_id").Required(), {Name: "region", Kind: text}, {Name: "code", Kind: text}}},
			[][]any{{"a", "eu", nil}, {"b", "eu", nil}, {"c", nil, "1"}, {"a", "eu", "1"}, {"b", "eu", "1"}, {"c", "us", "1"}})
		related := func(table string, columns ...string) *filter.FieldSchema {
			types := make([]core.TypeInfo, len(columns))
			for i := range types {
				types[i] = text
			}
			field := &filter.FieldSchema{
				ExternalName: table, DataType: core.FieldTypeString, Facetable: true,
				Relation: &core.RelationSchema{
					JoinTable: table, SourceColumns: []string{"item_id"}, TargetColumns: columns, OwnerKey: []string{"id"},
					SourceTypes: kit.TextKey(), TargetTypes: types,
				},
			}
			return field
		}
		schema := &filter.ResourceSchema{
			Name: "items", PrimaryKey: []string{"id"},
			SystemFields: map[string]*filter.FieldSchema{
				"id": {ExternalName: "id", Table: "items", Column: "id", DataType: core.FieldTypeString},
			},
			Fields: map[string]*filter.FieldSchema{"item_tags": related("item_tags", "tag"), "item_sites": related("item_sites", "region", "code")},
		}
		results := relationFacets(t, b, db, schema, []filtersql.FacetRequest{{Field: "item_tags", Limit: 2}, {Field: "item_sites", Limit: 2}})
		want := map[string][]filter.FacetBucket{
			"item_tags":  {{Key: "x", Count: 2}, {Key: "y", Count: 1}},
			"item_sites": {{Key: `["eu","1"]`, Count: 2}, {Key: `["us","1"]`, Count: 1}},
		}
		assert.Equal(t, want, facetBuckets(results))
	})
}

// A relation facet groups its string keys by code point, as includes name
// them, whatever the junction column's collation: a case-insensitive
// column's "Red" and "red" are two keys. The column is NOCASE on SQLite and
// of a nondeterministic case-insensitive ICU collation on PostgreSQL.
func buildFacetQueryRelationFacetKeysByCodePoint(t *testing.T, engine kit.Engine) {
	b := kit.SQLBackendOf(engine)
	if b.Engine != kit.Postgres {
		relationFacetKeysByCodePoint(t, b, kit.CaseInsensitiveText)
		return
	}
	t.Run("a column of no case", func(t *testing.T) { relationFacetKeysByCodePoint(t, b, kit.CaseInsensitiveText) })
	// citext casts to text by a conversion, where a collated text's cast
	// to text is none.
	t.Run("a citext column", func(t *testing.T) {
		relationFacetKeysByCodePoint(t, b, func(t *testing.T, _ kit.SQLBackend, db *sql.DB) string {
			dbtest.Exec(t, db, `CREATE EXTENSION IF NOT EXISTS citext SCHEMA public`)
			return "citext"
		})
	})
}

// relationFacetKeysByCodePoint counts a relation facet over a junction
// column of the type tagType creates, which compares case-insensitively.
func relationFacetKeysByCodePoint(t *testing.T, b kit.SQLBackend, tagType func(*testing.T, kit.SQLBackend, *sql.DB) string) {
	db := b.DB(t)
	tag := kit.Column[string]("tag").Required().Holding(b.Engine, tagType(t, b, db))
	b.Load(t, db, kit.SQLTable{Name: "items", Key: []string{"id"}, Columns: []kit.SQLColumn{kit.Column[string]("id")}}, [][]any{{"a"}, {"b"}, {"c"}})
	b.Load(t, db, kit.SQLTable{Name: "item_tags", Columns: []kit.SQLColumn{kit.Column[string]("item_id").Required(), tag}}, [][]any{{"a", "Red"}, {"b", "red"}, {"c", "red"}})
	schema := &filter.ResourceSchema{
		Name: "items", PrimaryKey: []string{"id"},
		SystemFields: map[string]*filter.FieldSchema{
			"id": {ExternalName: "id", Table: "items", Column: "id", DataType: core.FieldTypeString},
		},
		Fields: map[string]*filter.FieldSchema{
			"tags": {
				ExternalName: "tags", DataType: core.FieldTypeString, Facetable: true,
				Relation: &core.RelationSchema{JoinTable: "item_tags", SourceColumns: []string{"item_id"}, TargetColumns: []string{"tag"}, OwnerKey: []string{"id"}, SourceTypes: kit.TextKey(), TargetTypes: kit.TextKey()},
			},
		},
	}
	results := relationFacets(t, b, db, schema, []filtersql.FacetRequest{{Field: "tags"}})
	assert.Equal(t, []filter.FacetBucket{{Key: "red", Count: 2}, {Key: "Red", Count: 1}}, facetBuckets(results)["tags"])
}

// relationFacets counts reqs, relation facets among them, over every row of
// schema's table on db, its relations unscoped, compiled for the dialect
// typed by db's catalog, which a relation's join reads its keys' types
// from.
func relationFacets(t *testing.T, b kit.SQLBackend, db *sql.DB, schema *filter.ResourceSchema, reqs []filtersql.FacetRequest) []filter.FacetResult {
	t.Helper()
	typed := b.Typed(t, db)
	q, err := filtersql.BuildFacetQuery(schema, typed.Dialect, "1=1", nil, reqs, filtersql.WithFacetRelationScope(filtersql.RelationScope{}))
	require.NoError(t, err)
	facets := kit.QueryFacets(t, db, q.SQL, q.Args...)
	return facets
}

// Relation facets whose relations join different owner keys each join on
// their own: a junction keyed by the owner's code counts by code, beside
// one keyed by its id, and neither borrows the other's column.
func buildFacetQueryRelationFacetsOwnKeyEach(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		schema := &filter.ResourceSchema{
			Name: "docs", PrimaryKey: []string{"id"},
			SystemFields: map[string]*filter.FieldSchema{
				"id": {ExternalName: "id", Table: "docs", Column: "id", DataType: core.FieldTypeString},
			},
			Fields: map[string]*filter.FieldSchema{
				"tags": {
					ExternalName: "tags", DataType: core.FieldTypeString, Facetable: true,
					Relation: &core.RelationSchema{JoinTable: "doc_tags", SourceColumns: []string{"doc_id"}, TargetColumns: []string{"tag"}, OwnerKey: []string{"id"}, SourceTypes: kit.TextKey(), TargetTypes: kit.TextKey()},
				},
				"labels": {
					ExternalName: "labels", DataType: core.FieldTypeString, Facetable: true,
					Relation: &core.RelationSchema{JoinTable: "doc_labels", SourceColumns: []string{"doc_code"}, TargetColumns: []string{"label"}, OwnerKey: []string{"code"}, SourceTypes: kit.TextKey(), TargetTypes: kit.TextKey()},
				},
			},
		}
		db := b.DB(t)
		text := func(name string) kit.SQLColumn {
			text := kit.Column[string](name).Required()
			return text
		}
		// d1's code is d2's id: joined on the wrong column, labels would
		// count d2's label under d1.
		b.Load(t, db, kit.SQLTable{Name: "docs", Key: []string{"id"}, Columns: []kit.SQLColumn{text("id"), text("code")}}, [][]any{{"d1", "d2"}, {"d2", "c2"}})
		b.Load(t, db, kit.SQLTable{Name: "doc_tags", Columns: []kit.SQLColumn{text("doc_id"), text("tag")}}, [][]any{{"d1", "red"}, {"d2", "red"}})
		b.Load(t, db, kit.SQLTable{Name: "doc_labels", Columns: []kit.SQLColumn{text("doc_code"), text("label")}}, [][]any{{"d2", "one"}, {"c2", "two"}, {"c2", "three"}, {"d1", "none"}})
		reqs := []filtersql.FacetRequest{{Field: "tags"}, {Field: "labels"}}
		typed := b.Typed(t, db)
		q, err := filtersql.BuildFacetQuery(schema, typed.Dialect, "1=1", nil, reqs, filtersql.WithFacetRelationScope(filtersql.RelationScope{}))
		require.NoError(t, err)
		assert.Contains(t, q.SQL, `"docs"."id" AS __owner_pk, "docs"."code" AS __owner_pk_1`)

		got := kit.BucketCounts(relationFacets(t, b, db, schema, reqs))
		assert.Equal(t, map[string]int64{"red": 2}, got["tags"])
		assert.Equal(t, map[string]int64{"one": 1, "two": 1, "three": 1}, got["labels"])
	})
}

// A relation to a key of several columns facets each target by its key's
// text (corevalue.KeyText), which the statement writes per row on PostgreSQL as
// on SQLite.
func buildFacetQueryRelationFacetTargetKeyOfSeveralColumns(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		schema := &filter.ResourceSchema{
			Name: "tags", PrimaryKey: []string{"id"},
			SystemFields: map[string]*filter.FieldSchema{
				"id": {ExternalName: "id", Table: "tags", Column: "id", DataType: core.FieldTypeString},
			},
			Fields: map[string]*filter.FieldSchema{
				"stock": {
					ExternalName: "stock", DataType: core.FieldTypeArray, Facetable: true,
					FacetSchema: &filter.FacetSchema{Type: filter.FacetTerms, Limit: 10},
					Relation: &core.RelationSchema{
						JoinTable: "stock_tags", SourceColumns: []string{"tag_id"}, TargetColumns: []string{"warehouse_id", "sku"},
						OwnerKey: []string{"id"}, SourceTypes: kit.TextKey(), TargetTypes: []core.TypeInfo{{Type: core.FieldTypeString}, {Type: core.FieldTypeString}},
					},
				},
			},
		}
		build := func(d filtersql.Dialect) (filter.FacetQuery, error) {
			query, err := filtersql.BuildFacetQuery(schema, d, "1=1", nil, []filtersql.FacetRequest{{Field: "stock"}},
				filtersql.WithFacetRelationScope(filtersql.RelationScope{}))
			return query, err
		}
		for _, tt := range []struct {
			name    string
			dialect filtersql.Dialect
			want    string
			group   string
		}{
			{"postgres", filtersql.Postgres(filtersql.PostgresConfig{}), `array_to_json(ARRAY[`, `GROUP BY ("j"."warehouse_id"::text COLLATE pg_c_utf8), ("j"."sku"::text COLLATE pg_c_utf8)`},
			{"sqlite", filtersql.SQLite(), `json_array(`, `GROUP BY (CAST("j"."warehouse_id" AS TEXT) COLLATE BINARY), (CAST("j"."sku" AS TEXT) COLLATE BINARY)`},
		} {
			t.Run(tt.name, func(t *testing.T) {
				q, err := build(tt.dialect)
				require.NoError(t, err)
				assert.Contains(t, q.SQL, tt.want)
				assert.Contains(t, q.SQL, tt.group)
			})
		}

		db := b.DB(t)
		// SQLite holds the warehouse as an integer the key's text reads;
		// PostgreSQL's column is of the key's declared type.
		stockTags := kit.SQLTable{Name: "stock_tags", Columns: []kit.SQLColumn{
			kit.Column[string]("tag_id").Required(), kit.Column[string]("warehouse_id").Required().Holding(kit.SQLite, "INTEGER"), kit.Column[string]("sku").Required(),
		}}
		b.Load(t, db, kit.SQLTable{Name: "tags", Key: []string{"id"}, Columns: []kit.SQLColumn{kit.Column[string]("id")}}, [][]any{{"red"}, {"blue"}})
		// Each column alone ties: only the whole key tells (1,a) from
		// (1,b) and (2,a).
		b.Load(t, db, stockTags, [][]any{{"red", "1", "a"}, {"blue", "1", "a"}, {"red", "1", "b"}, {"blue", "2", "a"}})
		assert.Equal(t, []filter.FacetBucket{{Key: `["1","a"]`, Count: 2}, {Key: `["1","b"]`, Count: 1}, {Key: `["2","a"]`, Count: 1}},
			facetBuckets(relationFacets(t, b, db, schema, []filtersql.FacetRequest{{Field: "stock"}}))["stock"])
	})
}

// A list column's terms facet counts each distinct element once per row,
// the rows holding it: a repeated element is one row, an absent list none.
func buildFacetQueryRoundTripListElements(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db := b.DB(t)
		table := kit.SQLTable{Name: "posts", Key: []string{"id"}, Columns: []kit.SQLColumn{kit.Column[int64]("id"), kit.Column[[]string]("tags")}}
		b.Load(t, db, table, [][]any{
			{int64(1), []string{"a", "b"}}, {int64(2), []string{"a", "a"}}, {int64(3), []string{"c", "b"}}, {int64(4), nil}, {int64(5), []string{}},
		})
		schema := &filter.ResourceSchema{Name: "posts", Fields: map[string]*filter.FieldSchema{
			"tags": {
				ExternalName: "tags", Table: "posts", Column: "tags", DataType: core.FieldTypeArray, Elem: core.FieldTypeString,
				AllowedOperators: []filter.FilterOperator{filter.OpContains}, Facetable: true,
			},
		}}
		for _, tc := range []struct {
			limit int
			want  []filter.FacetBucket
		}{
			{0, []filter.FacetBucket{{Key: "a", Count: 2}, {Key: "b", Count: 2}, {Key: "c", Count: 1}}},
			{1, []filter.FacetBucket{{Key: "a", Count: 2}}},
		} {
			results := kit.FacetQuery(t, db, b.Dialect, schema, []filtersql.FacetRequest{{Field: "tags", Limit: tc.limit}})
			assert.Equal(t, []filter.FacetResult{{Field: "tags", Buckets: tc.want}}, results, "limit %d", tc.limit)
		}

		schema.Fields["tags"].FacetSchema = &filter.FacetSchema{Type: filter.FacetTypeRange, Ranges: []filter.FacetRange{{Key: "0+", Min: new(float64(0))}}}
		_, err := filtersql.BuildFacetQuery(schema, b.Dialect, "1=1", nil, []filtersql.FacetRequest{{Field: "tags"}})
		require.Error(t, err, "a range facet over a list is refused")
	})
}

// WithFacetFrom facets the rows of a caller's FROM clause, an aliased table
// joined to another, keyed and ordered as over one table; without it the
// base reads the schema's table.
func buildFacetQueryRoundTripFacetFrom(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db := b.DB(t)
		dbtest.Exec(t, db,
			`CREATE TABLE owners (id INTEGER PRIMARY KEY, active INTEGER)`,
			`INSERT INTO owners (id, active) VALUES (1, 1), (2, 0)`)
		docs := kit.SQLTable{Name: "docs", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[int64]("id"), kit.Column[int64]("owner_id"), kit.Column[string]("status"),
			kit.Column[json.RawMessage]("doc").Holding(kit.Postgres, "JSON"), kit.Column[[]string]("tags"),
		}}
		b.Load(t, db, docs, [][]any{
			{int64(1), int64(1), "open", `{"price":10.0}`, []string{"a", "b"}},
			{int64(2), int64(1), "open", `{"price":9}`, []string{"a", "a"}},
			{int64(3), int64(1), "done", `{"price":10}`, nil},
			{int64(4), int64(2), "open", `{"price":9}`, []string{"b"}},
		})
		schema := &filter.ResourceSchema{Name: "docs", Fields: map[string]*filter.FieldSchema{
			"status": {ExternalName: "status", Table: "d", Column: "status", DataType: core.FieldTypeString, Facetable: true},
			"doc.price": {ExternalName: "doc.price", DataType: core.FieldTypeDecimal, Facetable: true,
				Path: &filter.JSONPath{Table: "d", Column: "doc", Segments: []string{"price"}, Storage: filter.StorageJSON}},
			"tags": {ExternalName: "tags", Table: "d", Column: "tags", DataType: core.FieldTypeArray, Elem: core.FieldTypeString, Facetable: true},
		}}
		reqs := []filtersql.FacetRequest{{Field: "status"}, {Field: "doc.price"}, {Field: "tags"}}
		const from = "docs d JOIN owners o ON o.id = d.owner_id"
		active := "o.active = " + b.Dialect.Placeholder(1)
		q, err := filtersql.BuildFacetQuery(schema, b.Dialect, active, []any{1}, reqs, filtersql.WithFacetFrom(from))
		require.NoError(t, err)
		require.Contains(t, q.SQL, " FROM "+from+" WHERE "+active)
		want := []filter.FacetResult{
			{Field: "status", Buckets: []filter.FacetBucket{{Key: "open", Count: 2}, {Key: "done", Count: 1}}},
			{Field: "doc.price", Buckets: []filter.FacetBucket{{Key: "10", Count: 2}, {Key: "9", Count: 1}}},
			{Field: "tags", Buckets: []filter.FacetBucket{{Key: "a", Count: 2}, {Key: "b", Count: 1}}},
		}
		assert.Equal(t, want, kit.QueryFacets(t, db, q.SQL, q.Args...), q.SQL)

		plain, err := filtersql.BuildFacetQuery(schema, b.Dialect, "1=1", nil, reqs)
		require.NoError(t, err)
		require.Contains(t, plain.SQL, ` FROM "docs" WHERE 1=1`)
	})
}

// facetBuckets is each facet's buckets by its field.
func facetBuckets(results []filter.FacetResult) map[string][]filter.FacetBucket {
	m := make(map[string][]filter.FacetBucket, len(results))
	for _, r := range results {
		m[r.Field] = r.Buckets
	}
	return m
}
