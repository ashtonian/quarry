package decimals

import (
	"errors"
	"math/big"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
)

// The SQLite functions that compute exact decimals, which quarrysql
// registers for the expressions of a table's own: generated columns, CHECK
// constraints and partial indexes.
const (
	SQLiteAddFunc   = "quarry_decimal_add"
	SQLiteSubFunc   = "quarry_decimal_sub"
	SQLiteMulFunc   = "quarry_decimal_mul"
	SQLiteDivFunc   = "quarry_decimal_div"
	SQLiteAbsFunc   = "quarry_decimal_abs"
	SQLiteRoundFunc = "quarry_decimal_round"
	SQLiteTruncFunc = "quarry_decimal_trunc"
	SQLiteCeilFunc  = "quarry_decimal_ceil"
	SQLiteFloorFunc = "quarry_decimal_floor"
	SQLiteFloatFunc = "quarry_decimal_float"
	SQLiteFitsFunc  = "quarry_decimal_fits"
)

// SQLiteCollation is the collation quarrysql registers, Compare's order.
const SQLiteCollation = "quarry_decimal"

// ErrDivisionByZero refuses a quotient whose divisor is zero.
var ErrDivisionByZero = errors.New("division by zero")

var errOutOfRange = errors.New("the value is out of a double's range")

// fixed is coefficient × 10^-scale, scale at least 0. It has core.Decimal's
// method set, so core.DecimalText writes it.
type fixed struct {
	coefficient *big.Int
	scale       int
}

func (n fixed) Coefficient() *big.Int { return n.coefficient }

func (n fixed) Exponent() int32 {
	exponent := int32(-n.scale)
	return exponent
}

// parseFixed reads canonical text (core.DecimalText).
func parseFixed(text string) fixed {
	whole, fraction, _ := strings.Cut(text, ".")
	coefficient, _ := new(big.Int).SetString(whole+fraction, 10)
	parsed := fixed{coefficient: coefficient, scale: len(fraction)}
	return parsed
}

// align returns x's and y's coefficients at the greater of their scales.
func align(x, y fixed) (xs, ys *big.Int, scale int) {
	scale = max(x.scale, y.scale)
	xs = shift(x.coefficient, scale-x.scale)
	ys = shift(y.coefficient, scale-y.scale)
	return xs, ys, scale
}

// shift is n × 10^places.
func shift(n *big.Int, places int) *big.Int {
	if places == 0 {
		return n
	}
	shifted := new(big.Int).Mul(n, powerOfTen(places))
	return shifted
}

func powerOfTen(exponent int) *big.Int {
	power := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(exponent)), nil)
	return power
}

// Add is x + y. The operands and the result of every function here are
// canonical text, and a result of more than core.MaxDecimalDigits digits is
// an error.
func Add(x, y string) (string, error) {
	xs, ys, scale := align(parseFixed(x), parseFixed(y))
	sum := fixed{coefficient: new(big.Int).Add(xs, ys), scale: scale}
	text, err := core.DecimalText(sum)
	return text, err
}

// Sub is x - y.
func Sub(x, y string) (string, error) {
	xs, ys, scale := align(parseFixed(x), parseFixed(y))
	difference := fixed{coefficient: new(big.Int).Sub(xs, ys), scale: scale}
	text, err := core.DecimalText(difference)
	return text, err
}

// Mul is x × y.
func Mul(x, y string) (string, error) {
	a, b := parseFixed(x), parseFixed(y)
	product := fixed{coefficient: new(big.Int).Mul(a.coefficient, b.coefficient), scale: a.scale + b.scale}
	text, err := core.DecimalText(product)
	return text, err
}

// Abs is x without its sign.
func Abs(x string) string {
	magnitude := strings.TrimPrefix(x, "-")
	return magnitude
}

// Round is x with places digits after the decimal point, a tie rounded away
// from zero, as PostgreSQL's round and its numeric(p,s) round; negative
// places round digits before the point.
func Round(x string, places int64) (string, error) {
	rounded, err := keep(x, places, halfAway)
	return rounded, err
}

// Trunc is x with the digits past places after the decimal point cut;
// negative places cut digits before the point.
func Trunc(x string, places int64) (string, error) {
	cut, err := keep(x, places, towardZero)
	return cut, err
}

// Ceil is the least whole number not below x.
func Ceil(x string) (string, error) {
	whole, err := keep(x, 0, up)
	return whole, err
}

// Floor is the greatest whole number not above x.
func Floor(x string) (string, error) {
	whole, err := keep(x, 0, down)
	return whole, err
}

// rounding is what a dropped remainder does to the digits kept.
type rounding int

const (
	halfAway rounding = iota
	towardZero
	up
	down
)

// keep is x with places digits after the point. up and down take no negative
// places.
func keep(x string, places int64, mode rounding) (string, error) {
	n := parseFixed(x)
	if int64(n.scale) <= places {
		return x, nil
	}
	places = max(places, -core.MaxDecimalDigits-1)
	dropped := n.scale - int(places)
	digits := len(Abs(n.coefficient.String()))
	nearest := mode == halfAway || mode == towardZero
	if nearest && dropped > digits {
		// Less than a tenth of the last place kept.
		return "0", nil
	}
	kept := fixed{coefficient: divide(n.coefficient, powerOfTen(dropped), mode), scale: int(places)}
	if places < 0 {
		kept = fixed{coefficient: shift(kept.coefficient, int(-places))}
	}
	text, err := core.DecimalText(kept)
	return text, err
}

