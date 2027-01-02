package corebase

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/internal/coretext"
)

// MaxDecimalDigits bounds the digits of a decimal's plain notation, the
// "0" before the point of a fraction included: PostgreSQL's limit on a
// declared numeric precision. A short exponent literal ("1e999999") would
// otherwise render, bind and compare a million digits.
const MaxDecimalDigits = 1000

// ParseDecimal reads s, a JSON number literal (coretext.ScanNumber), into canonical
// text.
func ParseDecimal(s string) (string, error) {
	lit, ok := coretext.ScanNumber(s)
	if !ok {
		err := fmt.Errorf("%q is not a decimal number", s)
		return "", err
	}
	if !lit.ExponentFitsInt32() {
		err := coretext.ExponentBeyondInt32Error(s)
		return "", err
	}
	exp := lit.Exponent()
	negativeZero := lit.Neg && lit.IntDigits == "0" && lit.FracDigits == ""
	if !lit.HasExponent() && !strings.HasSuffix(lit.FracDigits, "0") && !negativeZero {
		// Already canonical: the grammar admits no leading zeros.
		if len(lit.IntDigits)+len(lit.FracDigits) > MaxDecimalDigits {
			err := fmt.Errorf("%q has more than %d digits", s, MaxDecimalDigits)
			return "", err
		}
		return s, nil
	}
	text, ok := RenderDecimal(lit.Neg, lit.IntDigits, lit.FracDigits, exp)
	if !ok {
		err := fmt.Errorf("%q has more than %d digits", s, MaxDecimalDigits)
		return "", err
	}
	return text, nil
}

// ErrNonFiniteDecimal refuses a NaN or an infinity a canonical decimal text
// is asked of.
var ErrNonFiniteDecimal = errors.New("decimal must be finite")

// FloatDecimal renders a finite float's shortest decimal at its precision
// (bits 32 or 64).
func FloatDecimal(f float64, bits int) (string, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "", ErrNonFiniteDecimal
	}
	decimal, err := ParseDecimal(strconv.FormatFloat(f, 'g', -1, bits))
	return decimal, err
}

// RenderDecimal renders the digits intPart‖frac with the point after
// len(intPart)+exp of them, in canonical plain notation; ok is false when
// that takes more than MaxDecimalDigits digits.
func RenderDecimal(neg bool, intPart, frac string, exp int64) (text string, ok bool) {
	n := len(intPart) + len(frac)
	digit := func(k int) byte {
		if k < len(intPart) {
			digit := intPart[k]
			return digit
		}
		digit := frac[k-len(intPart)]
		return digit
	}
	lead := 0
	for lead < n && digit(lead) == '0' {
		lead++
	}
	if lead == n {
		return "0", true
	}
	trail := n
	for digit(trail-1) == '0' {
		trail--
	}
	sig := trail - lead
	// point is the point's place among the significant digits: before the
	// first when 0, after the last when sig.
	point := int64(len(intPart)) + exp - int64(lead)
	var width int64
	switch {
	case point <= 0:
		width = 1 - point + int64(sig) // "0." and the zeros before the digits
	case point >= int64(sig):
		width = point // the digits and trailing zeros
	default:
		width = int64(sig)
	}
	if width > MaxDecimalDigits {
		return "", false
	}
	var b strings.Builder
	b.Grow(int(width) + 2)
	if neg {
		b.WriteByte('-')
	}
	writeDigits := func(from, to int) {
		for k := from; k < to; k++ {
			b.WriteByte(digit(k))
		}
	}
	switch {
	case point <= 0:
		b.WriteString("0.")
		b.WriteString(strings.Repeat("0", int(-point)))
		writeDigits(lead, trail)
	case point >= int64(sig):
		writeDigits(lead, trail)
		b.WriteString(strings.Repeat("0", int(point)-sig))
	default:
		writeDigits(lead, lead+int(point))
		b.WriteByte('.')
		writeDigits(lead+int(point), trail)
	}
	text = b.String()
	return text, true
}
