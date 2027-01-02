//go:build integration

package values

import (
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	stduuid "uuid"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/rowtype"
)

// readValue is a value a database holds in a column of its own, and what a
// field reads it as.
type readValue struct {
	name, column, literal string
	// postgresOnly says CockroachDB has no such type or value.
	postgresOnly bool
	read         func(t *testing.T, p *quarry.Provider, table string)
}

// heldValue is the row a readValue is read from.
type heldValue[T any] struct {
	ID    int64 `json:"id"    db:"id"`
	Value T     `json:"value" db:"value"`
}

// readHeld reads the value of table's one row.
func readHeld[T any](t *testing.T, p *quarry.Provider, table string) (T, error) {
	t.Helper()
	r, err := quarry.New[heldValue[T]](p, table)
	require.NoError(t, err)
	read, err := r.Get(t.Context(), nil, quarry.Key{int64(1)}, quarry.Scope{})
	if err != nil {
		var none T
		return none, err
	}
	return read.Item.Value, nil
}

func reads[T any](name, column, literal string, want T) readValue {
	read := func(t *testing.T, p *quarry.Provider, table string) {
		got, err := readHeld[T](t, p, table)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	held := readValue{name: name, column: column, literal: literal, read: read}
	return held
}

// refuses is a value a T cannot hold, for which the read fails with an error
// that holds message in any case.
func refuses[T any](name, column, literal, message string) readValue {
	read := func(t *testing.T, p *quarry.Provider, table string) {
		_, err := readHeld[T](t, p, table)
		require.Error(t, err)
		assert.Contains(t, strings.ToLower(err.Error()), strings.ToLower(message))
	}
	held := readValue{name: name, column: column, literal: literal, read: read}
	return held
}

// readsDecimal is a numeric read at the scale the database displays it at.
func readsDecimal(literal, coefficient string, exponent int32) readValue {
	read := func(t *testing.T, p *quarry.Provider, table string) {
		got, err := readHeld[decimal.Decimal](t, p, table)
		require.NoError(t, err)
		assert.Equal(t, coefficient, got.Coefficient().String())
		assert.Equal(t, exponent, got.Exponent())
	}
	held := readValue{name: "decimal " + literal, column: "numeric", literal: literal, read: read}
	return held
}

func (v readValue) onPostgres() readValue {
	v.postgresOnly = true
	return v
}

// swappedUUID holds a UUID's first three groups in little-endian order, as SQL
// Server's driver does, and reads and writes the same text any UUID type does.
type swappedUUID [16]byte

func (u *swappedUUID) Scan(src any) error {
	text, ok := src.(string)
	if !ok {
		err := fmt.Errorf("scanning %T as a swapped UUID", src)
		return err
	}
	_, err := hex.Decode(u[:], []byte(strings.ReplaceAll(text, "-", "")))
	u.swap()
	return err
}

func (u swappedUUID) Value() (driver.Value, error) {
	u.swap()
	text := uuid.UUID(u).String()
	return text, nil
}

func (u *swappedUUID) swap() {
	u[0], u[1], u[2], u[3] = u[3], u[2], u[1], u[0]
	u[4], u[5] = u[5], u[4]
	u[6], u[7] = u[7], u[6]
}

// money is a type that embeds a decimal, whose methods are then its own.
type money struct{ decimal.Decimal }

func readValues() []readValue {
	const id = "'00112233-4455-6677-8899-aabbccddeeff'"
	parsed := uuid.MustParse(strings.Trim(id, "'"))
	swapped := swappedUUID(parsed)
	swapped.swap()
	day, clock := rowtype.Date("2026-03-04"), rowtype.LocalTime("05:06:07.00089")
	span := rowtype.Interval{Months: 14, Days: -3, Microseconds: 4_500_000}
	host, _ := rowtype.InetFromPrefix(netip.MustParsePrefix("10.1.2.3/24"))
	price := decimal.RequireFromString("1.50")
	const dayText, clockText, spanText, hostText = "'2026-03-04'", "'05:06:07.00089'", "'1 year 2 months -3 days 4.5 seconds'", "'10.1.2.3/24'"
	values := []readValue{
		reads("uuid", "uuid", id, parsed),
		reads("uuid, the standard library's", "uuid", id, stduuid.UUID(parsed)),
		reads("uuid, in another byte order", "uuid", id, swapped),
		reads("uuid into a pointer", "uuid", id, &parsed),
		reads("uuid into a wrapper", "uuid", id, uuid.NullUUID{UUID: parsed, Valid: true}),
		reads("uuid, NULL", "uuid", "NULL", uuid.UUID{}),
		reads("uuid into a pointer, NULL", "uuid", "NULL", (*uuid.UUID)(nil)),
		reads("uuid into a wrapper, NULL", "uuid", "NULL", uuid.NullUUID{}),

		reads("date", "date", dayText, day),
		reads("date, the first", "date", "'0001-01-01'", rowtype.Date("0001-01-01")),
		reads("date, the last", "date", "'9999-12-31'", rowtype.Date("9999-12-31")),
		reads("date into a pointer", "date", dayText, &day),
		reads("date into a wrapper", "date", dayText, sql.Null[rowtype.Date]{V: day, Valid: true}),
		reads("date into a pointer, NULL", "date", "NULL", (*rowtype.Date)(nil)),
		reads("date into a wrapper, NULL", "date", "NULL", sql.Null[rowtype.Date]{}),
		refuses[rowtype.Date]("date, NULL", "date", "NULL", "unsupported source type"),
		refuses[rowtype.Date]("date, infinity", "date", "'infinity'", `invalid civil date "infinity"`),
		refuses[rowtype.Date]("date, before the first", "date", "'0044-03-15 BC'", "date"),
		refuses[rowtype.Date]("date, past the last", "date", "'10000-01-01'", "invalid civil date"),

		reads("time", "time", clockText, clock),
		reads("time, midnight", "time", "'00:00:00'", rowtype.LocalTime("00:00:00")),
		reads("time, the last", "time", "'23:59:59.999999'", rowtype.LocalTime("23:59:59.999999")),
		reads("time into a pointer", "time", clockText, &clock),
		reads("time into a wrapper", "time", clockText, sql.Null[rowtype.LocalTime]{V: clock, Valid: true}),
		reads("time into a pointer, NULL", "time", "NULL", (*rowtype.LocalTime)(nil)),
		refuses[rowtype.LocalTime]("time, NULL", "time", "NULL", "unsupported source type"),
		refuses[rowtype.LocalTime]("time, the day's end", "time", "'24:00:00'", `invalid time of day "24:00:00`),

		reads("interval", "interval", spanText, span),
		reads("interval, zero", "interval", "'0'", rowtype.Interval{}),
		reads("interval into a pointer", "interval", spanText, &span),
		reads("interval into a wrapper", "interval", spanText, sql.Null[rowtype.Interval]{V: span, Valid: true}),
		reads("interval into a pointer, NULL", "interval", "NULL", (*rowtype.Interval)(nil)),
		refuses[rowtype.Interval]("interval, NULL", "interval", "NULL", "unsupported source type"),
		refuses[rowtype.Interval]("interval, infinity", "interval", "'infinity'", "infinit").onPostgres(),

		reads("inet", "inet", hostText, host),
		reads("inet, a host", "inet", "'2001:db8::1'", inetOf("2001:db8::1")),
		reads("inet, an IPv4 address mapped to IPv6", "inet", "'::ffff:10.1.2.3'", inetOf("::ffff:10.1.2.3")),
		reads("inet into a pointer", "inet", hostText, &host),
		reads("inet into a wrapper", "inet", hostText, sql.Null[rowtype.Inet]{V: host, Valid: true}),
		reads("inet into a pointer, NULL", "inet", "NULL", (*rowtype.Inet)(nil)),
		refuses[rowtype.Inet]("inet, NULL", "inet", "NULL", "unsupported source type"),
		reads("cidr", "cidr", "'10.1.0.0/16'", cidrOf("10.1.0.0/16")).onPostgres(),
		reads("macaddr", "macaddr", "'08:00:2B:01:02:03'", rowtype.MACAddr("08:00:2b:01:02:03")).onPostgres(),

		readsDecimal("0", "0", 0),
		readsDecimal("0.00", "0", -2),
		readsDecimal("1.50", "150", -2),
		readsDecimal("-1.125", "-1125", -3),
		readsDecimal("0.000012", "12", -6),
		readsDecimal("120000", "120000", 0),
		readsDecimal("9999.9999", "99999999", -4),
		readsDecimal("10000.0001", "100000001", -4),
		readsDecimal("1.00000000000000000000000005", "100000000000000000000000005", -26),
		readsDecimal("-12345678901234567890123.45", "-1234567890123456789012345", -2),
		readsDecimal("1000000000000000000000000000000", "1000000000000000000000000000000", 0),
		reads("decimal into a pointer", "numeric", "1.50", &price),
		reads("decimal into a wrapper", "numeric", "1.50", decimal.NullDecimal{Decimal: price, Valid: true}),
		reads("decimal into a type that embeds one", "numeric", "1.50", money{price}),
		reads("decimal into a pointer, NULL", "numeric", "NULL", (*decimal.Decimal)(nil)),
		reads("decimal into a wrapper, NULL", "numeric", "NULL", decimal.NullDecimal{}),
		refuses[decimal.Decimal]("decimal, NULL", "numeric", "NULL", "NULL"),
		refuses[decimal.Decimal]("decimal, NaN", "numeric", "'NaN'", "NaN"),
		refuses[decimal.Decimal]("decimal, infinity", "numeric", "'-Infinity'", "-Infinity"),
	}
	return values
}

func inetOf(text string) rowtype.Inet {
	inet, err := rowtype.ParseInet(text)
	if err != nil {
		panic(err)
	}
	return inet
}

func cidrOf(text string) rowtype.CIDR {
	cidr, err := rowtype.ParseCIDR(text)
	if err != nil {
		panic(err)
	}
	return cidr
}

// typedColumnsReadAlike: a field reads the value its column holds, or refuses
// it, the same in the execution modes in which the server sends the value in
// binary as in those in which it sends its text.
func typedColumnsReadAlike(t *testing.T, engine kit.Engine) {
	values := readValues()
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		for i, v := range values {
			if v.postgresOnly && engine.Kind != kit.Postgres {
				continue
			}
			t.Run(v.name, func(t *testing.T) {
				table := fmt.Sprintf("held_%d", i)
				_, err := db.ExecContext(t.Context(), fmt.Sprintf("CREATE TABLE %s (id bigint PRIMARY KEY, value %s)", table, v.column))
				require.NoError(t, err)
				_, err = db.ExecContext(t.Context(), fmt.Sprintf("INSERT INTO %s VALUES (1, %s)", table, v.literal))
				require.NoError(t, err)
				v.read(t, p, table)
			})
		}
	})
}

