//go:build unit

package filtersql_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/sqlwrite"
)

// Each database has one form that reads the rows once. SQLite's plan does not
// say when it reads them again (for a NOT IN, at every key it does not find),
// so the text is what holds it.
func TestNoneOf_ReadsTheRowsOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		dialect filtersql.Dialect
		want    string
	}{
		"PostgreSQL": {filtersql.Postgres(filtersql.PostgresConfig{}), `NOT EXISTS (SELECT 1 FROM given WHERE ok AND g.a = s.a AND g.b = s.b)`},
		"SQLite":     {filtersql.SQLite(), `((s.a, s.b) IN (SELECT g.a, g.b FROM given WHERE ok)) IS NOT TRUE`},
	} {
		t.Run(name, func(t *testing.T) {
			d, err := sqlwrite.Of(tc.dialect)
			require.NoError(t, err)
			none := d.NoneOf([]string{"s.a", "s.b"}, []string{"g.a", "g.b"}, core.PairRows{From: " FROM given", Where: []string{"ok"}})
			assert.Equal(t, tc.want, none)
		})
	}
}
