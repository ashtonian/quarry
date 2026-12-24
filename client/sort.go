package client

import "strings"

// Ordering is one sort key and its direction, of no row type: Asc's or
// Desc's. An Order[T] is an Ordering that names the row type its field
// belongs to, which a catalog's sort keys build; an Ordering is for a field
// named at run time.
type Ordering struct {
	field string
	desc  bool
}

// Asc sorts by the field named field, ascending.
func Asc(field string) Ordering {
	asc := Ordering{field: field}
	return asc
}

// Desc sorts by the field named field, descending.
func Desc(field string) Ordering {
	desc := Ordering{field: field, desc: true}
	return desc
}

// String is the ordering as the sort parameter spells it: field, or -field.
func (o Ordering) String() string {
	if o.desc {
		s := "-" + o.field
		return s
	}
	return o.field
}

// sortParam is the sort parameter: the orderings joined by commas.
func sortParam(orderings []Ordering) string {
	keys := make([]string, len(orderings))
	for i, o := range orderings {
		keys[i] = o.String()
	}
	joined := strings.Join(keys, ",")
	return joined
}

// Order is an Ordering of T's rows, from a SortKey's Asc or Desc. It
// converts to its Ordering and back, Ordering(o) and Order[T](o), at no
// cost, and has no method of its own, as Cond has one.
type Order[T any] Ordering

// Sort is a list of T's sort order, most significant key first.
type Sort[T any] []Order[T]
