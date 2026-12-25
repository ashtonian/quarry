//go:build unit || concurrency

package quarrysql_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/quarrysql"
)

// The aggregates add and order numbers exactly, as SQLite's own, which round
// them to doubles, do not.
func TestAggregates_AreExact(t *testing.T) {
	require.NoError(t, quarrysql.Register())
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	const rows = `(VALUES ('100000000000000000000'), ('0.00000000000000000001'), (NULL), ('-100000000000000000000'), ('0.1'), (0.2))`
	var sum, least, greatest, average string
	err = db.QueryRowContext(t.Context(), "SELECT "+
		quarrysql.SumFunc+"(column1), "+quarrysql.MinFunc+"(column1), "+quarrysql.MaxFunc+"(column1), "+
		quarrysql.AverageFunc+"("+quarrysql.SumFunc+"(column1), count(column1)) FROM "+rows).Scan(&sum, &least, &greatest, &average)
	require.NoError(t, err)
	assert.Equal(t, "0.30000000000000000001", sum)
	assert.Equal(t, "-100000000000000000000", least)
	assert.Equal(t, "100000000000000000000", greatest)
	assert.Equal(t, "0.06", average)

	var none, noneLeast sql.NullString
	err = db.QueryRowContext(t.Context(), "SELECT "+quarrysql.SumFunc+"(column1), "+quarrysql.MinFunc+"(column1) FROM (VALUES (NULL))").Scan(&none, &noneLeast)
	require.NoError(t, err)
	assert.False(t, none.Valid, "a sum of no value is NULL")
	assert.False(t, noneLeast.Valid)

	var bucket string
	err = db.QueryRowContext(t.Context(), "SELECT "+quarrysql.BucketFunc+"('-7', '5')").Scan(&bucket)
	require.NoError(t, err)
	assert.Equal(t, "-10", bucket)
}
