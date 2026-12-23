package quarrysql

import (
	"database/sql/driver"
	"fmt"
	"reflect"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/decimals"
)

// The names of the exact decimal functions, for a table's own expressions:
// generated columns, CHECK constraints and index predicates. SQLite's
// operators read a decimal column's text as a double; these read what
// parse_decimal does and compute what PostgreSQL's numeric does. NULL gives
// NULL, and a value that holds no decimal is an error, which fails the
// statement: a NULL would pass the CHECK that computed it. The filter
// package has the same names (filtersql.SQLiteDecimalAddFunc) for a program
// that writes a schema without the driver this package links.
const (
	DecimalAddFunc   = filtersql.SQLiteDecimalAddFunc
	DecimalSubFunc   = filtersql.SQLiteDecimalSubFunc
	DecimalMulFunc   = filtersql.SQLiteDecimalMulFunc
	DecimalDivFunc   = filtersql.SQLiteDecimalDivFunc
	DecimalAbsFunc   = filtersql.SQLiteDecimalAbsFunc
	DecimalRoundFunc = filtersql.SQLiteDecimalRoundFunc
	DecimalTruncFunc = filtersql.SQLiteDecimalTruncFunc
	DecimalCeilFunc  = filtersql.SQLiteDecimalCeilFunc
	DecimalFloorFunc = filtersql.SQLiteDecimalFloorFunc
	DecimalFloatFunc = filtersql.SQLiteDecimalFloatFunc
	DecimalFitsFunc  = filtersql.SQLiteDecimalFitsFunc
)

// DecimalCollation is the name of the collation Register installs, for a TEXT
// column of decimals: CompareDecimals's order. A database whose driver lacks
// it refuses a statement that compares or sorts the column, where the text's
// own order would put 10 before 9.
const DecimalCollation = filtersql.SQLiteDecimalCollation

// CompareDecimals orders two TEXT values as parse_decimal_key orders them:
// by the decimals they hold, equal ones equal however they are spelled, and
// text that holds none after every decimal, by its bytes. It is exported for
// a SQLite driver other than modernc.org/sqlite to register under
// DecimalCollation.
func CompareDecimals(left, right string) int {
	order := decimals.Compare(left, right)
	return order
}

// decimalOperand is an exact function's operand: its canonical text, ok false
// for NULL.
func decimalOperand(name string, v driver.Value) (text string, ok bool, err error) {
	if v == nil {
		return "", false, nil
	}
	text, ok = decimals.Value(v)
	if !ok {
		err = fmt.Errorf("%s: want a decimal, got %s that holds none", name, gowalker.TypeText(reflect.TypeOf(v)))
		return "", false, err
	}
	return text, true, nil
}

// wholeOperand is an operand that counts digits, ok false for NULL.
func wholeOperand(name string, v driver.Value) (n int64, ok bool, err error) {
	if v == nil {
		return 0, false, nil
	}
	n, ok = v.(int64)
	if !ok {
		err = fmt.Errorf("%s: want an INTEGER number of digits, got %s", name, gowalker.TypeText(reflect.TypeOf(v)))
		return 0, false, err
	}
	return n, true, nil
}

func exactResult(name string, text string, err error) (driver.Value, error) {
	if err != nil {
		err = fmt.Errorf("%s: %w", name, err)
		return nil, err
	}
	return text, nil
}

// exactOne is a function of one decimal.
func exactOne(name string, compute func(x string) (string, error)) Function {
	call := func(args []driver.Value) (driver.Value, error) {
		x, ok, err := decimalOperand(name, args[0])
		if !ok || err != nil {
			return nil, err
		}
		text, err := compute(x)
		result, err := exactResult(name, text, err)
		return result, err
	}
	fn := Function{Name: name, NArgs: 1, Call: call}
	return fn
}

// exactTwo is a function of two decimals.
func exactTwo(name string, compute func(x, y string) (string, error)) Function {
	call := func(args []driver.Value) (driver.Value, error) {
		x, y, ok, err := decimalPair(name, args)
		if !ok || err != nil {
			return nil, err
		}
		text, err := compute(x, y)
		result, err := exactResult(name, text, err)
		return result, err
	}
	fn := Function{Name: name, NArgs: 2, Call: call}
	return fn
}

// decimalPair is the first two arguments, ok false when either is NULL. Both
// are read, so a value that holds no decimal is refused beside a NULL too.
func decimalPair(name string, args []driver.Value) (x, y string, ok bool, err error) {
	x, xHolds, err := decimalOperand(name, args[0])
	if err != nil {
		return "", "", false, err
	}
	y, yHolds, err := decimalOperand(name, args[1])
	if err != nil {
		return "", "", false, err
	}
	ok = xHolds && yHolds
	return x, y, ok, nil
}

// exactPlaces is a function of a decimal and the digits it keeps after the
// point.
func exactPlaces(name string, compute func(x string, places int64) (string, error)) Function {
	call := func(args []driver.Value) (driver.Value, error) {
		x, xHolds, err := decimalOperand(name, args[0])
		if err != nil {
			return nil, err
		}
		places, counted, err := wholeOperand(name, args[1])
		if err != nil || !xHolds || !counted {
			return nil, err
		}
		text, err := compute(x, places)
		result, err := exactResult(name, text, err)
		return result, err
	}
	fn := Function{Name: name, NArgs: 2, Call: call}
	return fn
}

func decimalAbs(x string) (string, error) {
	magnitude := decimals.Abs(x)
	return magnitude, nil
}

func decimalDiv(args []driver.Value) (driver.Value, error) {
	x, y, ok, err := decimalPair(DecimalDivFunc, args)
	if err != nil {
		return nil, err
	}
	scale, counted, err := wholeOperand(DecimalDivFunc, args[2])
	if err != nil || !ok || !counted {
		return nil, err
	}
	text, err := decimals.Div(x, y, scale)
	result, err := exactResult(DecimalDivFunc, text, err)
	return result, err
}

func decimalFloat(args []driver.Value) (driver.Value, error) {
	x, ok, err := decimalOperand(DecimalFloatFunc, args[0])
	if !ok || err != nil {
		return nil, err
	}
	nearest, err := decimals.Float(x)
	if err != nil {
		err = fmt.Errorf("%s: %w", DecimalFloatFunc, err)
		return nil, err
	}
	return nearest, nil
}

// decimalFits answers 0 for a value that holds no decimal, which the CHECK it
// is for then refuses by name.
func decimalFits(args []driver.Value) (driver.Value, error) {
	precision, hasPrecision, err := wholeOperand(DecimalFitsFunc, args[1])
	if err != nil {
		return nil, err
	}
	scale, hasScale, err := wholeOperand(DecimalFitsFunc, args[2])
	if err != nil {
		return nil, err
	}
	declared := hasPrecision && precision >= 1 && precision <= core.MaxDecimalDigits &&
		hasScale && scale >= -core.MaxDecimalDigits && scale <= core.MaxDecimalDigits
	if !declared {
		err = fmt.Errorf("%s: want a precision from 1 to %d and a scale from -%d to %d", DecimalFitsFunc, core.MaxDecimalDigits, core.MaxDecimalDigits, core.MaxDecimalDigits)
		return nil, err
	}
	if args[0] == nil {
		return nil, nil
	}
	text, ok := decimals.Value(args[0])
	fits := truth(ok && decimals.Fits(text, precision, scale))
	return fits, nil
}
