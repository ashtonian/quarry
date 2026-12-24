package core

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"strconv"
	"strings"
	"sync"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/internal/corebase"
)

// Decimal is an exact decimal number, Coefficient × 10^Exponent: the method
// set of github.com/shopspring/decimal.Decimal. A Go type with it is a
// decimal field (FieldTypeDecimal), recognized by shape so this package
// depends on no decimal library; a decimal type with another method set
// declares its column with `storage:"scalar:decimal"`.
type Decimal interface {
	Coefficient() *big.Int
	Exponent() int32
}

var decimalInterface = reflect.TypeFor[Decimal]() //nolint:gochecknoglobals // read-only

// IsDecimalType reports a decimal type: a named type whose value or pointer
// has the Decimal method set.
func IsDecimalType(t reflect.Type) bool {
	name := t.Name()
	if name == "" {
		return false
	}
	known, ok := decimalTypes.Load(t)
	if ok {
		is, _ := known.(bool) // only bools are stored
		return is
	}
	is := t.Implements(decimalInterface) || reflect.PointerTo(t).Implements(decimalInterface)
	decimalTypes.Store(t, is)
	return is
}

// decimalTypes caches IsDecimalType's method-set check per named type:
// reflect.Type -> bool.
var decimalTypes sync.Map //nolint:gochecknoglobals // process-wide cache of immutable per-type data, bounded by the program's types

// MaxDecimalDigits bounds the digits of a decimal's plain notation, the
// "0" before the point of a fraction included: PostgreSQL's limit on a
// declared numeric precision. A short exponent literal ("1e999999") would
// otherwise render, bind and compare a million digits.
const MaxDecimalDigits = corebase.MaxDecimalDigits

// DecimalText is v's canonical decimal text: plain notation, no exponent,
// no leading zeros, no trailing fractional zeros, and "0" for a zero of
// either sign. One value has one text, so equal decimals have equal text
// ("1.50", "1.5e0" and 1.5 are all "1.5").
//
// It accepts a JSON number or a string in the JSON number grammar (the wire
// form of shopspring's decimal is a string), any Go integer, a finite float
// (its shortest decimal form, as strconv formats it), a Decimal, and a type
// whose text (encoding.TextMarshaler) is a decimal. Hexadecimal, fractions,
// NaN, infinities, a leading "+" or "." and anything with more than
// MaxDecimalDigits digits in plain notation are errors.
func DecimalText(v any) (string, error) {
	v, err := Deref(v)
	if err != nil {
		return "", err
	}
	switch d := v.(type) {
	case string:
		var decimalText string
		decimalText, err = corebase.ParseDecimal(d)
		return decimalText, err
	case json.Number:
		var decimalText string
		decimalText, err = corebase.ParseDecimal(string(d))
		return decimalText, err
	case Decimal:
		var decimalText string
		decimalText, err = partsDecimal(d.Coefficient(), d.Exponent())
		return decimalText, err
	case float64:
		var decimalText string
		decimalText, err = corebase.FloatDecimal(d, 64)
		return decimalText, err
	case float32:
		var decimalText string
		decimalText, err = corebase.FloatDecimal(float64(d), 32)
		return decimalText, err
	case nil:
		err = errors.New("expected a decimal, got null")
		return "", err
	}
	rv := reflect.ValueOf(v)
	rvType := rv.Type()
	if IsDecimalType(rvType) {
		// IsDecimalType admits a type whose pointer has the method set.
		d, ok := reflect.TypeAssert[Decimal](corebase.Addressable(rv))
		if ok {
			var decimalText string
			decimalText, err = partsDecimal(d.Coefficient(), d.Exponent())
			return decimalText, err
		}
	}
	tm, ok := corebase.TextMarshalerOf(v)
	if ok {
		b, err := tm.MarshalText()
		if err != nil {
			err = fmt.Errorf("marshal %s: %w", gowalker.TypeText(reflect.TypeOf(v)), err)
			return "", err
		}
		decimalText, err := corebase.ParseDecimal(string(b))
		return decimalText, err
	}
	kind := rv.Kind()
	switch kind {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		decimalText := strconv.FormatInt(rv.Int(), 10)
		return decimalText, nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		decimalText := strconv.FormatUint(rv.Uint(), 10)
		return decimalText, nil
	case reflect.Float32, reflect.Float64:
		decimalText, floatDecimalErr := corebase.FloatDecimal(rv.Float(), rv.Type().Bits())
		return decimalText, floatDecimalErr
	case reflect.String:
		decimalText, parseDecimalErr := corebase.ParseDecimal(rv.String())
		return decimalText, parseDecimalErr
	}
	err = fmt.Errorf("expected a decimal number or numeric string, got %s", gowalker.TypeText(reflect.TypeOf(v)))
	return "", err
}

// CompareDecimals compares two decimals exactly, returning -1, 0 or +1.
// Each operand is anything DecimalText accepts, pointers dereferenced; ok is
// false when either is not a decimal.
func CompareDecimals(a, b any) (cmp int, ok bool) {
	x, err := DecimalText(a)
	if err != nil {
		return 0, false
	}
	y, err := DecimalText(b)
	if err != nil {
		return 0, false
	}
	cmp = CompareDecimalText(x, y)
	return cmp, true
}

// ParseDecimal is DecimalText of s, a decimal in the JSON number grammar:
// the same text or the same error, with s never boxed. Text already
// canonical is returned as it is.
func ParseDecimal(s string) (string, error) {
	decimal, err := corebase.ParseDecimal(s)
	return decimal, err
}

// CompareDecimalText is CompareDecimals of two canonical texts (DecimalText),
// with neither parsed or boxed. The order of any other text is unspecified.
func CompareDecimalText(x, y string) int {
	xneg, yneg := strings.HasPrefix(x, "-"), strings.HasPrefix(y, "-")
	switch {
	case xneg && !yneg:
		return -1
	case !xneg && yneg:
		return 1
	case xneg:
		decimalText := compareMagnitude(y[1:], x[1:])
		return decimalText
	}
	decimalText := compareMagnitude(x, y)
	return decimalText
}

// compareMagnitude orders two unsigned canonical texts. Their integer parts
// carry no leading zeros, so the longer is the greater; equal lengths
// compare digit by digit, then the fractions, whose last digit is never
// zero, so a fraction that is a prefix of the other is the smaller.
func compareMagnitude(x, y string) int {
	xi, xf, _ := strings.Cut(x, ".")
	yi, yf, _ := strings.Cut(y, ".")
	c := cmp.Compare(len(xi), len(yi))
	if c != 0 {
		return c
	}
	c = strings.Compare(xi, yi)
	if c != 0 {
		return c
	}
	magnitude := strings.Compare(xf, yf)
	return magnitude
}

// partsDecimal renders coefficient × 10^exponent.
func partsDecimal(coefficient *big.Int, exponent int32) (string, error) {
	if coefficient == nil {
		err := errors.New("decimal has no coefficient")
		return "", err
	}
	digits := coefficient.String()
	neg := strings.HasPrefix(digits, "-")
	if neg {
		digits = digits[1:]
	}
	text, ok := corebase.RenderDecimal(neg, digits, "", int64(exponent))
	if !ok {
		err := fmt.Errorf("%se%d has more than %d digits", coefficient, exponent, MaxDecimalDigits)
		return "", err
	}
	return text, nil
}
