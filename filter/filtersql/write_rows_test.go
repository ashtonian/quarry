//go:build unit

package filtersql_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/sqlwrite"
)

// An update's rows are one array per column and per text, whose FROM item is
// the same for any number of them, on PostgreSQL and CockroachDB, and a VALUES
// list in the statement's WITH clause on SQLite.
func TestUpdateRows_ReadsARowPerRowItWrites(t *testing.T) {
	catalog := core.Catalog{"items": {"id": {Type: "bigint", Base: "bigint"}, "cost": {Type: "numeric", Base: "numeric"}}}
	columns := []string{"id", "cost"}
	types := []core.TypeInfo{{Type: core.FieldTypeInt}, {Type: core.FieldTypeDecimal}}
	rows := [][]any{{int64(1), "1.50", `{"a":1}`}, {int64(2), nil, `{"b":2}`}}
	arrays := "unnest($1::bigint[], $2::text[], $3::text[]) AS r(r_value1, r_value2, r_text1)"
	for _, tt := range []struct {
		name     string
		dialect  filtersql.Dialect
		with     string
		from     string
		cost     string
		params   int
		firstArg any
	}{
		{"postgres", filtersql.Postgres(filtersql.PostgresConfig{}), "", arrays, "r_value2::numeric", 3, []int64{1, 2}},
		{"cockroachdb", filtersql.Cockroach(filtersql.CockroachConfig{}), "", arrays, "r_value2::numeric", 3, []int64{1, 2}},
		{
			"sqlite", filtersql.SQLite(),
			"WITH r(r_value1, r_value2, r_text1) AS (VALUES (?, ?, ?), (?, ?, ?))", "r",
			"r_value2", 6, int64(1),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d, err := sqlwrite.Of(tt.dialect.WithCatalog(catalog))
			require.NoError(t, err)
			written, err := d.UpdateRows("items", "r", columns, types, 1)
			require.NoError(t, err)
			require.NotNil(t, written)
			assert.Equal(t, tt.with, written.With(len(rows)))
			assert.Equal(t, tt.from, written.From())
			assert.Equal(t, "r_value1", written.Value(0))
			assert.Equal(t, tt.cost, written.Value(1))
			assert.Equal(t, "r_text1", dialect.RowText("r", 1))
			assert.Equal(t, tt.params, written.Params(len(rows)))
			args, err := written.Args(rows)
			require.NoError(t, err)
			require.Len(t, args, tt.params)
			assert.Equal(t, tt.firstArg, args[0])
		})
	}
}

// An array's type is its column's, so PostgreSQL writes no several rows of a
// column the catalog does not declare.
func TestUpdateRows_NeedsEveryColumnDeclared(t *testing.T) {
	columns, types := []string{"id"}, []core.TypeInfo{{Type: core.FieldTypeInt}}
	for _, catalog := range []core.Catalog{nil, {}, {"items": {"other": {Type: "text", Base: "text"}}}} {
		d, err := sqlwrite.Of(filtersql.Postgres(filtersql.PostgresConfig{}).WithCatalog(catalog))
		require.NoError(t, err)
		written, err := d.UpdateRows("items", "r", columns, types, 0)
		require.NoError(t, err)
		assert.Nil(t, written)
	}
}
