//go:build integration

package values

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dialect"
)

// Each literal is selected as the database reads it, so a label that a
// filter writes into a statement is its own.
func quoteLiteralReadsAsItself(t *testing.T, engine kit.Engine) {
	// What a string literal must escape: single quotes, which every literal
	// doubles, and backslashes, which PostgreSQL and CockroachDB read as
	// escapes in the escape string a literal holding one is written as.
	literals := []string{"", "plain", "it's ''", `back\slash`, `\`, `\'`, `a\'b''c\\`, `q"u\o'te`}
	b := kit.SQLBackendOf(engine)
	quote := dialect.Postgres{}.QuoteLiteral
	switch b.Engine {
	case kit.SQLite:
		quote = dialect.SQLite{}.QuoteLiteral
	case kit.Cockroach:
		quote = dialect.Cockroach{}.QuoteLiteral
	}
	db := b.DB(t)
	for _, s := range literals {
		var got string
		require.NoError(t, db.QueryRowContext(t.Context(), "SELECT "+quote(s)).Scan(&got), s)
		assert.Equal(t, s, got, quote(s))
	}
}
