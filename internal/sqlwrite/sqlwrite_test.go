//go:build unit

package sqlwrite

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/filter/filtersql"
)

// Of asserts a dialect's write methods, which no compiler checks for a type
// filtersql does not export: each constructor's dialect has them all.
func TestOf_EveryDialectRendersWrites(t *testing.T) {
	for _, tt := range []struct {
		name string
		d    filtersql.Dialect
	}{
		{"postgres", filtersql.Postgres(filtersql.PostgresConfig{})},
		{"cockroach", filtersql.Cockroach(filtersql.CockroachConfig{})},
		{"sqlite", filtersql.SQLite()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, err := Of(tt.d)
			require.NoError(t, err)
			assert.Equal(t, tt.d, w)
		})
	}

	_, err := Of(nil)
	require.Error(t, err)
}

// embedding is a dialect an application wraps.
type embedding struct{ filtersql.Dialect }

// A write refuses a type that embeds a dialect, and names it: the type has
// the embedded interface's methods, which the write contract's are not among.
func TestOf_RefusesATypeThatEmbedsADialect(t *testing.T) {
	_, err := Of(embedding{Dialect: filtersql.SQLite()})
	require.ErrorContains(t, err, "sqlwrite.embedding renders no write SQL")
}
