package pgxconn

import (
	"database/sql"
	"encoding"
	"encoding/binary"
	"fmt"
	"math/big"
	"reflect"

	"github.com/ashtonian/quarry/core"
)

// decimalReader reads a numeric's digits off the wire into a decimal type
// (core.IsDecimalType). It decodes them itself: pgx's own numeric allocates a
// number for each value, which the field's type, whose number is its own,
// could only copy.
type decimalReader struct {
	slot
	// coefficient, factor and form are kept from row to row, for their memory.
	coefficient, factor big.Int
	form                []byte
}

// The signs of a numeric on the wire.
const (
	numericPositive = 0x0000
	numericNegative = 0x4000
)

// nonFiniteNumerics are the texts of the numerics whose sign on the wire says
// they are no number.
var nonFiniteNumerics = map[uint16]string{ //nolint:gochecknoglobals // read-only
	0xC000: "NaN",
	0xD000: "Infinity",
	0xF000: "-Infinity",
}

// numericHeader is the length of what precedes a numeric's digits on the wire:
// how many there are, the weight of the first, the sign and the display scale.
const numericHeader = 8

// numericBase is the base of a numeric's digits on the wire, each of
// numericDigits decimal digits.
const (
	numericBase   = 10_000
	numericDigits = 4
)

// readWire puts the numeric src holds in the field, with the scale the server
// displays it at, as its text would: 1.50 keeps its zero.
func (r *decimalReader) readWire(src []byte) error {
	if src == nil {
		err := r.null()
		return err
	}
	if len(src) < numericHeader {
		err := fmt.Errorf("numeric of %d bytes", len(src))
		return err
	}
	count := int(binary.BigEndian.Uint16(src))
	weight := int(int16(binary.BigEndian.Uint16(src[2:])))
	sign := binary.BigEndian.Uint16(src[4:])
	scale := int(binary.BigEndian.Uint16(src[6:]))
	digits := src[numericHeader:]
	nonFinite, ok := nonFiniteNumerics[sign]
	if ok {
		scanner, _ := reflect.TypeAssert[sql.Scanner](r.value()) // scansDecimalForm
		err := scanner.Scan(nonFinite)
		return err
	}
	if sign != numericPositive && sign != numericNegative || len(digits) != 2*count {
		err := fmt.Errorf("numeric of sign %#04x and %d digits in %d bytes", sign, count, len(digits))
		return err
	}
	r.coefficient.SetUint64(0)
	for ; len(digits) > 0; digits = digits[2:] {
		r.factor.SetUint64(numericBase)
		r.coefficient.Mul(&r.coefficient, &r.factor)
		r.factor.SetUint64(uint64(binary.BigEndian.Uint16(digits)))
		r.coefficient.Add(&r.coefficient, &r.factor)
	}
	// The digits end at a multiple of numericDigits, the scale where the
	// column's declaration or the value's own text put it.
	r.shift(scale - (count-weight-1)*numericDigits)
	if sign == numericNegative {
		r.coefficient.Neg(&r.coefficient)
	}
	r.form = appendDecimal(r.form[:0], &r.coefficient, -scale)
	field, _ := reflect.TypeAssert[encoding.BinaryUnmarshaler](r.value()) // scansDecimalForm
	err := field.UnmarshalBinary(r.form)
	return err
}

// shift moves the coefficient's point by places, to the right where positive.
func (r *decimalReader) shift(places int) {
	sign := r.coefficient.Sign()
	if places == 0 || sign == 0 {
		return
	}
	size := max(places, -places)
	r.setPowerOfTen(size)
	if places > 0 {
		r.coefficient.Mul(&r.coefficient, &r.factor)
		return
	}
	r.coefficient.Quo(&r.coefficient, &r.factor)
}

// setPowerOfTen sets factor to 10^n, without allocating where it fits in a
// word, as it does for any scale but an extreme one.
func (r *decimalReader) setPowerOfTen(n int) {
	const wordDigits = 19
	if n <= wordDigits {
		power := uint64(1)
		for range n {
			power *= 10
		}
		r.factor.SetUint64(power)
		return
	}
	ten, exponent := big.NewInt(10), big.NewInt(int64(n))
	r.factor.Exp(ten, exponent, nil)
}

// appendDecimal appends the binary form of coefficient × 10^exponent: the
// exponent in four bytes, then the coefficient as math/big writes a number for
// gob. github.com/shopspring/decimal's, which a type that embeds its Decimal
// has too.
func appendDecimal(form []byte, coefficient *big.Int, exponent int) []byte {
	const gobVersion = 1 << 1
	form = binary.BigEndian.AppendUint32(form, uint32(int32(exponent)))
	head := byte(gobVersion)
	sign := coefficient.Sign()
	if sign < 0 {
		head |= 1
	}
	form = append(form, head)
	start := len(form)
	size := (coefficient.BitLen() + 7) / 8
	form = append(form, make([]byte, size)...)
	coefficient.FillBytes(form[start:])
	return form
}

// scansDecimalForm reports whether t, a decimal type, reads appendDecimal's
// form as the number, and at the scale, that its Scan reads from the number's
// text.
func scansDecimalForm(t reflect.Type) bool {
	held := reflect.New(t)
	_, unmarshals := reflect.TypeAssert[encoding.BinaryUnmarshaler](held)
	_, scans := reflect.TypeAssert[sql.Scanner](held)
	_, decimal := reflect.TypeAssert[core.Decimal](held)
	if !unmarshals || !scans || !decimal {
		return false
	}
	reads := readsDecimalForm(t, "0", 0, 0) &&
		readsDecimalForm(t, "1.50", 150, -2) &&
		readsDecimalForm(t, "-922337203685477.5807", -9223372036854775807, -4)
	return reads
}

// readsDecimalForm reports whether a t that reads the form of coefficient ×
// 10^exponent holds both as a t that scans text, the same number, does.
func readsDecimalForm(t reflect.Type, text string, coefficient int64, exponent int) bool {
	scanned, unmarshaled := reflect.New(t), reflect.New(t)
	scanner, _ := reflect.TypeAssert[sql.Scanner](scanned) // scansDecimalForm
	err := scanner.Scan(text)
	if err != nil {
		return false
	}
	form := appendDecimal(nil, big.NewInt(coefficient), exponent)
	field, _ := reflect.TypeAssert[encoding.BinaryUnmarshaler](unmarshaled) // scansDecimalForm
	err = field.UnmarshalBinary(form)
	if err != nil {
		return false
	}
	want, _ := reflect.TypeAssert[core.Decimal](scanned)    // scansDecimalForm
	got, _ := reflect.TypeAssert[core.Decimal](unmarshaled) // scansDecimalForm
	number := got.Coefficient()
	same := number != nil && number.Cmp(want.Coefficient()) == 0 && got.Exponent() == want.Exponent()
	return same
}
