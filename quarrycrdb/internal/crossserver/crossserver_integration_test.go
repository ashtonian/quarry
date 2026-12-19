//go:build integration

// Package crossserver_test holds the provider's test that needs a PostgreSQL
// server beside its CockroachDB one. It is a package of its own so that running
// it does not compile the corpus, which quarrycrdb's other integration tests
// link and which takes about 6 GB.
package crossserver_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/internal/pgxconn/pgxtest"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/quarrycrdb"
	"github.com/ashtonian/quarry/quarrycrdb/internal/crdbtest"
)

// postgres is the PostgreSQL test server, which the provider refuses.
var postgres = pgxtest.NewServer(pgxtest.PostgresDSNEnv, pgxtest.RequirePostgresEnv, nil) //nolint:gochecknoglobals // one setup per test process for the server

// New, and Open through it, refuse a PostgreSQL server, which answers the
// same protocol and would run the provider's SQL with other results,
// naming the provider that opens it, as a writer or a reader. The test runs where both servers are
// set (make test-quarry-cross-server).
func TestNew_RefusesAPostgreSQLServer(t *testing.T) {
	const refusal = "quarrycrdb: the server is PostgreSQL, not CockroachDB; open it with quarrypgx"
	_, err := quarrycrdb.New(crdbtest.Context(t), postgres.Pool(t))
	require.EqualError(t, err, refusal)
	cfg := providertest.Defaults[quarrycrdb.Config](t)
	cfg.DSN = os.Getenv(pgxtest.PostgresDSNEnv)
	opened, err := quarrycrdb.Open(crdbtest.Context(t), cfg)
	require.EqualError(t, err, refusal)
	assert.Nil(t, opened)

	const readerRefusal = "quarrycrdb: reader: the server is PostgreSQL, not CockroachDB; open it with quarrypgx"
	_, err = quarrycrdb.New(crdbtest.Context(t), crdbtest.Pool(t), quarrycrdb.Reader(postgres.Pool(t)))
	require.EqualError(t, err, readerRefusal)
	cfg.DSN = os.Getenv(pgxtest.CockroachDSNEnv)
	cfg.Reader.DSN = os.Getenv(pgxtest.PostgresDSNEnv)
	opened, err = quarrycrdb.Open(crdbtest.Context(t), cfg)
	require.EqualError(t, err, readerRefusal)
	assert.Nil(t, opened)
}
