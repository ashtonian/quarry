//go:build unit

package filtersql_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
)

// TestBuild_TellsSQLiteWhatFindsTheRows covers which conjunctions count as a
// list of keys: the plans they get are the corpus's (KeyLists_…).
func TestBuild_TellsSQLiteWhatFindsTheRows(t *testing.T) {
	field := func(name string) *filter.FieldSchema {
		f := &filter.FieldSchema{ExternalName: name, Table: "docs", Column: name, DataType: core.FieldTypeString}
		return f
	}
	eq := func(name string) *filter.FilterNode {
		node := &filter.FilterNode{Field: field(name), Op: filter.OpEq, Value: "v"}
		return node
	}
	in := func(name string) *filter.FilterNode {
		node := &filter.FilterNode{Field: field(name), Op: filter.OpIn, Value: []any{"a", "b"}}
		return node
	}
	keysIn := func(names ...string) *filter.FilterNode {
		fields := make([]*filter.FieldSchema, len(names))
		key := make(core.Key, len(names))
		for i, name := range names {
			fields[i], key[i] = field(name), "k"
		}
		node := &filter.FilterNode{Op: filter.OpKeyIn, Keys: &filter.KeySet{Table: "docs", Fields: fields, Keys: []core.Key{key}}}
		return node
	}
	and := func(children ...*filter.FilterNode) *filter.FilterNode {
		node := &filter.FilterNode{Op: filter.OpAnd, Children: children}
		return node
	}
	decimalIn := in("id")
	decimalIn.Field.DataType = core.FieldTypeDecimal
	decimalIn.Value = []any{"1.5", "2"}
	live := &filter.FilterNode{Field: field("deleted_at"), Op: filter.OpNull, Value: true}
	const (
		idIn   = `"docs"."id" IN (SELECT +value AS v FROM json_each(?1))`
		tenant = `"docs"."tenant_id" = ?2`
		status = `"docs"."status" = ?3`
	)
	for _, tt := range []struct {
		name string
		key  []string
		root *filter.FilterNode
		want string
	}{
		{
			name: "the key under a tenant", key: []string{"id"}, root: and(eq("status"), and(eq("tenant_id"), in("id"))),
			want: `(likelihood(` + idIn + `, 0.000001) AND likely(` + tenant + `) AND +(` + status + `))`,
		},
		{
			name: "the rest of a key beside the tenant", key: []string{"tenant_id", "id"}, root: and(eq("tenant_id"), in("id")),
			want: `(likelihood(` + idIn + `, 0.000001) AND likely(` + tenant + `))`,
		},
		{
			name: "a key of several columns whole", key: []string{"tenant_id", "id"}, root: and(eq("tenant_id"), keysIn("tenant_id", "id")),
			want: `(("docs"."tenant_id", "docs"."id") IN (SELECT json_extract(value, '$[0]'), json_extract(value, '$[1]') FROM json_each(?1)) AND +(` + tenant + `))`,
		},
		{
			name: "a unique constraint beside the tenant", key: []string{"id"}, root: and(eq("tenant_id"), in("slug")),
			want: `(likelihood("docs"."slug" IN (SELECT +value AS v FROM json_each(?1)), 0.000001) AND likely(` + tenant + `))`,
		},
		{
			name: "a constraint on live rows with their test", key: []string{"id"}, root: and(live, in("code")),
			want: `("docs"."code" IN (SELECT +value AS v FROM json_each(?1)) AND likely("docs"."deleted_at" IS NULL))`,
		},
		{
			name: "a constraint on live rows without it", key: []string{"id"}, root: and(eq("status"), in("code")),
			want: `("docs"."status" = ?1 AND "docs"."code" IN (SELECT +value AS v FROM json_each(?2)))`,
		},
		{
			name: "part of a key", key: []string{"site", "id"}, root: and(eq("tenant_id"), in("id")),
			want: `("docs"."tenant_id" = ?1 AND "docs"."id" IN (SELECT +value AS v FROM json_each(?2)))`,
		},
		{
			name: "a column that is no key", key: []string{"id"}, root: and(eq("tenant_id"), in("status")),
			want: `("docs"."tenant_id" = ?1 AND "docs"."status" IN (SELECT +value AS v FROM json_each(?2)))`,
		},
		{
			name: "a decimal key, which its index does not serve", key: []string{"id"}, root: and(eq("tenant_id"), decimalIn),
			want: `("docs"."tenant_id" = ?1 AND parse_decimal_key("docs"."id") IN (SELECT parse_decimal_key(value) FROM json_each(?2)))`,
		},
		{
			name: "a list of keys alone", key: []string{"id"}, root: in("id"),
			want: idIn,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			schema := &filter.ResourceSchema{
				Name: "docs", PrimaryKey: tt.key, TenantColumn: "tenant_id",
				Unique: []filter.UniqueColumns{{Columns: []string{"slug"}}, {Columns: []string{"code"}, LiveOn: "deleted_at"}},
			}
			sqlite, err := filtersql.NewSQLBuilder(schema, filtersql.SQLite()).Build(&filter.FilterAST{Root: tt.root})
			require.NoError(t, err)
			assert.Equal(t, tt.want, sqlite.Where)

			// PostgreSQL's conditions stand as the filter has them.
			postgres, err := filtersql.NewSQLBuilder(schema, filtersql.Postgres(filtersql.PostgresConfig{})).Build(&filter.FilterAST{Root: tt.root})
			require.NoError(t, err)
			assert.NotContains(t, postgres.Where, "likel")
			assert.NotContains(t, postgres.Where, "+(")
		})
	}
}
