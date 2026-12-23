//go:build unit

package quarrysql_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Each exact function computes past a double's digits, reads what
// parse_decimal reads, and gives NULL for NULL. The corpus holds the same
// arithmetic to PostgreSQL's (DecimalArithmetic_MatchesPostgreSQL).
func TestExactDecimalFunctions(t *testing.T) {
	tests := []struct {
		expr string
		want any
	}{
		{"quarry_decimal_add('9007199254740993.01', '0.99')", "9007199254740994"},
		{"quarry_decimal_add('10.00', -10)", "0"},
		{"quarry_decimal_sub('0', '-1.50')", "1.5"},
		{"quarry_decimal_sub(1, '1.1')", "-0.1"},
		{"quarry_decimal_mul(3, '9007199254740993.01')", "27021597764222979.03"},
		{"quarry_decimal_mul('-0.1', 0.1)", "-0.01"},
		{"quarry_decimal_div(1, 3, 0)", "0.33333333333333333333"},
		{"quarry_decimal_div(10, 3, 0)", "3.3333333333333333"},
		{"quarry_decimal_div(10, 3, 20)", "3.33333333333333333333"},
		{"quarry_decimal_div(-10, 4, 0)", "-2.5"},
		{"quarry_decimal_abs('-9007199254740993.01')", "9007199254740993.01"},
		{"quarry_decimal_round('2.5', 0)", "3"},
		{"quarry_decimal_round('-2.5', 0)", "-3"},
		{"quarry_decimal_round('1.005', 2)", "1.01"},
		{"quarry_decimal_round('1250', -2)", "1300"},
		{"quarry_decimal_round('4', -1)", "0"},
		{"quarry_decimal_round('7', -9223372036854775807)", "0"},
		{"quarry_decimal_trunc('-1.999', 2)", "-1.99"},
		{"quarry_decimal_ceil('-1.5')", "-1"},
		{"quarry_decimal_ceil('9007199254740993.01')", "9007199254740994"},
		{"quarry_decimal_floor('-1.5')", "-2"},
		{"quarry_decimal_floor('0.5')", "0"},
		{"quarry_decimal_float('0.1')", 0.1},
		{"typeof(quarry_decimal_float(3))", "real"},
		{"quarry_decimal_fits('999.99', 5, 2)", int64(1)},
		{"quarry_decimal_fits('1000', 5, 2)", int64(0)},
		{"quarry_decimal_fits('9.999', 5, 2)", int64(0)},
		{"quarry_decimal_fits('99000', 2, -3)", int64(1)},
		{"quarry_decimal_fits('99100', 2, -3)", int64(0)},
		{"quarry_decimal_fits('0.00999', 3, 5)", int64(1)},
		{"quarry_decimal_fits('0.01', 3, 5)", int64(0)},
		{"quarry_decimal_fits('ten', 5, 2)", int64(0)},
		{"quarry_decimal_fits(x'31', 5, 2)", int64(0)},

		{"quarry_decimal_add(NULL, 1)", nil},
		{"quarry_decimal_div(1, NULL, 0)", nil},
		{"quarry_decimal_abs(NULL)", nil},
		{"quarry_decimal_round('1.5', NULL)", nil},
		{"quarry_decimal_float(NULL)", nil},
		{"quarry_decimal_fits(NULL, 5, 2)", nil},
	}
	for _, d := range databases(t) {
		t.Run(d.name, func(t *testing.T) {
			for _, tc := range tests {
				var got any
				require.NoError(t, d.db.QueryRowContext(t.Context(), "SELECT "+tc.expr).Scan(&got), tc.expr)
				assert.Equal(t, tc.want, got, tc.expr)
			}
		})
	}
}

