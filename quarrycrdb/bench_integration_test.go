//go:build integration

package quarrycrdb_test

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarrycrdb"
	"github.com/ashtonian/quarry/quarrycrdb/internal/crdbtest"
)

// BenchmarkTypedWrites creates and updates batches of rows of int8, float8,
// numeric, timestamptz, date, uuid and boolean columns on the CockroachDB test
// server (quarrytest.BenchTypedWrites).
func BenchmarkTypedWrites(b *testing.B) {
	pool := crdbtest.Pool(b)
	ctx := crdbtest.Context(b)
	_, err := pool.Exec(ctx, quarrytest.TypedTable)
	if err != nil {
		b.Fatal(err)
	}
	p, err := quarrycrdb.New(ctx, pool)
	if err != nil {
		b.Fatal(err)
	}
	quarrytest.BenchTypedWrites(b, p)
}

// BenchmarkTypedReads lists rows of a column of each scalar type CockroachDB
// sends in a binary form, from its test server (quarrytest.BenchTypedReads).
func BenchmarkTypedReads(b *testing.B) {
	pool := crdbtest.Pool(b)
	ctx := crdbtest.Context(b)
	_, err := pool.Exec(ctx, quarrytest.TypedReads())
	if err != nil {
		b.Fatal(err)
	}
	p, err := quarrycrdb.New(ctx, pool)
	if err != nil {
		b.Fatal(err)
	}
	quarrytest.BenchTypedReads(b, p)
}

// BenchmarkDistantWrites creates, updates and deletes a row on the CockroachDB
// test server with a network's delay added to each round trip
// (quarrytest.BenchDistantWrites).
func BenchmarkDistantWrites(b *testing.B) {
	p, wire := distantProvider(b, quarrytest.DistantTables)
	quarrytest.BenchDistantWrites(b, p, wire)
}

// BenchmarkDistantReads lists and gets rows with their related ones on the
// CockroachDB test server with a network's delay added to each round trip
// (quarrytest.BenchDistantReads).
func BenchmarkDistantReads(b *testing.B) {
	p, wire := distantProvider(b, quarrytest.DistantRelations)
	quarrytest.BenchDistantReads(b, p, wire)
}

// distantProvider is a provider on a fresh database holding what tables
// creates, and the wire its connections are over.
func distantProvider(b *testing.B, tables string) (*quarry.Provider, *dbtest.Wire) {
	b.Helper()
	wire := &dbtest.Wire{}
	config := crdbtest.PoolConfig(b)
	config.ConnConfig.DialFunc = wire.Dial(config.ConnConfig.DialFunc)
	ctx := crdbtest.Context(b)
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(pool.Close)
	for statement := range strings.SplitSeq(tables, ";\n") {
		_, err = pool.Exec(ctx, statement)
		if err != nil {
			b.Fatal(err)
		}
	}
	p, err := quarrycrdb.New(ctx, pool)
	if err != nil {
		b.Fatal(err)
	}
	return p, wire
}
