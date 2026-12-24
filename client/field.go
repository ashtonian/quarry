package client

// The field types follow the operators each value type can declare on the
// server. A field the server declares with fewer operators refuses the
// others (E2072), as it refuses any operator it does not allow.
//
// Every handle carries the row type T of the resource it belongs to, the
// row as the SDK declares it, and builds conditions of that row (Cond[T]):
// a condition on another resource's field does not compile where one of T
// is asked for.
//
// A handle is held by pointer, and each handle type declares every method
// it has: Ordered repeats Field's comparisons rather than embedding a
// Field. Go compiles a generic type's methods again for each row type,
// twice over for a value receiver, and with them the methods of every
// handle the type embeds. Declared this way a handle costs a program its
// own methods once. TestHandles_ExtendTheirBases holds each type to the
// methods of the types it extends.

// Field is a filterable field of T whose values have type V, compared for
// equality, membership and null: a key, an enum, a boolean.
type Field[T, V any] struct{ name string }

// NewField returns T's field named name.
func NewField[T, V any](name string) *Field[T, V] {
	field := &Field[T, V]{name: name}
	return field
}

// Name is the field's name in the grammar.
func (f *Field[T, V]) Name() string { return f.name }

// Eq matches rows whose field equals v.
func (f *Field[T, V]) Eq(v V) Cond[T] {
	eq := Cond[T](Compare(f.name, OpEq, v))
	return eq
}

// Ne matches rows whose field differs from v.
func (f *Field[T, V]) Ne(v V) Cond[T] {
	ne := Cond[T](Compare(f.name, OpNe, v))
	return ne
}

// In matches rows whose field is one of vs.
func (f *Field[T, V]) In(vs ...V) Cond[T] {
	matched := Cond[T](CompareList(f.name, OpIn, vs))
	return matched
}

// Nin matches rows whose field is none of vs.
func (f *Field[T, V]) Nin(vs ...V) Cond[T] {
	nin := Cond[T](CompareList(f.name, OpNin, vs))
	return nin
}

// Null matches rows whose field is null.
func (f *Field[T, V]) Null() Cond[T] {
	null := Cond[T](Compare(f.name, OpNull, true))
	return null
}

// NotNull matches rows whose field is not null.
func (f *Field[T, V]) NotNull() Cond[T] {
	notNull := Cond[T](Compare(f.name, OpNotNull, true))
	return notNull
}

// Ordered is a field whose values have an order: a number, a decimal (any
// type that marshals as its exact text, such as shopspring's), a timestamp.
// It compares as a Field does, and by order.
type Ordered[T, V any] struct{ name string }

// NewOrdered returns T's ordered field named name.
func NewOrdered[T, V any](name string) *Ordered[T, V] {
	ordered := &Ordered[T, V]{name: name}
	return ordered
}

// Name is the field's name in the grammar.
func (f *Ordered[T, V]) Name() string { return f.name }

// Eq is Field.Eq.
func (f *Ordered[T, V]) Eq(v V) Cond[T] {
	eq := Cond[T](Compare(f.name, OpEq, v))
	return eq
}

// Ne is Field.Ne.
func (f *Ordered[T, V]) Ne(v V) Cond[T] {
	ne := Cond[T](Compare(f.name, OpNe, v))
	return ne
}

// In is Field.In.
func (f *Ordered[T, V]) In(vs ...V) Cond[T] {
	matched := Cond[T](CompareList(f.name, OpIn, vs))
	return matched
}

// Nin is Field.Nin.
func (f *Ordered[T, V]) Nin(vs ...V) Cond[T] {
	nin := Cond[T](CompareList(f.name, OpNin, vs))
	return nin
}

// Null is Field.Null.
func (f *Ordered[T, V]) Null() Cond[T] {
	null := Cond[T](Compare(f.name, OpNull, true))
	return null
}

// NotNull is Field.NotNull.
func (f *Ordered[T, V]) NotNull() Cond[T] {
	notNull := Cond[T](Compare(f.name, OpNotNull, true))
	return notNull
}

// Gt matches rows whose field is greater than v.
func (f *Ordered[T, V]) Gt(v V) Cond[T] {
	gt := Cond[T](Compare(f.name, OpGt, v))
	return gt
}

