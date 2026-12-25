//go:build unit

package filtersql

import (
	"database/sql/driver"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryerr"
)

// joinedWords is a list that writes its column as comma-separated text.
type joinedWords []string

func (w joinedWords) Value() (driver.Value, error) {
	text := strings.Join(w, ",")
	return text, nil
}

type joinedRow struct {
	ID    string      `json:"id"    quarry:"filter"`
	Words joinedWords `json:"words" quarry:"filter,facet"`
}

// A condition on the elements of a list that writes itself compiles only
// where the dialect's catalog declares its column a native array, which
// holds the elements: SQLite declares none, and a dialect whose catalog
// lacks the table cannot tell, so it names the check that reads it. The
// NULL tests read the column whole and need no catalog.
func TestElementsHeld_TheCatalogDecidesAList(t *testing.T) {
	schema, err := filter.GenerateFilterSchema[joinedRow](core.NewSchemaGenerator(core.WithSQLTableName("items")))
	require.NoError(t, err)
	holding := func(base string) core.Catalog {
		catalog := core.Catalog{"items": {"words": {Type: base, Base: base}}}
		return catalog
	}
	tests := []struct {
		name string
		d    Dialect
		op   filter.FilterOperator
		// code is the refusal's, "" where the condition compiles; unchecked
		// reports an error wrapping core.ErrCatalogUnchecked instead.
		code      quarryerr.Code
		unchecked bool
	}{
		{name: "SQLite", d: SQLite(), op: filter.OpContains, code: quarryerr.CodeInvalidOperator},
		{name: "SQLite's NULL test", d: SQLite(), op: filter.OpNotNull},
		{name: "PostgreSQL without a catalog", d: Postgres(PostgresConfig{}), op: filter.OpContains, unchecked: true},
		{name: "PostgreSQL over text", d: Postgres(PostgresConfig{}).WithCatalog(holding("text")), op: filter.OpContains, code: quarryerr.CodeInvalidOperator},
		{name: "PostgreSQL over text[]", d: Postgres(PostgresConfig{}).WithCatalog(holding("text[]")), op: filter.OpContains},
		{name: "PostgreSQL's $some over text", d: Postgres(PostgresConfig{}).WithCatalog(holding("text")), op: filter.OpSome, code: quarryerr.CodeInvalidOperator},
		{name: "CockroachDB without a catalog", d: Cockroach(CockroachConfig{}), op: filter.OpContains, unchecked: true},
		{name: "CockroachDB over text[]", d: Cockroach(CockroachConfig{}).WithCatalog(holding("text[]")), op: filter.OpContains},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := &filter.FilterNode{Field: schema.Fields["words"], Op: tt.op}
			if tt.op == filter.OpContains {
				node.Value = []any{"x"}
			}
			_, err := NewSQLBuilder(schema, tt.d).Build(&filter.FilterAST{Root: node})
			switch {
			case tt.unchecked:
				require.ErrorIs(t, err, core.ErrCatalogUnchecked)
			case tt.code != "":
				refusal, ok := errors.AsType[*quarryerr.Error](err)
				require.True(t, ok, "%v", err)
				assert.Equal(t, tt.code.String(), refusal.Code)
				assert.Contains(t, refusal.Message, `the field is stored as the text its value writes for itself, which need not be an array`)
				assert.NotContains(t, refusal.Message, "ColumnType", "the declaration is the server author's")
			default:
				require.NoError(t, err)
			}
		})
	}
}
