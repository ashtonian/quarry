package corebase

import (
	"fmt"
	"math"
)

// NumberLiteral is a JSON number literal split into its parts.
type NumberLiteral struct {
	Neg bool
	// IntDigits are the digits before the point; FracDigits the digits after
	// it, empty without a point.
	IntDigits, FracDigits string
	// exp is the exponent with its sign, empty without one.
	exp string
}

// ScanNumber splits s when it is one JSON number literal (RFC 8259 §6),
// -?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?, and nothing else. It is
// the package's one number grammar: strconv and math/big read Go's, which
// also admits hexadecimal, a leading "+" or ".", leading zeros, digit
// separators and the names of infinity and NaN, so every literal passes
// through here before either sees it.
func ScanNumber(s string) (NumberLiteral, bool) {
	var lit NumberLiteral
	i := 0
	if i < len(s) && s[i] == '-' {
		lit.Neg = true
		i++
	}
	start := i
	if i < len(s) && s[i] == '0' {
		i++
	} else {
		for i < len(s) && IsDigit(s[i]) {
			i++
		}
	}
	lit.IntDigits = s[start:i]
	if lit.IntDigits == "" {
		return NumberLiteral{}, false
	}
	if i < len(s) && s[i] == '.' {
		i++
		start = i
		for i < len(s) && IsDigit(s[i]) {
			i++
		}
		lit.FracDigits = s[start:i]
		if lit.FracDigits == "" {
			return NumberLiteral{}, false
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		start = i
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		digits := i
		for i < len(s) && IsDigit(s[i]) {
			i++
		}
		if i == digits {
			return NumberLiteral{}, false
		}
		lit.exp = s[start:i]
	}
	if i != len(s) {
		return NumberLiteral{}, false
	}
	return lit, true
}

// NotNumberError is the error for text that is not a JSON number literal.
func NotNumberError(s string) error {
	err := fmt.Errorf("%q is not a number", s)
	return err
}

// maxExponent bounds the exponent arithmetic is done with. A literal whose
// value it changes needs about 2^40 digits, far more than memory holds.
const maxExponent = 1 << 40

// Exponent is the literal's exponent, 0 without one, saturated at
// ±maxExponent.
func (l NumberLiteral) Exponent() int64 {
	if l.exp == "" {
		return 0
	}
	digits := l.exp
	neg := digits[0] == '-'
	if digits[0] == '-' || digits[0] == '+' {
		digits = digits[1:]
	}
	var e int64
	for i := 0; i < len(digits) && e < maxExponent; i++ {
		e = e*10 + int64(digits[i]-'0')
	}
	e = min(e, maxExponent)
	if neg {
		exponent := -e
		return exponent
	}
	return e
}

// ExponentFitsInt32 reports an exponent quarry reads: a Decimal's exponent
// is an int32, and the SDK refuses a literal whose exponent is not one, a
// zero's included.
func (l NumberLiteral) ExponentFitsInt32() bool {
	e := l.Exponent()
	exponentFitsInt32 := math.MinInt32 <= e && e <= math.MaxInt32
	return exponentFitsInt32
}

// ExponentBeyondInt32Error is the error for a literal ExponentFitsInt32
// refuses.
func ExponentBeyondInt32Error(s string) error {
	err := fmt.Errorf("%q has an exponent beyond int32", s)
	return err
}

// LiteralInteger is how a literal reads as a 64-bit integer.
type LiteralInteger uint8

const (
	// IntegerExact: an integer within int64 or, above it, uint64.
	IntegerExact LiteralInteger = iota
	// IntegerFraction: not an integer.
	IntegerFraction
	// IntegerOverflow: an integer below math.MinInt64 or above
	// math.MaxUint64.
	IntegerOverflow
)