// Gte matches rows whose field is at least v.
func (f *Ordered[T, V]) Gte(v V) Cond[T] {
	gte := Cond[T](Compare(f.name, OpGte, v))
	return gte
}

// Lt matches rows whose field is less than v.
func (f *Ordered[T, V]) Lt(v V) Cond[T] {
	lt := Cond[T](Compare(f.name, OpLt, v))
	return lt
}

// Lte matches rows whose field is at most v.
func (f *Ordered[T, V]) Lte(v V) Cond[T] {
	lte := Cond[T](Compare(f.name, OpLte, v))
	return lte
}

// Text is a string field of T: it compares as an Ordered field of strings
// does, and matches by pattern and substring.
type Text[T any] struct{ name string }

// NewText returns T's text field named name.
func NewText[T any](name string) *Text[T] {
	text := &Text[T]{name: name}
	return text
}

// Name is the field's name in the grammar.
func (f *Text[T]) Name() string { return f.name }

// Eq is Field.Eq.
func (f *Text[T]) Eq(v string) Cond[T] {
	eq := Cond[T](Compare(f.name, OpEq, v))
	return eq
}

// Ne is Field.Ne.
func (f *Text[T]) Ne(v string) Cond[T] {
	ne := Cond[T](Compare(f.name, OpNe, v))
	return ne
}

// In is Field.In.
func (f *Text[T]) In(vs ...string) Cond[T] {
	matched := Cond[T](CompareList(f.name, OpIn, vs))
	return matched
}

// Nin is Field.Nin.
func (f *Text[T]) Nin(vs ...string) Cond[T] {
	nin := Cond[T](CompareList(f.name, OpNin, vs))
	return nin
}

// Null is Field.Null.
func (f *Text[T]) Null() Cond[T] {
	null := Cond[T](Compare(f.name, OpNull, true))
	return null
}

// NotNull is Field.NotNull.
func (f *Text[T]) NotNull() Cond[T] {
	notNull := Cond[T](Compare(f.name, OpNotNull, true))
	return notNull
}

// Gt is Ordered.Gt.
func (f *Text[T]) Gt(v string) Cond[T] {
	gt := Cond[T](Compare(f.name, OpGt, v))
	return gt
}

// Gte is Ordered.Gte.
func (f *Text[T]) Gte(v string) Cond[T] {
	gte := Cond[T](Compare(f.name, OpGte, v))
	return gte
}

// Lt is Ordered.Lt.
func (f *Text[T]) Lt(v string) Cond[T] {
	lt := Cond[T](Compare(f.name, OpLt, v))
	return lt
}

// Lte is Ordered.Lte.
func (f *Text[T]) Lte(v string) Cond[T] {
	lte := Cond[T](Compare(f.name, OpLte, v))
	return lte
}

// Like matches rows whose field matches the SQL LIKE pattern (% any run, _
// one character, \ escapes).
func (f *Text[T]) Like(pattern string) Cond[T] {
	like := Cond[T](Compare(f.name, OpLike, pattern))
	return like
}

// ILike is Like, ignoring case.
func (f *Text[T]) ILike(pattern string) Cond[T] {
	iLike := Cond[T](Compare(f.name, OpILike, pattern))
	return iLike
}

// Contains matches rows whose field contains s.
func (f *Text[T]) Contains(s string) Cond[T] {
	contains := Cond[T](Compare(f.name, OpContains, s))
	return contains
}

// Time is a timestamp field of T. Its operands are Moments: an absolute
// time, or one relative to the server's clock.
type Time[T any] = Ordered[T, Moment]

// NewTime returns T's timestamp field named name.
func NewTime[T any](name string) *Time[T] {
	time := NewOrdered[T, Moment](name)
	return time
}

// SortKey sorts T's rows by a field. A sort-only field is a SortKey; the
// Sortable field types sort as one does.
type SortKey[T any] struct{ key string }

// NewSortKey returns the sort key of T's field named name.
func NewSortKey[T any](name string) *SortKey[T] {
	sortKey := &SortKey[T]{key: name}
	return sortKey
}

