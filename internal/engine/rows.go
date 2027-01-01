package engine

import (
	"reflect"

	"github.com/ashtonian/quarry/filter"
)

// RowSlice is a result's rows: a []T of the resource's row type T, held as
// a reflect.Value. The code that scans, keys, splits and gathers a
// resource's rows works on it, so it compiles once for every row type
// rather than once for each: only quarry.Resource's typed methods convert
// it (TypedRows, RowsOf). The zero RowSlice is a nil []T; push makes it a
// slice of the first row's type.
type RowSlice struct {
	// V is a settable []T, so the slice grows in place; its elements, as
	// every slice's, are addressable.
	V reflect.Value
	// rules are the rules the rows were scanned by; nil for rows no scan
	// made, or made of several.
	rules *RowRules
}

// newRowSlice is make([]T, length, capacity) for of, []T: never nil.
func newRowSlice(of reflect.Type, length, capacity int) RowSlice {
	v := reflect.New(of).Elem()
	size := max(length, capacity)
	// Grow allocates the array into v's own header, where MakeSlice would
	// allocate another header for Set to copy from; but Grow(0) leaves v
	// nil.
	if size == 0 {
		empty := reflect.MakeSlice(of, 0, 0)
		v.Set(empty)
	}
	v.Grow(size)
	v.SetLen(length)
	rows := RowSlice{V: v}
	return rows
}

// RowsOf is items as a RowSlice, sharing their array.
func RowsOf[T any](items []T) RowSlice {
	v := reflect.ValueOf(&items).Elem()
	rows := RowSlice{V: v}
	return rows
}

// TypedRows is rows as the []T it holds, sharing its array; nil for the
// zero RowSlice. It reads the slice through its address: Interface of the
// addressable slice itself would copy the slice's header to the heap.
func TypedRows[T any](rows RowSlice) []T {
	if !rows.V.IsValid() {
		return nil
	}
	items := *rows.V.Addr().Interface().(*[]T)
	return items
}

// Len is the number of rows; 0 for the zero RowSlice.
func (s RowSlice) Len() int {
	if !s.V.IsValid() {
		return 0
	}
	n := s.V.Len()
	return n
}

// at is row i, addressable: setting it sets the slice's element.
func (s RowSlice) at(i int) reflect.Value {
	row := s.V.Index(i)
	return row
}

// Row is row i as a *T, the address of the slice's element, for a typed
// entry point to assert.
func (s RowSlice) Row(i int) any {
	row := s.at(i).Addr().Interface()
	return row
}

// Items are the rows, each a *T to its element of the slice's array, for
// code that serves rows without T; never nil.
func (s RowSlice) Items() []any {
	items := make([]any, s.Len())
	for i := range items {
		items[i] = s.Row(i)
	}
	return items
}

// extend lengthens s, made by newRowSlice and never shortened, to a larger
// capacity, as append grows a slice: the rows it adds are zero, as a new
// array's are.
func (s *RowSlice) extend() {
	s.V.Grow(max(s.V.Cap(), 1))
	s.V.SetLen(s.V.Cap())
}

// truncate shortens s to its first n rows.
func (s *RowSlice) truncate(n int) {
	if s.V.IsValid() {
		s.V.SetLen(n)
	}
}

// reserve makes room in s for n more rows of the type of, []T; for none it
// leaves s as it is.
func (s *RowSlice) reserve(of reflect.Type, n int) {
	if n == 0 {
		return
	}
	if !s.V.IsValid() {
		*s = newRowSlice(of, 0, n)
		return
	}
	s.V.Grow(n)
}

// push appends a copy of row to s.
func (s *RowSlice) push(row reflect.Value) {
	if !s.V.IsValid() {
		*s = newRowSlice(reflect.SliceOf(row.Type()), 0, 1)
	}
	n := s.V.Len()
	s.V.Grow(1)
	s.V.SetLen(n + 1)
	s.V.Index(n).Set(row)
}

// retain keeps, in order and in place, the rows of s keep reports true
// for; s keeps its array, so it stays a slice when keep refuses every row.
func (s *RowSlice) retain(keep func(row reflect.Value) (bool, error)) error {
	kept := 0
	for i := range s.Len() {
		row := s.at(i)
		ok, err := keep(row)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if kept != i {
			s.at(kept).Set(row)
		}
		kept++
	}
	if s.V.IsValid() {
		s.V.SetLen(kept)
	}
	return nil
}

// pushAll appends a copy of each of rows to s.
func (s *RowSlice) pushAll(rows RowSlice) {
	count := rows.Len()
	if count == 0 {
		return
	}
	s.reserve(rows.V.Type(), count)
	for i := range count {
		s.push(rows.at(i))
	}
}

// RowsPage is a page as the core builds it (Core.page): Rows are the
// page's rows in presentation order, and Page holds its every other
// member; its Items are nil.
type RowsPage struct {
	Rows RowSlice
	*filter.Page[int]
}

// gather is a new slice of s's rows at positions, in their order.
func (s RowSlice) gather(positions []int) RowSlice {
	gathered := newRowSlice(s.V.Type(), 0, len(positions))
	for _, at := range positions {
		gathered.push(s.at(at))
	}
	return gathered
}

// indices are 0 through n-1, the indices of n rows in order.
func indices(n int) []int {
	all := make([]int, n)
	for i := range all {
		all[i] = i
	}
	return all
}

// PageItems are p's rows as the []T its typed entry point returns, sharing
// their array: never nil, as filter.NewPage never leaves a page's items.
func PageItems[T any](p RowsPage) []T {
	items := TypedRows[T](p.Rows)
	if items == nil {
		items = []T{}
	}
	return items
}

// TypedPage is p as the page of T its typed entry point returns.
func TypedPage[T any](p RowsPage) *filter.Page[T] {
	items := PageItems[T](p)
	page := WithItems(p.Page, items)
	return page
}

// WithItems is page holding items in place of its own, with its every
// other member.
func WithItems[I, J any](page *filter.Page[I], items []J) *filter.Page[J] {
	out := &filter.Page[J]{
		Items:     items,
		PageInfo:  page.PageInfo,
		Relations: page.Relations,
		Truncated: page.Truncated,
		Expanded:  page.Expanded,
		Facets:    page.Facets,
		Groups:    page.Groups,
	}
	return out
}

// rowsIn is the number of rows slices hold together.
func rowsIn(slices ...RowSlice) int {
	total := 0
	for _, rows := range slices {
		total += rows.Len()
	}
	return total
}