// What a function cannot compute fails the statement: as NULL it would pass
// the CHECK that holds it.
func TestExactDecimalFunctions_Refuse(t *testing.T) {
	db := open(t)
	for _, tc := range []struct{ expr, err string }{
		{"quarry_decimal_add('ten', 1)", "quarry_decimal_add: want a decimal, got string that holds none"},
		{"quarry_decimal_mul(NULL, x'31')", "quarry_decimal_mul: want a decimal, got []uint8 that holds none"},
		{"quarry_decimal_div(1, '0.00', 0)", "quarry_decimal_div: division by zero"},
		{"quarry_decimal_round('1.5', 1.0)", "quarry_decimal_round: want an INTEGER number of digits, got float64"},
		{"quarry_decimal_mul('1e999', '1e999')", "digits"},
		{"quarry_decimal_float('1e400')", "quarry_decimal_float: the value is out of a double's range"},
		{"quarry_decimal_float('1e-400')", "quarry_decimal_float: the value is out of a double's range"},
		{"quarry_decimal_fits('1', 0, 0)", "quarry_decimal_fits: want a precision from 1 to 1000 and a scale from -1000 to 1000"},
		{"quarry_decimal_fits('1', 5, NULL)", "quarry_decimal_fits: want a precision from 1 to 1000 and a scale from -1000 to 1000"},
	} {
		var got any
		err := db.QueryRowContext(t.Context(), "SELECT "+tc.expr).Scan(&got)
		require.Error(t, err, tc.expr)
		assert.Contains(t, err.Error(), tc.err, tc.expr)
	}
}

// The collation and parse_decimal_key are one order: a table declared as the
// schema guide declares it compares, sorts and holds unique by value, and
// refuses text that is not the value's canonical one.
func TestDecimalCollation(t *testing.T) {
	texts := []string{
		"-100", "-10.5", "-1.51", "-1.5", "-0.51", "-0.5", "0", "-0", "0.0", "0.05", "0.5", "0.50", "5e-1", "9", "10", "10.0", "10.00", "1e1", `"9.50"`, "9.5",
		"9007199254740992", "9007199254740993", "9007199254740993.01", "100000000000000000000", "ten", "", "+5", "Ten",
	}
	for _, d := range databases(t) {
		t.Run(d.name, func(t *testing.T) {
			conn, err := d.db.Conn(t.Context())
			require.NoError(t, err)
			t.Cleanup(func() { _ = conn.Close() })
			exec := func(statement string, args ...any) error {
				_, err := conn.ExecContext(t.Context(), statement, args...)
				return err
			}
			require.NoError(t, exec("CREATE TEMP TABLE texts (x TEXT COLLATE quarry_decimal)"))
			for _, text := range texts {
				require.NoError(t, exec("INSERT INTO texts VALUES (?)", text))
			}
			var pairs, differ int
			require.NoError(t, conn.QueryRowContext(t.Context(), `
				WITH keyed AS (SELECT x, parse_decimal_key(x) AS k FROM texts),
				pairs AS (SELECT a.x < b.x AS less, a.x = b.x AS same,
					CASE WHEN a.k IS NULL AND b.k IS NULL THEN a.x < b.x COLLATE BINARY
						WHEN a.k IS NULL THEN 0 WHEN b.k IS NULL THEN 1 ELSE a.k < b.k END AS key_less,
					CASE WHEN a.k IS NULL AND b.k IS NULL THEN a.x = b.x COLLATE BINARY ELSE a.k IS b.k END AS key_same
					FROM keyed a, keyed b)
				SELECT count(*), count(*) FILTER (WHERE less <> key_less OR same <> key_same) FROM pairs`).Scan(&pairs, &differ))
			assert.Equal(t, len(texts)*len(texts), pairs)
			assert.Zero(t, differ, "pairs the collation orders apart from the key")

			require.NoError(t, exec(`CREATE TEMP TABLE prices (
				amount TEXT COLLATE quarry_decimal UNIQUE CHECK (parse_decimal(amount) IS amount COLLATE BINARY AND quarry_decimal_fits(amount, 20, 2)),
				total TEXT COLLATE quarry_decimal GENERATED ALWAYS AS (quarry_decimal_mul(amount, 3)) STORED)`))
			for _, amount := range []any{"10", "9", "-2", "-10", "9007199254740993.01", int64(7), 1.5, nil, nil} {
				require.NoError(t, exec("INSERT INTO prices (amount) VALUES (?)", amount), "%v", amount)
			}
			for _, refused := range []any{"10", "10.0", "11.10", "", "+1", "1e3", " 1", []byte("12"), "0.125", "1234567890123456789"} {
				require.Error(t, exec("INSERT INTO prices (amount) VALUES (?)", refused), "%v", refused)
			}
			var ordered, above string
			require.NoError(t, conn.QueryRowContext(t.Context(),
				"SELECT group_concat(amount, ' ' ORDER BY amount), group_concat(total, ' ' ORDER BY total) FILTER (WHERE total > '21') FROM prices").Scan(&ordered, &above))
			assert.Equal(t, "-10 -2 1.5 7 9 10 9007199254740993.01", ordered)
			assert.Equal(t, "27 30 27021597764222979.03", above)
		})
	}
}
