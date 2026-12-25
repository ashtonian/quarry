package filter

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core"
)

// AggregateFunc is a function a grouped list (Grouping) applies to a field's
// values. Each is exact, but for avg's last digit, and skips NULL, NaN and
// infinite values.
type AggregateFunc string

const (
	// AggregateCount counts the rows that hold a value.
	AggregateCount AggregateFunc = "count"
	// AggregateSum adds numbers exactly, a float by its shortest text.
	AggregateSum AggregateFunc = "sum"
	// AggregateAvg is the sum over the count, rounded half away from zero
	// to 16 digits after the point.
	AggregateAvg AggregateFunc = "avg"
	// AggregateMin and AggregateMax are the least and greatest value of a
	// number, a date or a timestamp.
	AggregateMin AggregateFunc = "min"
	AggregateMax AggregateFunc = "max"
)

// AggregateFuncs are the functions a field of type t takes, count first;
// nil for a type that takes none. A number takes all of them, a date or a
// timestamp count, min and max.
func AggregateFuncs(t core.FieldType) []AggregateFunc {
	switch t {
	case core.FieldTypeInt, core.FieldTypeFloat, core.FieldTypeDecimal:
		numbers := []AggregateFunc{AggregateCount, AggregateSum, AggregateAvg, AggregateMin, AggregateMax}
		return numbers
	case core.FieldTypeDate, core.FieldTypeTimestamp:
		instants := []AggregateFunc{AggregateCount, AggregateMin, AggregateMax}
		return instants
	}
	return nil
}

// ValidateAggregateTag refuses an `aggregate` struct tag no schema would be
// generated from: one naming anything but count, sum, avg, min and max. An
// empty tag is one a field leaves out, whose aggregates are every one its
// type takes. Code that writes a row type's tags checks them with it;
// whether a field's type takes the functions is judged by
// GenerateFilterSchema.
func ValidateAggregateTag(tag string) error {
	_, err := parseAggregateTag(tag)
	if err != nil {
		err = fmt.Errorf("aggregate:%q: %w", tag, err)
		return err
	}
	return nil
}

// parseAggregateTag reads the `aggregate` struct tag, function names
// separated by commas; nil for an empty tag.
func parseAggregateTag(tag string) ([]AggregateFunc, error) {
	if tag == "" {
		return nil, nil
	}
	var funcs []AggregateFunc
	for part := range strings.SplitSeq(tag, ",") {
		fn := AggregateFunc(strings.TrimSpace(part))
		switch fn {
		case AggregateCount, AggregateSum, AggregateAvg, AggregateMin, AggregateMax:
			funcs = append(funcs, fn)
		default:
			err := fmt.Errorf("unknown aggregate function %q", fn)
			return nil, err
		}
	}
	return funcs, nil
}

// aggregatesOf are the functions a field of type t takes that declared
// names, count with them: every one for none declared.
func aggregatesOf(t core.FieldType, declared []AggregateFunc) ([]AggregateFunc, error) {
	takes := AggregateFuncs(t)
	if takes == nil {
		err := fmt.Errorf("%s values take no aggregate: a number, a date and a timestamp do", t)
		return nil, err
	}
	if len(declared) == 0 {
		return takes, nil
	}
	for _, fn := range declared {
		if !slices.Contains(takes, fn) {
			err := fmt.Errorf("%s values take no %s", t, fn)
			return nil, err
		}
	}
	funcs := slices.DeleteFunc(takes, func(fn AggregateFunc) bool {
		dropped := fn != AggregateCount && !slices.Contains(declared, fn)
		return dropped
	})
	return funcs, nil
}

// CheckAggregatable refuses aggregates on f where no backend computes them
// alike: f is a scalar column or path of a number, a date or a timestamp,
// and f.Aggregates names count and functions its type takes.
func CheckAggregatable(f *FieldSchema) error {
	if f.Relation != nil {
		err := errors.New("a relation is not aggregated")
		return err
	}
	takes := AggregateFuncs(f.DataType)
	if takes == nil {
		err := fmt.Errorf("%s values take no aggregate: a number, a date and a timestamp do", f.DataType)
		return err
	}
	for _, fn := range f.Aggregates {
		if !slices.Contains(takes, fn) {
			err := fmt.Errorf("%s values take no %s", f.DataType, fn)
			return err
		}
	}
	return nil
}

// CheckGroupable refuses grouping by f where no backend groups it alike: f
// is a scalar column or path whose values have a key every backend reads the
// same (CheckFacetKeys). A relation and an array are counted by a facet.
func CheckGroupable(f *FieldSchema) error {
	switch {
	case f.Relation != nil:
		err := errors.New("a relation is not grouped by: facet it")
		return err
	case f.DataType == core.FieldTypeArray:
		err := errors.New("an array is not grouped by: facet it")
		return err
	}
	err := CheckFacetKeys(f)
	return err
}
