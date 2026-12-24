//go:build integration

package values

import (
	"database/sql"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/decimals"
)

// The functions quarrysql registers for a SQLite table's own decimal
// expressions compute what PostgreSQL's numeric computes, digit for digit:
// each is held to the server over every pair of the operands.
func decimalArithmeticMatchesPostgreSQL(t *testing.T, engine kit.Engine) {
	db := kit.SQLBackendOf(engine).DB(t)
	operands := arithmeticOperands(t)

	for _, tc := range []struct {
		name, sql string
		compute   func(x, y string) (string, error)
	}{
		{"add", "x::numeric + y::numeric", decimals.Add},
		{"sub", "x::numeric - y::numeric", decimals.Sub},
		{"mul", "x::numeric * y::numeric", decimals.Mul},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, row := range numericPairs(t, db, tc.sql, "true", operands) {
				got, err := tc.compute(row.x, row.y)
				require.NoError(t, err)
				assert.Equal(t, row.want, got, "%s and %s", row.x, row.y)
			}
		})
	}

	// A numeric(p,s) column shows s digits whatever it holds, and an
	// unconstrained one the digits written.
	for _, scale := range []int{0, 2, 9, 30} {
		t.Run(fmt.Sprintf("div at scale %d", scale), func(t *testing.T) {
			shown := operands
			column := "numeric"
			if scale > 0 {
				column = fmt.Sprintf("numeric(200,%d)", scale)
				shown = nil
				for _, x := range operands {
					if decimals.Fits(x, 200, int64(scale)) {
						shown = append(shown, x)
					}
				}
			}
			for _, row := range numericPairs(t, db, "x::"+column+" / y::"+column, "y::numeric <> 0", shown) {
				got, err := decimals.Div(row.x, row.y, int64(scale))
				require.NoError(t, err)
				assert.Equal(t, row.want, got, "%s / %s", row.x, row.y)
			}
		})
	}

	for _, places := range []int{-1001, -20, -3, -1, 0, 1, 2, 5, 28, 1001} {
		t.Run(fmt.Sprintf("round and trunc to %d", places), func(t *testing.T) {
			for _, row := range numericValues(t, db, fmt.Sprintf("trim_scale(round(x::numeric, %d))::text", places), operands) {
				got, err := decimals.Round(row.x, int64(places))
				require.NoError(t, err)
				assert.Equal(t, row.want, got, "round %s", row.x)
			}
			for _, row := range numericValues(t, db, fmt.Sprintf("trim_scale(trunc(x::numeric, %d))::text", places), operands) {
				got, err := decimals.Trunc(row.x, int64(places))
				require.NoError(t, err)
				assert.Equal(t, row.want, got, "trunc %s", row.x)
			}
		})
	}

	t.Run("abs, ceil and floor", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			compute func(x string) (string, error)
		}{
			{"ceil", decimals.Ceil},
			{"floor", decimals.Floor},
			{"abs", func(x string) (string, error) {
				magnitude := decimals.Abs(x)
				return magnitude, nil
			}},
		} {
			for _, row := range numericValues(t, db, "trim_scale("+tc.name+"(x::numeric))::text", operands) {
				got, err := tc.compute(row.x)
				require.NoError(t, err)
				assert.Equal(t, row.want, got, "%s %s", tc.name, row.x)
			}
		}
	})

	t.Run("float", func(t *testing.T) {
		for _, x := range operands {
			var want float64
			require.NoError(t, db.QueryRowContext(t.Context(), "SELECT $1::text::numeric::float8", x).Scan(&want), x)
			got, err := decimals.Float(x)
			require.NoError(t, err)
			assert.InDelta(t, want, got, 0, x)
		}
		for _, x := range []string{"1" + strings.Repeat("0", 309), "0." + strings.Repeat("0", 400) + "1"} {
			var read float64
			require.Error(t, db.QueryRowContext(t.Context(), "SELECT $1::text::numeric::float8", x).Scan(&read), x)
			_, err := decimals.Float(x)
			require.Error(t, err, x)
		}
	})

	for _, column := range []struct{ precision, scale int }{{5, 2}, {5, 0}, {3, 5}, {2, -3}, {38, 10}, {1000, 30}} {
		t.Run(fmt.Sprintf("fits numeric(%d,%d)", column.precision, column.scale), func(t *testing.T) {
			numeric := fmt.Sprintf("numeric(%d,%d)", column.precision, column.scale)
			holds := "(CASE WHEN pg_input_is_valid(x, '" + numeric + "') THEN x::" + numeric + " = x::numeric ELSE false END)::text"
			for _, row := range numericValues(t, db, holds, operands) {
				got := decimals.Fits(row.x, int64(column.precision), int64(column.scale))
				assert.Equal(t, row.want, fmt.Sprint(got), row.x)
			}
		})
	}
}

