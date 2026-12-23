package filterkit

import (
	"errors"
	"fmt"

	"github.com/ashtonian/quarry/filter"
)

// ErrNilNode, NoChildren, CheckOneChild, NoFieldSchema and NoElements refuse
// a filter whose shape no statement renders and no plan evaluates
// (filtermem.CompileFilter): the parser never builds one, a programmatic AST
// can.
var ErrNilNode = errors.New("filter: nil AST node")

// NoChildren refuses n, a logical node of no children.
func NoChildren(n *filter.FilterNode) error {
	err := fmt.Errorf("filter: %s node has no children", n.Op)
	return err
}

// CheckOneChild refuses a filter.OpNot or filter.OpIsNotTrue node of other
// than one child.
func CheckOneChild(n *filter.FilterNode) error {
	switch len(n.Children) {
	case 1:
		return nil
	case 0:
		err := NoChildren(n)
		return err
	}
	err := fmt.Errorf("filter: %s node has %d children, want 1", n.Op, len(n.Children))
	return err
}

// NoFieldSchema refuses n, a condition of no field.
func NoFieldSchema(n *filter.FilterNode) error {
	err := fmt.Errorf("filter: $%s condition has no field schema", n.Op)
	return err
}

// NoElements refuses n, a `$some` / `$none` on a field that holds no
// elements.
func NoElements(n *filter.FilterNode) error {
	err := fmt.Errorf("filter: $%s on %s: the field has no elements", n.Op, n.Field.ExternalName)
	return err
}

// NotElementPath refuses f, a field a JSON array document's `$some` /
// `$none` condition names that reads no element of it.
func NotElementPath(f *filter.FieldSchema) error {
	err := fmt.Errorf("field %s is not an element path", f.ExternalName)
	return err
}

// UnsupportedOperator is the error for an operator the field type does not
// define; parsed filters never reach it (filter.CheckOperators), programmatic
// ASTs can.
func UnsupportedOperator(field *filter.FieldSchema, op filter.FilterOperator) error {
	err := fmt.Errorf("operator %q is not defined for %s field %q", op, field.DataType, field.ExternalName)
	return err
}

// CheckKeySet refuses a key set no statement renders and no plan evaluates
// (filtermem.CompileFilter): one of no table, of fewer than two columns, of
// no keys, or of columns of several tables.
func CheckKeySet(ks *filter.KeySet) error {
	if ks == nil || len(ks.Fields) < 2 || len(ks.Keys) == 0 || ks.Table == "" {
		err := fmt.Errorf("%w: key set node has no table, columns or keys", filter.ErrPolicyInvalid)
		return err
	}
	for _, f := range ks.Fields {
		if f.Table != ks.Fields[0].Table {
			err := fmt.Errorf("%w: key set spans %s and %s", filter.ErrPolicyInvalid, ks.Fields[0].Table, f.Table)
			return err
		}
	}
	return nil
}