// Asc sorts by the field, ascending.
func (k *SortKey[T]) Asc() Order[T] {
	asc := Order[T](Asc(k.key))
	return asc
}

// Desc sorts by the field, descending.
func (k *SortKey[T]) Desc() Order[T] {
	desc := Order[T](Desc(k.key))
	return desc
}

// SortableField is a Field the server also sorts by.
type SortableField[T, V any] struct{ name string }

// NewSortableField returns T's sortable field named name.
func NewSortableField[T, V any](name string) *SortableField[T, V] {
	sortableField := &SortableField[T, V]{name: name}
	return sortableField
}

// Name is the field's name in the grammar.
func (f *SortableField[T, V]) Name() string { return f.name }

// Eq is Field.Eq.
func (f *SortableField[T, V]) Eq(v V) Cond[T] {
	eq := Cond[T](Compare(f.name, OpEq, v))
	return eq
}

// Ne is Field.Ne.
func (f *SortableField[T, V]) Ne(v V) Cond[T] {
	ne := Cond[T](Compare(f.name, OpNe, v))
	return ne
}

// In is Field.In.
func (f *SortableField[T, V]) In(vs ...V) Cond[T] {
	matched := Cond[T](CompareList(f.name, OpIn, vs))
	return matched
}

// Nin is Field.Nin.
func (f *SortableField[T, V]) Nin(vs ...V) Cond[T] {
	nin := Cond[T](CompareList(f.name, OpNin, vs))
	return nin
}

// Null is Field.Null.
func (f *SortableField[T, V]) Null() Cond[T] {
	null := Cond[T](Compare(f.name, OpNull, true))
	return null
}

// NotNull is Field.NotNull.
func (f *SortableField[T, V]) NotNull() Cond[T] {
	notNull := Cond[T](Compare(f.name, OpNotNull, true))
	return notNull
}

// Asc is SortKey.Asc.
func (f *SortableField[T, V]) Asc() Order[T] {
	asc := Order[T](Asc(f.name))
	return asc
}

// Desc is SortKey.Desc.
func (f *SortableField[T, V]) Desc() Order[T] {
	desc := Order[T](Desc(f.name))
	return desc
}

// SortableOrdered is an Ordered field the server also sorts by.
type SortableOrdered[T, V any] struct{ name string }

// NewSortableOrdered returns T's sortable ordered field named name.
func NewSortableOrdered[T, V any](name string) *SortableOrdered[T, V] {
	sortableOrdered := &SortableOrdered[T, V]{name: name}
	return sortableOrdered
}

// Name is the field's name in the grammar.
func (f *SortableOrdered[T, V]) Name() string { return f.name }

// Eq is Field.Eq.
func (f *SortableOrdered[T, V]) Eq(v V) Cond[T] {
	eq := Cond[T](Compare(f.name, OpEq, v))
	return eq
}

// Ne is Field.Ne.
func (f *SortableOrdered[T, V]) Ne(v V) Cond[T] {
	ne := Cond[T](Compare(f.name, OpNe, v))
	return ne
}

// In is Field.In.
func (f *SortableOrdered[T, V]) In(vs ...V) Cond[T] {
	matched := Cond[T](CompareList(f.name, OpIn, vs))
	return matched
}

// Nin is Field.Nin.
func (f *SortableOrdered[T, V]) Nin(vs ...V) Cond[T] {
	nin := Cond[T](CompareList(f.name, OpNin, vs))
	return nin
}

// Null is Field.Null.
func (f *SortableOrdered[T, V]) Null() Cond[T] {
	null := Cond[T](Compare(f.name, OpNull, true))
	return null
}

// NotNull is Field.NotNull.
func (f *SortableOrdered[T, V]) NotNull() Cond[T] {
	notNull := Cond[T](Compare(f.name, OpNotNull, true))
	return notNull
}

// Gt is Ordered.Gt.
func (f *SortableOrdered[T, V]) Gt(v V) Cond[T] {
	gt := Cond[T](Compare(f.name, OpGt, v))
	return gt
}

// Gte is Ordered.Gte.
func (f *SortableOrdered[T, V]) Gte(v V) Cond[T] {
	gte := Cond[T](Compare(f.name, OpGte, v))
	return gte
}

