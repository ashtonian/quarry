package decimals

import (
	"math/big"

	"github.com/ashtonian/quarry/core"
)

// Total is an exact running sum of canonical decimals.
type Total struct{ sum fixed }

// Add adds x, canonical decimal text, to the total.
func (t *Total) Add(x string) {
	n := parseFixed(x)
	if t.sum.coefficient == nil {
		t.sum = n
		return
	}
	sum, addend, scale := align(t.sum, n)
	t.sum = fixed{coefficient: new(big.Int).Add(sum, addend), scale: scale}
}

// Text is the total's canonical text; ok is false when nothing was added.
func (t *Total) Text() (text string, ok bool, err error) {
	if t.sum.coefficient == nil {
		return "", false, nil
	}
	text, err = core.DecimalText(t.sum)
	return text, true, err
}

// DivPlaces is x / y rounded half away from zero at places digits after the
// point. A zero y is ErrDivisionByZero.
func DivPlaces(x, y string, places int) (string, error) {
	if y == "0" {
		return "", ErrDivisionByZero
	}
	dividend, divisor, _ := align(parseFixed(x), parseFixed(y))
	quotient := fixed{coefficient: divide(shift(dividend, places), divisor, halfAway), scale: places}
	text, err := core.DecimalText(quotient)
	return text, err
}

// Bucket is the greatest multiple of width, which is positive, not above x.
func Bucket(x, width string) (string, error) {
	value, step, scale := align(parseFixed(x), parseFixed(width))
	multiples := divide(value, step, down)
	bucket := fixed{coefficient: new(big.Int).Mul(multiples, step), scale: scale}
	text, err := core.DecimalText(bucket)
	return text, err
}
