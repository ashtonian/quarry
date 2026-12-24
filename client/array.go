package client

// Array is T's array of scalars of type E whose elements compare for
// equality and membership: keys, enums, booleans. Contains and the NULL
// tests take the array whole; Some and None test its elements, one at a
// time, against a condition built from Element.
//
// An array declared as a document member holds, as its value, its elements
// of type E: elements of another JSON kind are no elements, and a member
// with none is null.
type Array[T, E any] struct{ name string }

// NewArray returns T's array named name.
func NewArray[T, E any](name string) *Array[T, E] {
	array := &Array[T, E]{name: name}
	return array
}

// ArrayElement is the row type of the conditions on an array's element of
// type E: an array's Element builds them, And, Or and Not combine them, and
// its Some and None take them. They name no field, so a list's filter and a
// row's conditions take none.
type ArrayElement[E any] struct{}

// Name is the field's name in the grammar.
func (a *Array[T, E]) Name() string { return a.name }

// Element is the array's element. Its comparisons, combined by And, Or and
// Not, build the conditions Some and None take.
func (a *Array[T, E]) Element() *Field[ArrayElement[E], E] {
	element := &Field[ArrayElement[E], E]{}
	return element
}

// Contains matches rows whose array holds every one of es. Contains of
// nothing matches every row whose array is not null.
func (a *Array[T, E]) Contains(es ...E) Cond[T] {
	contains := Cond[T](CompareList(a.name, OpContains, es))
	return contains
}

// Null matches rows whose array is null.
func (a *Array[T, E]) Null() Cond[T] {
	null := Cond[T](Compare(a.name, OpNull, true))
	return null
}

// NotNull matches rows whose array is not null.
func (a *Array[T, E]) NotNull() Cond[T] {
	notNull := Cond[T](Compare(a.name, OpNotNull, true))
	return notNull
}

// Append appends e to the array, as a JSON Patch operation (array_append).
// The server takes it on an array column, not on a document member.
func (a *Array[T, E]) Append(e E) Operation {
	operation := Append(Pointer(a.name), e)
	return operation
}

// Some matches rows with an element c holds for, every comparison in c
// holding for that one element. The empty filter matches rows with any
// element.
func (a *Array[T, E]) Some(c Cond[ArrayElement[E]]) Cond[T] {
	some := Cond[T](Nested(a.name, OpSome, Filter(c)))
	return some
}

// None matches rows with no element c holds for. The empty filter matches
// rows with no element.
func (a *Array[T, E]) None(c Cond[ArrayElement[E]]) Cond[T] {
	none := Cond[T](Nested(a.name, OpNone, Filter(c)))
	return none
}

// Every matches rows with no element c is not true for: an element c is
// unknown on fails it, as one c is false on does. A row with no element
// matches. The empty filter is ErrEmptyEvery.
func (a *Array[T, E]) Every(c Cond[ArrayElement[E]]) Cond[T] {
	quantified := Cond[T](Nested(a.name, OpEvery, Filter(c)))
	return quantified
}

// OrderedArray is an Array whose elements have an order: numbers,
// decimals, timestamps. It is an Array but for its Element, an Ordered
// field.
type OrderedArray[T, E any] struct{ name string }

// NewOrderedArray returns T's ordered array named name.
func NewOrderedArray[T, E any](name string) *OrderedArray[T, E] {
	orderedArray := &OrderedArray[T, E]{name: name}
	return orderedArray
}

// Name is the field's name in the grammar.
func (a *OrderedArray[T, E]) Name() string { return a.name }

// Element is the array's element; see Array.Element.
func (a *OrderedArray[T, E]) Element() *Ordered[ArrayElement[E], E] {
	element := &Ordered[ArrayElement[E], E]{}
	return element
}

// Contains is Array.Contains.
func (a *OrderedArray[T, E]) Contains(es ...E) Cond[T] {
	contains := Cond[T](CompareList(a.name, OpContains, es))
	return contains
}

// Null is Array.Null.
func (a *OrderedArray[T, E]) Null() Cond[T] {
	null := Cond[T](Compare(a.name, OpNull, true))
	return null
}

// NotNull is Array.NotNull.
func (a *OrderedArray[T, E]) NotNull() Cond[T] {
	notNull := Cond[T](Compare(a.name, OpNotNull, true))
	return notNull
}

// Append is Array.Append.
func (a *OrderedArray[T, E]) Append(e E) Operation {
	operation := Append(Pointer(a.name), e)
	return operation
}

// Some is Array.Some.
func (a *OrderedArray[T, E]) Some(c Cond[ArrayElement[E]]) Cond[T] {
	some := Cond[T](Nested(a.name, OpSome, Filter(c)))
	return some
}

// None is Array.None.
func (a *OrderedArray[T, E]) None(c Cond[ArrayElement[E]]) Cond[T] {
	none := Cond[T](Nested(a.name, OpNone, Filter(c)))
	return none
}

// Every is Array.Every.
func (a *OrderedArray[T, E]) Every(c Cond[ArrayElement[E]]) Cond[T] {
	quantified := Cond[T](Nested(a.name, OpEvery, Filter(c)))
	return quantified
}

// TextArray is an Array of strings, whose elements match by pattern and
// substring as well. It is an Array but for its Element, a Text field.
type TextArray[T any] struct{ name string }

// NewTextArray returns T's text array named name.
func NewTextArray[T any](name string) *TextArray[T] {
	textArray := &TextArray[T]{name: name}
	return textArray
}

// Name is the field's name in the grammar.
func (a *TextArray[T]) Name() string { return a.name }

// Element is the array's element; see Array.Element.
func (a *TextArray[T]) Element() *Text[ArrayElement[string]] {
	element := &Text[ArrayElement[string]]{}
	return element
}

// Contains is Array.Contains.
func (a *TextArray[T]) Contains(es ...string) Cond[T] {
	contains := Cond[T](CompareList(a.name, OpContains, es))
	return contains
}

// Null is Array.Null.
func (a *TextArray[T]) Null() Cond[T] {
	null := Cond[T](Compare(a.name, OpNull, true))
	return null
}

// NotNull is Array.NotNull.
func (a *TextArray[T]) NotNull() Cond[T] {
	notNull := Cond[T](Compare(a.name, OpNotNull, true))
	return notNull
}

// Append is Array.Append.
func (a *TextArray[T]) Append(e string) Operation {
	operation := Append(Pointer(a.name), e)
	return operation
}

// Some is Array.Some.
func (a *TextArray[T]) Some(c Cond[ArrayElement[string]]) Cond[T] {
	some := Cond[T](Nested(a.name, OpSome, Filter(c)))
	return some
}

// None is Array.None.
func (a *TextArray[T]) None(c Cond[ArrayElement[string]]) Cond[T] {
	none := Cond[T](Nested(a.name, OpNone, Filter(c)))
	return none
}

// Every is Array.Every.
func (a *TextArray[T]) Every(c Cond[ArrayElement[string]]) Cond[T] {
	quantified := Cond[T](Nested(a.name, OpEvery, Filter(c)))
	return quantified
}
