//go:build unit || integration

package quarrytest

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/rowtype"
)

// typedReadRows are the rows of each table of TypedReads, and of each page
// BenchTypedReads lists.
const typedReadRows = 100

// TypedReads creates and fills, on PostgreSQL and CockroachDB, a table of an
// id and one other column for each scalar type a server sends in a binary form
// (read_bigint, read_uuid, …), and read_all, which holds a column of each.
func TypedReads() string {
	values := []struct{ kind, value string }{
		{"bigint", "n"},
		{"uuid", "md5(n::text)::uuid"},
		{"date", "DATE '2026-01-01' + n::int"},
		{"time", "TIME '08:00:00.000001' + n * INTERVAL '61 seconds'"},
		{"interval", "n * INTERVAL '1 hour' + INTERVAL '2 months 3 days 4.5 seconds'"},
		{"inet", "('10.0.0.' || n)::inet"},
		{"numeric", "n + 0.125"},
	}
	var statements, columns, all strings.Builder
	for _, v := range values {
		statements.WriteString("CREATE TABLE read_" + v.kind + " (id bigint PRIMARY KEY, v " + v.kind + ");\n")
		statements.WriteString("INSERT INTO read_" + v.kind + " SELECT n, " + v.value + " FROM generate_series(1, 100) AS n;\n")
		columns.WriteString(", v_" + v.kind + " " + v.kind + " NOT NULL")
		all.WriteString(", " + v.value)
	}
	statements.WriteString("CREATE TABLE read_all (id bigint PRIMARY KEY" + columns.String() + ");\n")
	statements.WriteString("INSERT INTO read_all SELECT n" + all.String() + " FROM generate_series(1, 100) AS n;\n")
	script := statements.String()
	return script
}

// typedRead is a row of one of TypedReads' tables of one value.
type typedRead[T any] struct {
	ID int64 `json:"id" db:"id" quarry:"filter,sort"`
	V  T     `json:"v"  db:"v"`
}

// typedReadAll is a row of read_all.
type typedReadAll struct {
	ID       int64             `json:"id"       db:"id"         quarry:"filter,sort"`
	Bigint   int64             `json:"bigint"   db:"v_bigint"`
	UUID     uuid.UUID         `json:"uuid"     db:"v_uuid"`
	Date     rowtype.Date      `json:"date"     db:"v_date"`
	Time     rowtype.LocalTime `json:"time"     db:"v_time"`
	Interval rowtype.Interval  `json:"interval" db:"v_interval"`
	Inet     rowtype.Inet      `json:"inet"     db:"v_inet"`
	Numeric  decimal.Decimal   `json:"numeric"  db:"v_numeric"`
}

// BenchTypedReads benchmarks lists of typedReadRows rows of TypedReads'
// tables on p, so what one type costs to read is what its page takes over
// bigint's, whose value the driver puts in the field itself. Each type is read
// into a pointer too, as a nullable column is.
func BenchTypedReads(b *testing.B, p *quarry.Provider) {
	b.Helper()
	b.Run("bigint", func(b *testing.B) { benchTypedRead[typedRead[int64]](b, p, "read_bigint") })
	b.Run("bigint/pointer", func(b *testing.B) { benchTypedRead[typedRead[*int64]](b, p, "read_bigint") })
	b.Run("uuid", func(b *testing.B) { benchTypedRead[typedRead[uuid.UUID]](b, p, "read_uuid") })
	b.Run("uuid/pointer", func(b *testing.B) { benchTypedRead[typedRead[*uuid.UUID]](b, p, "read_uuid") })
	b.Run("date", func(b *testing.B) { benchTypedRead[typedRead[rowtype.Date]](b, p, "read_date") })
	b.Run("date/pointer", func(b *testing.B) { benchTypedRead[typedRead[*rowtype.Date]](b, p, "read_date") })
	b.Run("time", func(b *testing.B) { benchTypedRead[typedRead[rowtype.LocalTime]](b, p, "read_time") })
	b.Run("time/pointer", func(b *testing.B) { benchTypedRead[typedRead[*rowtype.LocalTime]](b, p, "read_time") })
	b.Run("interval", func(b *testing.B) { benchTypedRead[typedRead[rowtype.Interval]](b, p, "read_interval") })
	b.Run("interval/pointer", func(b *testing.B) { benchTypedRead[typedRead[*rowtype.Interval]](b, p, "read_interval") })
	b.Run("inet", func(b *testing.B) { benchTypedRead[typedRead[rowtype.Inet]](b, p, "read_inet") })
	b.Run("inet/pointer", func(b *testing.B) { benchTypedRead[typedRead[*rowtype.Inet]](b, p, "read_inet") })
	b.Run("numeric", func(b *testing.B) { benchTypedRead[typedRead[decimal.Decimal]](b, p, "read_numeric") })
	b.Run("numeric/pointer", func(b *testing.B) { benchTypedRead[typedRead[*decimal.Decimal]](b, p, "read_numeric") })
	b.Run("all", func(b *testing.B) { benchTypedRead[typedReadAll](b, p, "read_all") })
}

// benchTypedRead lists a page of every row of table.
func benchTypedRead[T any](b *testing.B, p *quarry.Provider, table string) {
	b.Helper()
	rows := quarry.MustNew[T](p, table, quarry.PageSize(typedReadRows, typedReadRows))
	req, err := rows.Table().ParseList(nil)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		page, err := rows.List(b.Context(), req, quarry.Scope{})
		if err != nil {
			b.Fatal(err)
		}
		if len(page.Items) != typedReadRows {
			b.Fatalf("the page holds %d rows, not %d", len(page.Items), typedReadRows)
		}
	}
}
