package engine

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/backend"
)

// Expectation is a value the stored row of a write of one key must hold for
// the write to write it: an option of the write, or a row's of a batch
// (RowUpdate.Expect).
type Expectation struct {
	column string
	value  any
	// version expects value of the resource's version column, whatever its
	// name.
	version bool
}

func (e Expectation) applyUpdate(c *UpdateConfig) { c.expect = append(c.expect, e) }

func (e Expectation) applyDelete(c *deleteConfig) { c.expect = append(c.expect, e) }

// ExpectVersion expects the version column to hold version.
func ExpectVersion(version int64) Expectation {
	expectation := Expectation{value: version, version: true}
	return expectation
}

// Expect expects column to hold value.
func Expect(column string, value any) Expectation {
	expectation := Expectation{column: column, value: value}
	return expectation
}

// expecting narrows where, the filter that selects the rows of keys, to a row
// that holds expect, and returns it with what tells a row that holds
// something else from a row where does not reach. Without an expectation it
// is where as it is, and nil.
func (r *Core) expecting(where *filter.FilterAST, keys []Key, expect []Expectation, now time.Time) (*filter.FilterAST, *backend.Expectation, error) {
	if len(expect) == 0 {
		return where, nil, nil
	}
	if len(keys) == 0 {
		err := fmt.Errorf("quarry: %s: an expected value is one row's, and a filter's target may hold several: target the row by its key", r.Table)
		return nil, nil, err
	}
	if len(keys) > 1 {
		err := fmt.Errorf("quarry: %s: an expected value is one row's, and the target names %d keys: give each row its own (RowUpdate.Expect)", r.Table, len(keys))
		return nil, nil, err
	}
	narrowed, expected, err := r.expectingOf(where, expect, now)
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", r.Table, err)
		return nil, nil, err
	}
	return narrowed, expected, nil
}

// expectingOf is expecting of the filter of one row, its errors without the
// table, which the caller names beside the row.
func (r *Core) expectingOf(where *filter.FilterAST, expect []Expectation, now time.Time) (*filter.FilterAST, *backend.Expectation, error) {
	if len(expect) == 0 {
		return where, nil, nil
	}
	expected, err := r.expected(expect, now)
	if err != nil {
		return nil, nil, err
	}
	expected.Reach = where
	narrowed := expected.Within(where)
	return narrowed, expected, nil
}

// expected is what expect holds a row to, whatever reaches the row.
func (r *Core) expected(expect []Expectation, now time.Time) (*backend.Expectation, error) {
	expected := &backend.Expectation{Values: make([]backend.ExpectedValue, len(expect))}
	for i, e := range expect {
		column, err := r.expectedColumn(e)
		if err != nil {
			return nil, err
		}
		constraint, err := r.expectedConstraint(column, e.value)
		if err != nil {
			err = fmt.Errorf("expected column %q: %w", column, err)
			return nil, err
		}
		held, err := filter.ApplyPolicyConstraintsAt(r.FilterSchema, nil, &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{constraint}}, now)
		if err != nil {
			err = fmt.Errorf("expected value: %w", err)
			return nil, err
		}
		expected.Values[i] = backend.ExpectedValue{Column: column, Condition: held.Root}
	}
	return expected, nil
}

// expectedColumn is the column e expects a value of, which the resource must
// read: a caller expects what a read answered.
func (r *Core) expectedColumn(e Expectation) (string, error) {
	if e.version {
		if r.writes.version == "" {
			err := errors.New("ExpectVersion: the resource declares no version column (VersionColumn)")
			return "", err
		}
		return r.writes.version, nil
	}
	if !slices.Contains(r.read, e.column) {
		err := fmt.Errorf("expected column %q is not a column the resource reads", e.column)
		return "", err
	}
	return e.column, nil
}

// expectedConstraint compares column with value as the database holds it: a
// value it holds as NULL (corevalue.StoredValue) is a test for NULL, which no
// equality passes, and one the column is too narrow for is a constraint no row
// passes, where PostgreSQL would fail the statement.
func (r *Core) expectedConstraint(column string, value any) (*filter.PolicyConstraint, error) {
	stored, null, err := corevalue.StoredValue(value)
	if err != nil {
		return nil, err
	}
	if null {
		isNull := &filter.PolicyConstraint{Field: column, Operator: filter.OpNull}
		return isNull, nil
	}
	declared, _ := r.provider.typing().Column(r.Table, column)
	if overflows(declared.Base, stored) {
		never := &filter.PolicyConstraint{Field: column, Operator: filter.OpUnknown}
		return never, nil
	}
	equals := &filter.PolicyConstraint{Field: column, Operator: filter.OpEq, Value: stored}
	return equals, nil
}

// integerBits are the widths of the integer types a catalog declares, by name
// (core.CatalogColumn.Base).
var integerBits = map[string]int{"smallint": 16, "integer": 32, "bigint": 64} //nolint:gochecknoglobals // a constant table; a map has no constant form

// overflows reports whether value is an integer a column of the type named
// declared cannot hold.
func overflows(declared string, value any) bool {
	bits, ok := integerBits[declared]
	if !ok {
		return false
	}
	largest := int64(1)<<(bits-1) - 1
	integer := reflect.ValueOf(value)
	switch {
	case integer.CanInt():
		n := integer.Int()
		outside := n > largest || n < -largest-1
		return outside
	case integer.CanUint():
		outside := integer.Uint() > uint64(largest)
		return outside
	}
	return false
}