// arithmeticOperands are canonical decimals at the edges of the functions'
// cases, base-10000 digit boundaries among them, and generated ones.
func arithmeticOperands(t *testing.T) []string {
	t.Helper()
	operands := []string{
		"0", "1", "-1", "2", "3", "-3", "4", "5", "-5", "7", "9", "10", "15", "25", "-25", "99.995", "999.99", "1000", "99000", "99999",
		"9999", "10000", "10001", "99999999", "100000000", "0.5", "-0.5", "1.5", "2.5", "-2.5", "1.005", "0.05", "0.04", "-0.04",
		"0.1", "0.0001", "0.00001", "0.00012", "0.0000999", "0.99999999", "0.00123", "-0.00999",
		"9007199254740993", "9007199254740993.01", "-9007199254740993.01", "12345678901234567890.123456789",
		"0.1234567890123456789012345678", "-0.1234567890123456789012345678", "100000000000000000000000000000", "0.000000000000000000000000000001",
	}
	// A fixed seed, so a failure names operands the next run has too.
	source := rand.New(rand.NewPCG(1, 2))
	for range 60 {
		var b strings.Builder
		negative := source.IntN(2) == 0
		if negative {
			b.WriteByte('-')
		}
		b.WriteString("1")
		for range source.IntN(24) {
			b.WriteByte(byte('0' + source.IntN(10)))
		}
		fmt.Fprintf(&b, "e-%d", source.IntN(30))
		text, err := core.ParseDecimal(b.String())
		require.NoError(t, err)
		operands = append(operands, text)
	}
	return operands
}

type numericRow struct{ x, y, want string }

// numericPairs is what PostgreSQL computes of expression over every pair of
// operands condition admits, in its shortest text.
func numericPairs(t *testing.T, db *sql.DB, expression, condition string, operands []string) []numericRow {
	t.Helper()
	list := strings.Join(operands, ",")
	rows, err := db.QueryContext(t.Context(),
		"SELECT x, y, trim_scale("+expression+")::text FROM unnest(string_to_array($1, ',')) x, unnest(string_to_array($1, ',')) y WHERE "+condition, list)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	var out []numericRow
	for rows.Next() {
		var row numericRow
		require.NoError(t, rows.Scan(&row.x, &row.y, &row.want))
		out = append(out, row)
	}
	require.NoError(t, rows.Err())
	require.NotEmpty(t, out)
	return out
}

// numericValues is what PostgreSQL computes of expression, as text, over
// each operand.
func numericValues(t *testing.T, db *sql.DB, expression string, operands []string) []numericRow {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), "SELECT x, "+expression+" FROM unnest(string_to_array($1, ',')) x", strings.Join(operands, ","))
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	var out []numericRow
	for rows.Next() {
		var row numericRow
		require.NoError(t, rows.Scan(&row.x, &row.want))
		out = append(out, row)
	}
	require.NoError(t, rows.Err())
	require.Len(t, out, len(operands))
	return out
}
