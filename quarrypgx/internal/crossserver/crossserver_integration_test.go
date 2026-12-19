//go:build integration

// Package crossserver_test holds the provider's test that needs a CockroachDB
// server beside its PostgreSQL one. It is a package of its own so that running
// it does not compile the corpus, which quarrypgx's other integration tests
// link and which takes about 6 GB.
package crossserver_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/internal/pgxconn/pgxtest"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/quarrypgx"
	"github.com/ashtonian/quarry/quarrypgx/internal/pgtest"
)

// cockroach is the CockroachDB test server, which the provider refuses.
var cockroach = pgxtest.NewServer(pgxtest.CockroachDSNEnv, pgxtest.RequireCockroachEnv, nil) //nolint:gochecknoglobals // one setup per test process for the server

// New, and Open through it, refuse a CockroachDB server, which answers
// PostgreSQL's protocol and would run the provider's SQL with other
// results, naming the provider that opens it, as a writer or a reader. The test runs where both
// servers are set (make test-quarry-cross-server).
func TestNew_RefusesACockroachDBServer(t *testing.T) {
	const refusal = "quarrypgx: the server is CockroachDB, not PostgreSQL; open it with quarrycrdb"
	_, err := quarrypgx.New(pgtest.Context(t), cockroach.Pool(t))
	require.EqualError(t, err, refusal)
	cfg := providertest.Defaults[quarrypgx.Config](t)
	cfg.DSN = os.Getenv(pgxtest.CockroachDSNEnv)
	opened, err := quarrypgx.Open(pgtest.Context(t), cfg)
	require.EqualError(t, err, refusal)
	assert.Nil(t, opened)

	const readerRefusal = "quarrypgx: reader: the server is CockroachDB, not PostgreSQL; open it with quarrycrdb"
	_, err = quarrypgx.New(pgtest.Context(t), pgtest.PostgresPool(t), quarrypgx.Reader(cockroach.Pool(t)))
	require.EqualError(t, err, readerRefusal)
	cfg.DSN = os.Getenv(pgxtest.PostgresDSNEnv)
	cfg.Reader.DSN = os.Getenv(pgxtest.CockroachDSNEnv)
	opened, err = quarrypgx.Open(pgtest.Context(t), cfg)
	require.EqualError(t, err, readerRefusal)
	assert.Nil(t, opened)
}
