//go:build integration

package quarrycrdb_test

import (
	"testing"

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
