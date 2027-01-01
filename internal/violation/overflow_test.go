//go:build unit

package violation

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/sqlwrite"
	"github.com/ashtonian/quarry/quarryerr"
)

// Only a value the database would store as one no answer carries is an
// overflow: another its column cannot hold is the database's to refuse.
func TestOverflows_Find(t *testing.T) {
	columns := map[string]core.CatalogColumn{
		"ratio": {Base: "real"}, "ratios": {Base: "real[]"}, "price": {Base: "double precision"}, "name": {Base: "character varying", Length: 2},
		"at": {Base: "timestamp with time zone", Resolution: time.Microsecond}, "ats": {Base: "timestamp with time zone[]", Resolution: time.Microsecond},
		"wall": {Base: "timestamp without time zone", Resolution: time.Microsecond}, "milli": {Base: "timestamp with time zone", Resolution: time.Millisecond},
		"clock": {Base: "time without time zone", Resolution: time.Microsecond}, "second": {Base: "time without time zone", Resolution: time.Second},
	}
	declared := core.Catalog{"items": columns}
	res := &backend.Resource{Table: "items", TableColumns: []backend.Column{
		{Name: "at", Type: core.TypeInfo{Type: core.FieldTypeTimestamp}},
		{Name: "ats", Type: core.TypeInfo{Type: core.FieldTypeArray, Elem: core.FieldTypeTimestamp}},
		{Name: "ratio", Type: core.TypeInfo{Type: core.FieldTypeFloat}},
	}}
	postgres, cockroach, sqlite := filtersql.Postgres(filtersql.PostgresConfig{}), filtersql.Cockroach(filtersql.CockroachConfig{}), filtersql.SQLite()
	body := func(column string, stored any) Value {
		v := Value{Column: column, Stored: stored, Member: column + "Member"}
		return v
	}
	server := func(column string, stored any) Value {
		v := Value{Column: column, Stored: stored}
		return v
	}
	one := func(values ...Value) []Row {
		rows := []Row{{Table: "items", Index: 0, Values: values}}
		return rows
	}
	two := func(first, second Value) []Row {
		rows := []Row{{Table: "items", Index: 0, Values: []Value{first}}, {Table: "items", Index: 1, Values: []Value{second}}}
		return rows
	}
	const last, next = "9999-12-31T23:59:59.999999499Z", "9999-12-31T23:59:59.999999500Z"
	for _, tt := range []struct {
		name    string
		dialect filtersql.Dialect
		catalog core.Catalog
		rows    []Row
		// column is the refused one, "" for none.
		column string
		index  int
		cause  error
	}{
		{"numbers that fit", cockroach, declared, one(body("ratio", 0.1), body("price", 1e300)), "", 0, nil},
		{"a length, the database's to refuse", cockroach, declared, one(body("name", "abc")), "", 0, nil},
		{"past a real", cockroach, declared, two(body("ratio", 0.1), body("ratio", 1e300)), "ratio", 1, errRealOverflow},
		{"an element past a real", cockroach, declared, one(body("ratios", `[1.5,1e-300]`)), "ratios", 0, errRealOverflow},
		{"past a real PostgreSQL refuses", postgres, declared, one(body("ratio", 1e300)), "", 0, nil},
		{"past a real of a column not known", cockroach, nil, one(body("ratio", 1e300)), "", 0, nil},
		{"the server's", cockroach, declared, one(body("ratio", 0.1), server("ratio", -1e300)), "ratio", 0, errRealOverflow},
		{"a body's before the server's", cockroach, declared, two(server("at", next), body("ratio", 1e300)), "ratio", 1, errRealOverflow},

		{"the year's last instant", postgres, declared, one(body("at", last), body("wall", last)), "", 0, nil},
		{"the year's last instant on CockroachDB", cockroach, declared, one(body("at", last)), "", 0, nil},
		{"past the year", postgres, declared, one(body("at", next)), "at", 0, errTimestampOverflow},
		{"past the year on CockroachDB", cockroach, declared, one(body("at", next)), "at", 0, errTimestampOverflow},
		{"past the year on SQLite, which rounds none", sqlite, declared, one(body("at", "9999-12-31T23:59:59.999999999Z")), "", 0, nil},
		{"past the year in no zone", postgres, declared, one(body("wall", next)), "wall", 0, errTimestampOverflow},
		{"past the year of a column not known", postgres, nil, one(body("at", next)), "at", 0, errTimestampOverflow},
		{"an element past the year of a column not known", postgres, nil, one(body("ats", `["`+next+`"]`)), "ats", 0, errTimestampOverflow},
		{"an element west of UTC", postgres, declared, one(body("ats", `["`+last+`","9999-12-30T23:59:59.9999995-23:59"]`)), "", 0, nil},
		{"an element past the year, west of UTC", postgres, declared, one(body("ats", `["9999-12-31T18:59:59.9999995-05:00"]`)), "ats", 0, errTimestampOverflow},
		{"the last millisecond", postgres, declared, one(body("milli", "9999-12-31T23:59:59.999499499Z")), "", 0, nil},
		{"past the last millisecond", postgres, declared, one(body("milli", "9999-12-31T23:59:59.999500000Z")), "milli", 0, errTimestampOverflow},
		{"NULL", postgres, declared, one(body("at", nil)), "", 0, nil},
		{"a computed stamp", postgres, declared, one(Value{Column: "at", Evaluated: true}), "", 0, nil},

		{"the day's last time", postgres, declared, one(body("clock", "23:59:59.999999"), body("second", "23:59:59.499999")), "", 0, nil},
		{"midnight", postgres, declared, one(body("second", "00:00:00")), "", 0, nil},
		{"past the day", postgres, declared, one(body("second", "23:59:59.5")), "second", 0, errTimeOverflow},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dialect, err := sqlwrite.Of(tt.dialect)
			require.NoError(t, err)
			overflows := Overflows{Resource: res, Catalog: tt.catalog, Dialect: dialect}
			got := overflows.find(Written{Index: -1, Rows: tt.rows})
			if tt.column == "" {
				assert.Nil(t, got)
				return
			}
			want := &quarryerr.ConstraintError{Table: "items", Kind: quarryerr.ConstraintRange, Columns: []string{tt.column}, Index: tt.index, Err: tt.cause}
			if tt.name != "the server's" {
				want.Members = []string{tt.column + "Member"}
			}
			assert.Equal(t, want, got)
		})
	}
}
