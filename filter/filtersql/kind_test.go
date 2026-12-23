//go:build unit

package filtersql

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// embedding is a dialect an application wraps.
type embedding struct{ Dialect }

// KindOf names the database each constructor's dialect compiles for, and
// reads it through a type that embeds the dialect, so application SQL
// switches on a wrapped dialect as on the dialect itself.
func TestKindOf(t *testing.T) {
	for _, tt := range []struct {
		name string
		d    Dialect
		want Kind
	}{
		{"postgres", Postgres(PostgresConfig{}), KindPostgres},
		{"cockroachdb", Cockroach(CockroachConfig{}), KindCockroach},
		{"sqlite", SQLite(), KindSQLite},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, KindOf(tt.d))
			assert.Equal(t, tt.want, KindOf(embedding{Dialect: tt.d}))
			assert.Equal(t, tt.name, tt.want.String())
		})
	}
}
