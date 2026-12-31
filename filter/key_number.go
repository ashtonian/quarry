package filter

import (
	"fmt"
	"slices"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/filterbase"
)

// keyNumberField is the field that reads the number doc holds under c's key
// (PolicyConstraint.Key): a decimal member, whose reading is what the
// constraint counts as a number, at a path no schema declares.
func keyNumberField(doc *FieldSchema, c *PolicyConstraint) (*FieldSchema, error) {
	operators := FieldOperators(doc)
	if !slices.Contains(operators, OpHasKey) {
		err := fmt.Errorf("a constraint on a key compares a JSON document's member, and the field is %s", doc.DataType)
		return nil, err
	}
	switch c.Operator {
	case OpGt, OpGte, OpLt, OpLte:
	default:
		err := fmt.Errorf("a constraint on a key takes %s, %s, %s or %s, not %q", OpGt, OpGte, OpLt, OpLte, c.Operator)
		return nil, err
	}
	err := corevalue.CheckText(c.Key)
	if err != nil {
		err = fmt.Errorf("key %q: %w", c.Key, err)
		return nil, err
	}
	storage := StorageJSONB
	if doc.Storage != "" {
		storage = doc.Storage
	}
	path := &JSONPath{Table: doc.Table, Column: doc.Column, Expr: doc.Expr, Segments: []string{c.Key}, Storage: storage}
	filterbase.OfPath(path).BindsKey = true
	number := &FieldSchema{
		ExternalName: doc.ExternalName + "." + c.Key,
		Table:        doc.Table,
		Column:       doc.RowColumn(),
		DataType:     core.FieldTypeDecimal,
		Path:         path,
	}
	return number, nil
}

// heldNumber is compare, a comparison of the number doc holds under a key,
// as a policy reads it: False, not Unknown, where doc holds no number there,
// so that its negation admits the row, and Unknown where the column is NULL.
func heldNumber(doc *FieldSchema, compare *FilterNode) *FilterNode {
	notTrue := &FilterNode{Op: OpIsNotTrue, Children: []*FilterNode{compare}}
	holds := &FilterNode{Op: OpNot, Children: []*FilterNode{notTrue}}
	noDocument := &FilterNode{Op: OpAnd, Children: []*FilterNode{{Field: doc, Op: OpNull}, unknownNode()}}
	held := &FilterNode{Op: OpOr, Children: []*FilterNode{holds, noDocument}}
	return held
}