// intervalStylesReadAlike: an interval the server sends as text, in the form
// its session's IntervalStyle gives it, reads as the value it holds.
func intervalStylesReadAlike(t *testing.T, engine kit.Engine) {
	const clock = 4*3_600_000_000 + 5*60_000_000 + 6_007_000
	held := []struct {
		literal string
		want    rowtype.Interval
	}{
		{"P0D", rowtype.Interval{}},
		{"P1Y2M", rowtype.Interval{Months: 14}},
		{"P-1Y-2M", rowtype.Interval{Months: -14}},
		{"P5D", rowtype.Interval{Days: 5}},
		{"P3DT4H5M6.007S", rowtype.Interval{Days: 3, Microseconds: clock}},
		{"P-3DT-4H-5M-6.007S", rowtype.Interval{Days: -3, Microseconds: -clock}},
		{"PT-4H-5M-6.007S", rowtype.Interval{Microseconds: -clock}},
		{"PT-0.5S", rowtype.Interval{Microseconds: -500_000}},
		{"PT100H0.000001S", rowtype.Interval{Microseconds: 100*3_600_000_000 + 1}},
		{"P1Y2M-3DT4H5M6.007S", rowtype.Interval{Months: 14, Days: -3, Microseconds: clock}},
		{"P-1DT2H", rowtype.Interval{Days: -1, Microseconds: 2 * 3_600_000_000}},
		{"P1DT-2H", rowtype.Interval{Days: 1, Microseconds: -2 * 3_600_000_000}},
		{"P-1Y2D", rowtype.Interval{Months: -12, Days: 2}},
		{"P-1MT1S", rowtype.Interval{Months: -1, Microseconds: 1_000_000}},
	}
	styles := []string{"postgres", "sql_standard", "iso_8601"}
	if engine.Kind == kit.Postgres {
		styles = append(styles, "postgres_verbose")
	}
	for _, style := range styles {
		t.Run(style, func(t *testing.T) {
			kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
				p, db := b.Open(t)
				_, err := db.ExecContext(t.Context(), "CREATE TABLE held_intervals (id bigint PRIMARY KEY, value interval)")
				require.NoError(t, err)
				r, err := quarry.New[heldValue[rowtype.Interval]](p, "held_intervals")
				require.NoError(t, err)
				for i, h := range held {
					_, err = db.ExecContext(t.Context(), fmt.Sprintf("INSERT INTO held_intervals VALUES (%d, '%s')", i, h.literal))
					require.NoError(t, err)
					read, err := r.Get(t.Context(), nil, quarry.Key{int64(i)}, quarry.Scope{})
					require.NoError(t, err, h.literal)
					assert.Equal(t, h.want, read.Item.Value, h.literal)
				}
			}, func(b *kit.SQLBackend) {
				b.Variant.QueryExecMode = "simple_protocol"
				b.Variant.SessionParams = map[string]string{"IntervalStyle": style}
			})
		})
	}
}