// divide is dividend / divisor as a whole number, the remainder dropped as
// mode says.
func divide(dividend, divisor *big.Int, mode rounding) *big.Int {
	quotient, remainder := new(big.Int).QuoRem(dividend, divisor, new(big.Int))
	exact := remainder.Sign() == 0
	if exact {
		return quotient
	}
	sign := dividend.Sign() * divisor.Sign()
	var away bool
	switch mode {
	case halfAway:
		twice := remainder.Abs(remainder)
		twice.Lsh(twice, 1)
		away = twice.CmpAbs(divisor) >= 0
	case up:
		away = sign > 0
	case down:
		away = sign < 0
	case towardZero:
	}
	if away {
		quotient.Add(quotient, big.NewInt(int64(sign)))
	}
	return quotient
}

// PostgreSQL's numeric holds base-10000 digits, and a quotient keeps at least
// quotientDigits significant decimal digits (NUMERIC_MIN_SIG_DIGITS) and no
// more than core.MaxDecimalDigits after the point.
const (
	numericBaseDigits = 4
	quotientDigits    = 16
)

// Div is x / y at the scale PostgreSQL gives the quotient of two numerics
// that show at most scale digits after the point, its last digit rounded
// half away from zero. A zero y is ErrDivisionByZero.
func Div(x, y string, scale int64) (string, error) {
	if y == "0" {
		return "", ErrDivisionByZero
	}
	a, b := parseFixed(x), parseFixed(y)
	places := quotientScale(x, y, int(min(max(scale, 0), core.MaxDecimalDigits)))
	dividend, divisor, _ := align(a, b)
	quotient := fixed{coefficient: divide(shift(dividend, places), divisor, halfAway), scale: places}
	text, err := core.DecimalText(quotient)
	return text, err
}

// quotientScale is numeric.c's select_div_scale: enough digits after the
// point for quotientDigits significant ones by an estimate from the operands'
// first base-10000 digits, and no fewer than the operands show.
func quotientScale(x, y string, shown int) int {
	xWeight, xFirst := leadingDigit(x)
	yWeight, yFirst := leadingDigit(y)
	weight := xWeight - yWeight
	if xFirst <= yFirst {
		weight--
	}
	_, xFraction, _ := strings.Cut(x, ".")
	_, yFraction, _ := strings.Cut(y, ".")
	places := max(quotientDigits-weight*numericBaseDigits, len(xFraction), len(yFraction), shown)
	places = min(places, core.MaxDecimalDigits)
	return places
}

// leadingDigit is the first nonzero base-10000 digit of canonical text and
// its weight, the power of 10000 it stands for; both are 0 for zero.
func leadingDigit(text string) (weight, digit int) {
	whole, fraction, _ := strings.Cut(Abs(text), ".")
	if whole != "0" {
		length := (len(whole)-1)%numericBaseDigits + 1
		digit = smallInt(whole[:length])
		weight = (len(whole) - length) / numericBaseDigits
		return weight, digit
	}
	zeros := len(fraction) - len(strings.TrimLeft(fraction, "0"))
	if zeros == len(fraction) {
		return 0, 0
	}
	group := zeros / numericBaseDigits
	digits := fraction[group*numericBaseDigits:]
	padded := digits + strings.Repeat("0", max(numericBaseDigits-len(digits), 0))
	digit = smallInt(padded[:numericBaseDigits])
	weight = -group - 1
	return weight, digit
}

func smallInt(digits string) int {
	n := 0
	for _, r := range digits {
		n = n*10 + int(r-'0')
	}
	return n
}

// Float is the double nearest x. A value beyond a double's range, or one so
// near zero that its double would be zero, is an error, as PostgreSQL's cast
// to double precision has it.
func Float(x string) (float64, error) {
	nearest, err := strconv.ParseFloat(x, 64)
	vanishes := nearest == 0 && x != "0"
	if err != nil || vanishes {
		err = errOutOfRange
		return 0, err
	}
	return nearest, nil
}

// Fits reports whether a numeric(precision, scale) column holds x as it is:
// x is a whole number of 10^-scale, of at most precision digits.
func Fits(x string, precision, scale int64) bool {
	if x == "0" {
		return true
	}
	whole, fraction, _ := strings.Cut(Abs(x), ".")
	if int64(len(fraction)) > scale {
		// A negative scale drops digits before the point.
		zeros := int64(len(whole) - len(strings.TrimRight(whole, "0")))
		if fraction != "" || zeros < -scale {
			return false
		}
	}
	digits := int64(len(whole)) + scale
	if whole == "0" {
		zeros := int64(len(fraction) - len(strings.TrimLeft(fraction, "0")))
		digits = scale - zeros
	}
	fits := digits <= precision
	return fits
}

// Compare orders two texts as their decimals: a text that holds one (Value)
// by its value, before every text that holds none, and those by their bytes.
// It is 0 exactly where Key's bytes are equal, or two texts that hold no
// decimal are, and orders decimals as Key does.
func Compare(x, y string) int {
	a, xHolds := textValue(x)
	b, yHolds := textValue(y)
	switch {
	case xHolds && yHolds:
		order := core.CompareDecimalText(a, b)
		return order
	case xHolds:
		return -1
	case yHolds:
		return 1
	}
	order := strings.Compare(x, y)
	return order
}
