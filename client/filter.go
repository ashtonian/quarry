package client

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
)

var (
	// ErrEmptyOr reports an Or of no filters. A disjunction of nothing
	// matches no row, which the grammar cannot express.
	ErrEmptyOr = errors.New("client: Or needs at least one filter")
	// ErrNegatedEmpty reports Not of the empty filter, which would match no
	// row; the grammar cannot express that either.
	ErrNegatedEmpty = errors.New("client: Not of the empty filter matches nothing")
	// ErrEmptyEvery reports Every of the empty filter, which every related
	// row or element satisfies, so it would match every row; the server
	// refuses it (E2086).
	ErrEmptyEvery = errors.New("client: Every of the empty filter matches every row")
	// ErrOperand reports an operand the grammar has no spelling for: a
	// non-finite number, a distance that is not positive, a relative time
	// finer than a second (ErrSubSecond), or a value encoding/json cannot
	// encode. It wraps the cause.
	ErrOperand = errors.New("client: an operand the grammar cannot express")
)

// Filter is a filter expression in quarry's request grammar, of no row
// type, sent as a list's filter parameter. The zero value matches every
// row. Filters are immutable: Compare, CompareList, Nested and Near build
// conditions, and AllOf, AnyOf and Negate combine them. A Cond[T] is a
// Filter that names the row type its fields belong to, which a catalog's
// handles build; a Filter is for a field named at run time, and what code
// that holds conditions of several row types works with.
//
// A filter the grammar cannot express (an AnyOf of nothing, Negate of the
// empty filter, an operand with no spelling in it) carries its error from
// the moment it is built, and encoding it returns that error.
type Filter struct {
	n   *node
	err error
}

// Cond is a Filter over the rows of type T. T's field handles build
// conditions, and And, Or and Not combine conditions of one row type. A
// relation's Some, None and Every, and a reference's Is and IsNot, take
// conditions of the target's row; an array's Some, None and Every take
// conditions on its element (ArrayElement), which name no field.
//
// T only keeps the conditions of different rows apart, so a Cond converts
// to its Filter and back, Filter(c) and Cond[T](f), at no cost; what a
// filter answers about itself (Filter.IsZero, Filter.Err) is asked of the
// Filter. Cond's one method is the encoding encoding/json looks for: Go
// compiles every method of a generic type again for each row type, used or
// not.
type Cond[T any] Filter

// node is a condition ({field: {op: operand}}) or a logical node ($and and
// $or over children, $not over one child). A condition on an array's
// element names no field ({op: operand}). The operand is encoded when the
// condition is built, so an operand that cannot be encoded is the filter's
// error at once and a filter never aliases the caller's values.
type node struct {
	op       string
	field    string
	operand  json.RawMessage
	children []*node
}

// The logical operators, which AllOf, AnyOf and Negate write.
const (
	opAnd = "$and"
	opOr  = "$or"
	opNot = "$not"
)

// FilterOp is an operator of a condition, as the server's filter grammar
// (quarry/filter's operator table) names it; quarry's client conformance
// tests read the requests this module records (quarry's
// testdata/client_requests.json) with the server's parser. A field takes
// the operators its schema declares (FilterFieldSchema.Operators, which
// names each without its $), and the server refuses the others (E2072).
type FilterOp string

// The operators of a condition.
const (
	OpEq         FilterOp = "$eq"
	OpNe         FilterOp = "$ne"
	OpGt         FilterOp = "$gt"
	OpGte        FilterOp = "$gte"
	OpLt         FilterOp = "$lt"
	OpLte        FilterOp = "$lte"
	OpIn         FilterOp = "$in"
	OpNin        FilterOp = "$nin"
	OpLike       FilterOp = "$like"
	OpILike      FilterOp = "$ilike"
	OpContains   FilterOp = "$contains"
	OpHasKey     FilterOp = "$has_key"
	OpNull       FilterOp = "$null"
	OpNotNull    FilterOp = "$not_null"
	OpSome       FilterOp = "$some"
	OpNone       FilterOp = "$none"
	OpEvery      FilterOp = "$every"
	OpIs         FilterOp = "$is"
	OpIsNot      FilterOp = "$is_not"
	OpNear       FilterOp = "$near"
	OpWithin     FilterOp = "$within"
	OpIntersects FilterOp = "$intersects"
)

// IsZero reports whether f is the empty filter, which matches every row.
func (f Filter) IsZero() bool {
	isZero := f.n == nil && f.err == nil
	return isZero
}

// Err is the error f carries, if the grammar cannot express it.
func (f Filter) Err() error { return f.err }

// MarshalJSON encodes f as a filter document: {} for the empty filter.
func (f Filter) MarshalJSON() ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.n == nil {
		empty := []byte("{}")
		return empty, nil
	}
	data, err := jsonv2.Marshal(f.n, json.DefaultOptionsV1())
	return data, err
}

// MarshalJSON encodes c as its Filter does.
func (c Cond[T]) MarshalJSON() ([]byte, error) {
	data, err := Filter(c).MarshalJSON()
	return data, err
}

// MarshalJSONTo writes n's document, {} for no condition.
func (n *node) MarshalJSONTo(enc *jsontext.Encoder) error {
	err := enc.WriteToken(jsontext.BeginObject)
	if err != nil {
		return err
	}
	if n != nil {
		err = n.writeMember(enc)
		if err != nil {
			return err
		}
	}
	err = enc.WriteToken(jsontext.EndObject)
	return err
}

