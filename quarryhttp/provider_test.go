//go:build unit

package quarryhttp_test

import (
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/providertest"
)

// onSQLite is the provider the tests' resources compile for: the handlers
// under test parse requests and write answers, and run no statement.
var onSQLite = providertest.Compile(filtersql.SQLiteDialect{}) //nolint:gochecknoglobals // one provider: Relate joins resources of one provider only