// Lt is Ordered.Lt.
func (f *SortableOrdered[T, V]) Lt(v V) Cond[T] {
	lt := Cond[T](Compare(f.name, OpLt, v))
	return lt
}

// Lte is Ordered.Lte.
func (f *SortableOrdered[T, V]) Lte(v V) Cond[T] {
	lte := Cond[T](Compare(f.name, OpLte, v))
	return lte
}

// Asc is SortKey.Asc.
func (f *SortableOrdered[T, V]) Asc() Order[T] {
	asc := Order[T](Asc(f.name))
	return asc
}

// Desc is SortKey.Desc.
func (f *SortableOrdered[T, V]) Desc() Order[T] {
	desc := Order[T](Desc(f.name))
	return desc
}

// SortableText is a Text field the server also sorts by.
type SortableText[T any] struct{ name string }

// NewSortableText returns T's sortable text field named name.
func NewSortableText[T any](name string) *SortableText[T] {
	sortableText := &SortableText[T]{name: name}
	return sortableText
}

// Name is the field's name in the grammar.
func (f *SortableText[T]) Name() string { return f.name }

// Eq is Field.Eq.
func (f *SortableText[T]) Eq(v string) Cond[T] {
	eq := Cond[T](Compare(f.name, OpEq, v))
	return eq
}

// Ne is Field.Ne.
func (f *SortableText[T]) Ne(v string) Cond[T] {
	ne := Cond[T](Compare(f.name, OpNe, v))
	return ne
}

// In is Field.In.
func (f *SortableText[T]) In(vs ...string) Cond[T] {
	matched := Cond[T](CompareList(f.name, OpIn, vs))
	return matched
}

// Nin is Field.Nin.
func (f *SortableText[T]) Nin(vs ...string) Cond[T] {
	nin := Cond[T](CompareList(f.name, OpNin, vs))
	return nin
}

// Null is Field.Null.
func (f *SortableText[T]) Null() Cond[T] {
	null := Cond[T](Compare(f.name, OpNull, true))
	return null
}

// NotNull is Field.NotNull.
func (f *SortableText[T]) NotNull() Cond[T] {
	notNull := Cond[T](Compare(f.name, OpNotNull, true))
	return notNull
}

// Gt is Ordered.Gt.
func (f *SortableText[T]) Gt(v string) Cond[T] {
	gt := Cond[T](Compare(f.name, OpGt, v))
	return gt
}

// Gte is Ordered.Gte.
func (f *SortableText[T]) Gte(v string) Cond[T] {
	gte := Cond[T](Compare(f.name, OpGte, v))
	return gte
}

// Lt is Ordered.Lt.
func (f *SortableText[T]) Lt(v string) Cond[T] {
	lt := Cond[T](Compare(f.name, OpLt, v))
	return lt
}

// Lte is Ordered.Lte.
func (f *SortableText[T]) Lte(v string) Cond[T] {
	lte := Cond[T](Compare(f.name, OpLte, v))
	return lte
}

// Like is Text.Like.
func (f *SortableText[T]) Like(pattern string) Cond[T] {
	like := Cond[T](Compare(f.name, OpLike, pattern))
	return like
}

// ILike is Text.ILike.
func (f *SortableText[T]) ILike(pattern string) Cond[T] {
	iLike := Cond[T](Compare(f.name, OpILike, pattern))
	return iLike
}

// Contains is Text.Contains.
func (f *SortableText[T]) Contains(s string) Cond[T] {
	contains := Cond[T](Compare(f.name, OpContains, s))
	return contains
}

// Asc is SortKey.Asc.
func (f *SortableText[T]) Asc() Order[T] {
	asc := Order[T](Asc(f.name))
	return asc
}

// Desc is SortKey.Desc.
func (f *SortableText[T]) Desc() Order[T] {
	desc := Order[T](Desc(f.name))
	return desc
}

// SortableTime is a Time field the server also sorts by.
type SortableTime[T any] = SortableOrdered[T, Moment]

// NewSortableTime returns T's sortable timestamp field named name.
func NewSortableTime[T any](name string) *SortableTime[T] {
	sortableTime := NewSortableOrdered[T, Moment](name)
	return sortableTime
}