// writeMember writes the one member n's document has.
func (n *node) writeMember(enc *jsontext.Encoder) error {
	name := n.op
	if n.field != "" {
		name = n.field
	}
	err := enc.WriteToken(jsontext.String(name))
	if err != nil {
		return err
	}
	switch {
	case n.op == opAnd || n.op == opOr:
		err = n.writeChildren(enc)
	case n.op == opNot:
		err = n.children[0].MarshalJSONTo(enc)
	case n.field != "":
		condition := &node{op: n.op, operand: n.operand}
		err = condition.MarshalJSONTo(enc)
	default:
		err = enc.WriteValue(jsontext.Value(n.operand))
	}
	return err
}

func (n *node) writeChildren(enc *jsontext.Encoder) error {
	err := enc.WriteToken(jsontext.BeginArray)
	if err != nil {
		return err
	}
	for _, child := range n.children {
		err = child.MarshalJSONTo(enc)
		if err != nil {
			return err
		}
	}
	err = enc.WriteToken(jsontext.EndArray)
	return err
}

// And matches the rows every condition matches; And of no conditions is the
// empty filter. Nested Ands are flattened, so a filter built up in a loop
// stays within the server's nesting depth.
func And[T any](conds ...Cond[T]) Cond[T] {
	combined := combine(opAnd, filters(conds))
	and := Cond[T](combined)
	return and
}

// Or matches the rows any condition matches. An Or holding the empty filter
// matches every row; an Or of no conditions is ErrEmptyOr. Nested Ors are
// flattened, as And's are.
func Or[T any](conds ...Cond[T]) Cond[T] {
	combined := combine(opOr, filters(conds))
	or := Cond[T](combined)
	return or
}

// Not matches the rows c does not. Not of the empty filter is
// ErrNegatedEmpty.
func Not[T any](c Cond[T]) Cond[T] {
	negated := Cond[T](Negate(Filter(c)))
	return negated
}

// filters are conds without their row type.
func filters[T any](conds []Cond[T]) []Filter {
	untyped := make([]Filter, len(conds))
	for i, c := range conds {
		untyped[i] = Filter(c)
	}
	return untyped
}

// AllOf is And of filters of no row type.
func AllOf(filters ...Filter) Filter {
	all := combine(opAnd, filters)
	return all
}

// AnyOf is Or of filters of no row type.
func AnyOf(filters ...Filter) Filter {
	anyOf := combine(opOr, filters)
	return anyOf
}

// combine is And (opAnd) or Or (opOr) of filters: the first filter's
// error, or the filters under one logical node, nested ones of the same
// operator flattened.
func combine(op string, filters []Filter) Filter {
	if op == opOr && len(filters) == 0 {
		invalid := Filter{err: ErrEmptyOr}
		return invalid
	}
	var kept []*node
	matchesAll := false
	for _, f := range filters {
		switch {
		case f.err != nil:
			return f
		case f.n == nil && op == opOr:
			matchesAll = true
		case f.n == nil:
			continue
		case f.n.op == op:
			kept = append(kept, f.n.children...)
		default:
			kept = append(kept, f.n)
		}
	}
	if matchesAll {
		return Filter{}
	}
	combined := logical(op, kept)
	return combined
}

// Negate is Not of a filter of no row type.
func Negate(f Filter) Filter {
	switch {
	case f.err != nil:
		return f
	case f.n == nil:
		invalid := Filter{err: ErrNegatedEmpty}
		return invalid
	}
	negated := Filter{n: &node{op: opNot, children: []*node{f.n}}}
	return negated
}

// logical is op over children: the empty filter for none, the child alone
// for one.
func logical(op string, children []*node) Filter {
	switch len(children) {
	case 0:
		return Filter{}
	case 1:
		only := Filter{n: children[0]}
		return only
	}
	combined := Filter{n: &node{op: op, children: children}}
	return combined
}

// Compare is the condition that field stands in op to operand, such as
// Compare("name", OpEq, "pump"): what a handle's Eq, Gt or Like builds,
// for a field named at run time. A condition on an array's element names
// no field, "". An operand encoding/json cannot encode is ErrOperand.
func Compare(field string, op FilterOp, operand any) Filter {
	raw, err := encoded(operand)
	if err != nil {
		invalid := Filter{err: fmt.Errorf("%w: %s %s: %w", ErrOperand, field, op, err)}
		return invalid
	}
	condition := Filter{n: &node{field: field, op: string(op), operand: raw}}
	return condition
}

// CompareList is Compare for an operator whose operand is a list of
// values: OpIn, OpNin, and OpContains of an array. values is a slice, a
// []uint8 one of numbers, and one of no values, nil included, is the empty
// list.
func CompareList(field string, op FilterOp, values any) Filter {
	condition := Compare(field, op, elementsOf(values))
	if condition.err == nil && string(condition.n.operand) == "null" {
		condition.n.operand = json.RawMessage("[]")
	}
	return condition
}

// Nested is the condition that field's related rows or elements stand in
// op to inner: OpSome, OpNone and OpEvery of a relation, a document array
// or a scalar array, OpIs and OpIsNot of a reference. inner is a filter
// of the related row, or of the element. It carries inner's error, and
// OpEvery of the empty filter is ErrEmptyEvery.
func Nested(field string, op FilterOp, inner Filter) Filter {
	if inner.err != nil {
		invalid := Filter{err: inner.err}
		return invalid
	}
	if op == OpEvery && inner.n == nil {
		invalid := Filter{err: ErrEmptyEvery}
		return invalid
	}
	condition := Compare(field, op, inner)
	return condition
}
