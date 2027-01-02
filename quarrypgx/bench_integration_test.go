//go:build integration

package quarrypgx_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/internal/routebench"
	"github.com/ashtonian/quarry/quarrypgx"
	"github.com/ashtonian/quarry/quarrypgx/internal/pgtest"
)

// BenchmarkListPartial lists a page of wide rows from the PostgreSQL test
// server, whole and under a field mask, through List and ListPartial
// (quarrytest.BenchWideLists): the columns a list reads cross the network
// and are decoded and scanned.
func BenchmarkListPartial(b *testing.B) {
	pool := pgtest.PostgresPool(b)
	ctx := pgtest.Context(b)
	_, err := pool.Exec(ctx, quarrytest.WideTable("JSONB"))
	if err != nil {
		b.Fatal(err)
	}
	insert := quarrytest.WideInsert(func(n int) string {
		placeholder := "$" + strconv.Itoa(n)
		return placeholder
	})
	batch := &pgx.Batch{}
	for i := range 1000 {
		batch.Queue(insert, quarrytest.WideValues(b, i)...)
	}
	err = pool.SendBatch(ctx, batch).Close()
	if err != nil {
		b.Fatal(err)
	}
	p, err := quarrypgx.New(ctx, pool)
	if err != nil {
		b.Fatal(err)
	}
	quarrytest.BenchWideLists(b, quarry.MustNew[quarrytest.WideRow](p, "wide_rows", quarry.PageSize(100, 100)))
}

// BenchmarkListExpand lists a page of owners with their children from the
// PostgreSQL test server, as keys, as keys and then the children's own
// list, and as an expansion, whole and under a mask
// (quarrytest.BenchExpandLists): each statement a round trip.
func BenchmarkListExpand(b *testing.B) {
	quarrytest.BenchExpandLists(b, benchProvider(b))
}

// BenchmarkStages lists and updates owners on the PostgreSQL test server
// on a provider without an observer and on one observed by a counter
// (quarrytest.BenchStages): what reporting the stages costs.
func BenchmarkStages(b *testing.B) {
	b.Run("unobserved", func(b *testing.B) { quarrytest.BenchStages(b, quarrytest.BenchStageOwners(b, benchProvider(b))) })
	b.Run("observed", func(b *testing.B) {
		counter := &quarrytest.StageCounter{}
		quarrytest.BenchStages(b, quarrytest.BenchStageOwners(b, benchProvider(b, quarrypgx.Observer(counter))))
		ended := counter.Ended()
		if ended == 0 {
			b.Fatal("no stage was observed")
		}
	})
}

// BenchmarkRoutes serves a resource's routes over the PostgreSQL test server,
// each from the HTTP request to its answer (routebench.Run).
func BenchmarkRoutes(b *testing.B) {
	pool := pgtest.PostgresPool(b)
	ctx := pgtest.Context(b)
	for _, statement := range routebench.Table("JSONB", "TIMESTAMPTZ") {
		_, err := pool.Exec(ctx, statement)
		if err != nil {
			b.Fatal(err)
		}
	}
	p, err := quarrypgx.New(ctx, pool)
	if err != nil {
		b.Fatal(err)
	}
	routebench.Run(b, p)
}

// BenchmarkTypedWrites creates and updates batches of rows of int8, float8,
// numeric, timestamptz, date, uuid and boolean columns on the PostgreSQL test
// server (quarrytest.BenchTypedWrites).
func BenchmarkTypedWrites(b *testing.B) {
	pool := pgtest.PostgresPool(b)
	ctx := pgtest.Context(b)
	_, err := pool.Exec(ctx, quarrytest.TypedTable)
	if err != nil {
		b.Fatal(err)
	}
	p, err := quarrypgx.New(ctx, pool)
	if err != nil {
		b.Fatal(err)
	}
	quarrytest.BenchTypedWrites(b, p)
}

// benchProvider is the provider over a fresh schema of the test server
// holding the owners and children quarrytest.ExpandBenchData holds.
func benchProvider(b *testing.B, opts ...quarrypgx.Option) *quarry.Provider {
	b.Helper()
	pool := pgtest.PostgresPool(b)
	ctx := pgtest.Context(b)
	for _, table := range quarrytest.ExpandBenchTables(filtersql.Postgres(filtersql.PostgresConfig{}).CodePointOrder) {
		_, err := pool.Exec(ctx, table)
		if err != nil {
			b.Fatal(err)
		}
	}
	batch := &pgx.Batch{}
	for insert, rows := range quarrytest.ExpandBenchRows(func(n int) string {
		placeholder := "$" + strconv.Itoa(n)
		return placeholder
	}) {
		for _, row := range rows {
			batch.Queue(insert, row...)
		}
	}
	err := pool.SendBatch(ctx, batch).Close()
	if err != nil {
		b.Fatal(err)
	}
	p, err := quarrypgx.New(ctx, pool, opts...)
	if err != nil {
		b.Fatal(err)
	}
	return p
}

// BenchmarkTypedReads lists rows of a column of each scalar type PostgreSQL
// sends in a binary form, from its test server (quarrytest.BenchTypedReads).
func BenchmarkTypedReads(b *testing.B) {
	pool := pgtest.PostgresPool(b)
	ctx := pgtest.Context(b)
	_, err := pool.Exec(ctx, quarrytest.TypedReads())
	if err != nil {
		b.Fatal(err)
	}
	p, err := quarrypgx.New(ctx, pool)
	if err != nil {
		b.Fatal(err)
	}
	quarrytest.BenchTypedReads(b, p)
}

// BenchmarkDistantWrites creates, updates and deletes a row on the PostgreSQL
// test server with a network's delay added to each round trip
// (quarrytest.BenchDistantWrites).
func BenchmarkDistantWrites(b *testing.B) {
	p, wire := distantProvider(b, quarrytest.DistantTables)
	quarrytest.BenchDistantWrites(b, p, wire)
}

// BenchmarkDistantReads lists and gets rows with their related ones on the
// PostgreSQL test server with a network's delay added to each round trip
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
	config := pgtest.PostgresPoolConfig(b)
	config.ConnConfig.DialFunc = wire.Dial(config.ConnConfig.DialFunc)
	ctx := pgtest.Context(b)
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
	p, err := quarrypgx.New(ctx, pool)
	if err != nil {
		b.Fatal(err)
	}
	return p, wire
}
