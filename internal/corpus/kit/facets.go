//go:build integration

package kit

import (
	"database/sql"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/filter/filtertest"
	"github.com/ashtonian/quarry/internal/dbtest"
)

// FacetCounts counts fields' facets over schema's whole table on db in one
// facet query: each field's bucket keys and their counts.
func FacetCounts(t *testing.T, db *sql.DB, dialect filtersql.Dialect, schema *filter.ResourceSchema, fields ...string) map[string]map[string]int64 {
	t.Helper()
	reqs := make([]filtersql.FacetRequest, len(fields))
	for i, f := range fields {
		reqs[i] = filtersql.FacetRequest{Field: f}
	}
	counts := BucketCounts(FacetQuery(t, db, dialect, schema, reqs))
	return counts
}

// FacetQuery runs reqs over schema's whole table on db in one facet query.
func FacetQuery(t *testing.T, db *sql.DB, dialect filtersql.Dialect, schema *filter.ResourceSchema, reqs []filtersql.FacetRequest) []filter.FacetResult {
	t.Helper()
	q, err := filtersql.BuildFacetQuery(schema, dialect, "1=1", nil, reqs)
	require.NoError(t, err)
	query := QueryFacets(t, db, q.SQL, q.Args...)
	return query
}

// QueryFacets runs a facet query on db and reads its facets.
func QueryFacets(t *testing.T, db dbtest.Queryer, query string, args ...any) []filter.FacetResult {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query, args...)
	require.NoError(t, err, query)
	defer func() { require.NoError(t, rows.Close()) }()
	results, err := filtersql.ScanFacetUnion(rows)
	require.NoError(t, err, query)
	require.NoError(t, rows.Err(), query)
	return results
}

// BucketCounts is each facet's bucket keys and their counts.
func BucketCounts(results []filter.FacetResult) map[string]map[string]int64 {
	got := map[string]map[string]int64{}
	for _, r := range results {
		got[r.Field] = map[string]int64{}
		for _, b := range r.Buckets {
			got[r.Field][b.Key] = b.Count
		}
	}
	return got
}

// FacetsOfTenant runs reqs over the rows of schema's table on db whose
// tenant_id is tenant, relations held to scope.
func FacetsOfTenant(t *testing.T, b SQLBackend, db *sql.DB, schema *filter.ResourceSchema, tenant string, scope filtersql.RelationScope, reqs ...filtersql.FacetRequest) []filter.FacetResult {
	t.Helper()
	typed := b.Typed(t, db)
	q, err := filtersql.BuildFacetQuery(schema, typed.Dialect, schema.Name+".tenant_id = "+b.Dialect.Placeholder(1), []any{tenant}, reqs,
		filtersql.WithFacetRelationScope(scope))
	require.NoError(t, err)
	ofTenant := QueryFacets(t, db, q.SQL, q.Args...)
	return ofTenant
}

// TextKey types a relation column holding a string key.
func TextKey() []core.TypeInfo {
	types := []core.TypeInfo{{Type: core.FieldTypeString}}
	return types
}

// LoadPathRecords writes filtertest.PathRecords into path_records on a
// fresh database of b, its documents held as schema declares them, and
// returns the provider over it and the test's own handle on it.
func LoadPathRecords(t *testing.T, b SQLBackend, schema *filter.ResourceSchema) (*quarry.Provider, *sql.DB) {
	t.Helper()
	p, db := b.Open(t)
	table := SchemaTable(schema)
	b.Load(t, db, table, RecordRows(t, table, filtertest.PathRecords()))
	return p, db
}

// PathSchema is filtertest.PathSchema with its documents held as storage,
// or as the schema declares them for none.
func PathSchema(t *testing.T, storage filter.JSONStorage) *filter.ResourceSchema {
	t.Helper()
	schema, err := filtertest.PathSchema()
	require.NoError(t, err)
	if storage != "" {
		schema = withStorage(t, schema, storage)
	}
	return schema
}

// withStorage declares the fixture's documents held as storage.
func withStorage(t *testing.T, s *filter.ResourceSchema, storage filter.JSONStorage) *filter.ResourceSchema {
	t.Helper()
	out := *s
	out.Fields = map[string]*filter.FieldSchema{}
	for n, f := range s.Fields {
		c := *f
		if c.Path != nil {
			p := *c.Path
			p.Storage = storage
			c.Path = &p
		} else if core.IsDocument(c.DataType) {
			c.Storage = storage
		}
		out.Fields[n] = &c
	}
	resourceSchema := &out
	return resourceSchema
}

// RefusesFloat32Terms reports whether d refuses a terms facet on values of
// type t: CockroachDB, which has no float32 to render a float32's key from
// (filtersql.Cockroach).
func RefusesFloat32Terms(d filtersql.Dialect, t core.TypeInfo) bool {
	cockroach := filtersql.KindOf(d) == filtersql.KindCockroach
	elem := t.Type
	if elem == core.FieldTypeArray {
		elem = t.Elem
	}
	ok := cockroach && elem == core.FieldTypeFloat && t.NumberKind == reflect.Float32
	return ok
}
