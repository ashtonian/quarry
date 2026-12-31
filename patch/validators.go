package patch

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/decimals"
)

// eachValue runs check on a value, or on each element of an array value,
// as the filter side reads value tags on array fields. Null, and a null
// element, pass: whether the path or its elements may be null is the
// nullability check's to decide, and a merge-patch null clears the field.
func eachValue(check func(any) error) Validator {
	var walk Validator
	walk = func(value any) error {
		if value == nil {
			return nil
		}
		items, ok := corevalue.AnySlice(value)
		if ok {
			var failures []error
			for _, item := range items {
				err := walk(item)
				if err != nil {
					failures = append(failures, err)
				}
			}
			err := errors.Join(failures...)
			return err
		}
		err := check(value)
		return err
	}
	return walk
}

// enumValidator admits a value in the enum set, by core.EnumAllows.
func enumValidator(values []string) Validator {
	values = slices.Clone(values)
	limit := strings.Join(values, ",")
	listed := strings.Join(values, ", ")
	validator := eachValue(func(value any) error {
		s, ok := value.(string)
		if !ok {
			err := fmt.Errorf("expected a string for enum validation, got %s", corebase.JSONKind(value))
			return err
		}
		if !core.EnumAllows(values, s) {
			err := constraintFailure(core.ConstraintEnum, limit, "value %q is not one of: %s", s, listed)
			return err
		}
		return nil
	})
	return validator
}

// lengthFailure is the constraint of b a value of n units breaks, nil for a
// length within them.
func lengthFailure(b core.Bounds, n int, units string) error {
	if b.MinLen != nil && n < *b.MinLen {
		err := constraintFailure(core.ConstraintMinLen, strconv.Itoa(*b.MinLen), "%d %s is fewer than the minimum length %d", n, units, *b.MinLen)
		return err
	}
	if b.MaxLen != nil && n > *b.MaxLen {
		err := constraintFailure(core.ConstraintMaxLen, strconv.Itoa(*b.MaxLen), "%d %s is more than the maximum length %d", n, units, *b.MaxLen)
		return err
	}
	return nil
}

// boundsValidator admits a value within the field's bounds. It reads the
// values normalization produces: a string, an int64 or uint64, a float64,
// a decimal's canonical text, or bytes, which a document's member holds as
// their base64 text.
func boundsValidator(b core.Bounds, info core.TypeInfo) Validator {
	elem := info.Type
	if elem == core.FieldTypeArray {
		elem = info.Elem
	}
	switch elem {
	case core.FieldTypeString:
		validator := eachValue(func(value any) error {
			s, ok := value.(string)
			if !ok {
				err := fmt.Errorf("expected a string for length validation, got %s", corebase.JSONKind(value))
				return err
			}
			n := utf8.RuneCountInString(s)
			err := lengthFailure(b, n, "characters")
			return err
		})
		return validator
	case core.FieldTypeBytes:
		validator := eachValue(func(value any) error {
			held, err := corevalue.NormalizeScalar(core.FieldTypeBytes, reflect.Invalid, value)
			if err != nil {
				return err
			}
			raw, ok := held.([]byte)
			if !ok {
				err = fmt.Errorf("expected bytes for length validation, got %s", corebase.JSONKind(value))
				return err
			}
			err = lengthFailure(b, len(raw), "bytes")
			return err
		})
		return validator
	case core.FieldTypeFloat:
		// A float field holds its value at its kind's precision, and its
		// bounds are read at that precision too, so max:"0.1" admits a
		// float32 field's 0.1.
		bits := 64
		if info.NumberKind == reflect.Float32 {
			bits = 32
		}
		lo, hi := floatBound(b.Min, bits, math.Inf(-1)), floatBound(b.Max, bits, math.Inf(1))
		validator := eachValue(func(value any) error {
			f, ok := value.(float64)
			if !ok {
				err := fmt.Errorf("expected a number for range validation, got %s", corebase.JSONKind(value))
				return err
			}
			if f < lo {
				err := constraintFailure(core.ConstraintMin, b.Min, "%s is less than the minimum %s", strconv.FormatFloat(f, 'g', -1, bits), b.Min)
				return err
			}
			if f > hi {
				err := constraintFailure(core.ConstraintMax, b.Max, "%s is greater than the maximum %s", strconv.FormatFloat(f, 'g', -1, bits), b.Max)
				return err
			}
			return nil
		})
		return validator
	}
	// Integers and decimals compare exactly. Only a decimal has Numeric.
	validator := eachValue(func(value any) error {
		if b.Min != "" {
			c, ok := core.CompareDecimals(value, b.Min)
			if !ok {
				err := fmt.Errorf("expected a number for range validation, got %s", corebase.JSONKind(value))
				return err
			}
			if c < 0 {
				err := constraintFailure(core.ConstraintMin, b.Min, "%v is less than the minimum %s", value, b.Min)
				return err
			}
		}
		if b.Max != "" {
			c, ok := core.CompareDecimals(value, b.Max)
			if !ok {
				err := fmt.Errorf("expected a number for range validation, got %s", corebase.JSONKind(value))
				return err
			}
			if c > 0 {
				err := constraintFailure(core.ConstraintMax, b.Max, "%v is greater than the maximum %s", value, b.Max)
				return err
			}
		}
		if b.Numeric != nil {
			text, ok := value.(string)
			if !ok {
				err := fmt.Errorf("expected a decimal's text for digits validation, got %s", corebase.JSONKind(value))
				return err
			}
			if !decimals.Fits(text, int64(b.Numeric.Precision), int64(b.Numeric.Scale)) {
				err := constraintFailure(core.ConstraintNumeric, b.Numeric.String(), "%s does not fit numeric(%s)", text, b.Numeric)
				return err
			}
		}
		return nil
	})
	return validator
}

// floatBound is a numeric bound at a float kind's precision; unbounded when
// absent. A bound beyond the kind's range is the infinity it rounds to,
// which bounds every finite value as written.
func floatBound(text string, bits int, unbounded float64) float64 {
	if text == "" {
		return unbounded
	}
	f, _ := strconv.ParseFloat(text, bits) // canonical decimal text: only ErrRange, with ±Inf
	return f
}

func constraintFailure(name, limit, format string, args ...any) error {
	err := newConstraintError(name, limit, fmt.Sprintf(format, args...))
	return err
}
