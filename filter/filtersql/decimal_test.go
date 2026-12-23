//go:build unit

package filtersql_test

import (
	"database/sql/driver"
	"net/url"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
)

// fixed is a decimal library type quarry does not recognize by shape: its
// column declares it with storage:"scalar:decimal".
type fixed struct{ text string }

func (f fixed) Value() (driver.Value, error) { return f.text, nil }

type priced struct {
	ID    string           `json:"id"    db:"id"    quarry:"filter,sort"`
	Price decimal.Decimal  `json:"price" db:"price" quarry:"filter,sort"`
	Cost  *decimal.Decimal `json:"cost"  db:"cost"  quarry:"filter,sort"`
	Fee   fixed            `json:"fee"   db:"fee"   quarry:"filter,sort" storage:"scalar:decimal"`
}

func pricedSchemas(t *testing.T) (*filter.ResourceSchema, *filter.SortSchema) {
	t.Helper()
	g := core.NewSchemaGenerator()
	fs, err := filter.GenerateFilterSchema[priced](g)
	require.NoError(t, err)
	fs.PrimaryKey = []string{"id"}
	ss, err := filter.GenerateSortSchema[priced](g)
	require.NoError(t, err)
	return fs, ss
}

func TestDecimal_SQLBindsExactNumbers(t *testing.T) {
	fs, _ := pricedSchemas(t)
	ast, err := filter.NewFilterParser(fs, nil).Parse(`{"$and":[{"price":{"$gt":"9.50"}},{"fee":{"$in":["1",2.25]}}]}`)
	require.NoError(t, err)
	tests := []struct {
		dialect filtersql.Dialect
		where   string
		args    []any
	}{
		{filtersql.Postgres(filtersql.PostgresConfig{}), `("priceds"."price" > $1::numeric AND "priceds"."fee" = ANY($2))`, []any{"9.5", `{1,2.25}`}},
		{filtersql.SQLite(), `(parse_decimal_key("priceds"."price") > parse_decimal_key(?1) AND parse_decimal_key("priceds"."fee") IN (SELECT parse_decimal_key(value) FROM json_each(?2)))`, []any{"9.5", `["1","2.25"]`}},
	}
	for _, tt := range tests {
		t.Run(tt.dialect.Name(), func(t *testing.T) {
			res, err := filtersql.NewSQLBuilder(fs, tt.dialect).Build(ast)
			require.NoError(t, err)
			assert.Equal(t, tt.where, res.Where)
			assert.Equal(t, tt.args, res.Args)
		})
	}
}

func TestDecimal_QueryParams(t *testing.T) {
	fs, _ := pricedSchemas(t)
	ast, err := queryParams(t, fs).Parse(url.Values{"price_gte": {"10.50"}, "cost": {"1", "2.0"}})
	require.NoError(t, err)
	res, err := filtersql.NewSQLBuilder(fs, filtersql.Postgres(filtersql.PostgresConfig{})).Build(ast)
	require.NoError(t, err)
	assert.Equal(t, `("priceds"."cost" = ANY($1) AND "priceds"."price" >= $2::numeric)`, res.Where)
	assert.Equal(t, []any{`{1,2}`, "10.5"}, res.Args)
}

func TestDecimal_SeekBindsExactNumbers(t *testing.T) {
	fs, ss := pricedSchemas(t)
	cur := mintCursor(t, false,
		filter.CursorField{Name: "price", Value: "9.5", Direction: filter.SortAsc},
		filter.CursorField{Name: "id", Value: "b", Direction: filter.SortAsc},
	)
	tests := []struct {
		dialect filtersql.Dialect
		where   string
	}{
		{filtersql.Postgres(filtersql.PostgresConfig{}), `("priceds"."price", "priceds"."id" COLLATE pg_c_utf8) > ($1::numeric, $2)`},
		{filtersql.SQLite(), `(parse_decimal_key("priceds"."price"), "priceds"."id") > (parse_decimal_key(?1), ?2 COLLATE BINARY)`},
	}
	for _, tt := range tests {
		t.Run(tt.dialect.Name(), func(t *testing.T) {
			res, err := mustListQuery(t, fs, ss, tt.dialect).Build(filtersql.ListSort("price,id"), filtersql.ListCursor(cur))
			require.NoError(t, err)
			assert.Contains(t, res.Where, tt.where)
			assert.Equal(t, []any{"9.5", "b"}, res.Args)
		})
	}
}
