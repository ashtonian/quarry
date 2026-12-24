package client

// Document is T's JSON document field whose values have type V.
type Document[T, V any] struct{ name string }

// NewDocument returns T's document field named name.
func NewDocument[T, V any](name string) *Document[T, V] {
	document := &Document[T, V]{name: name}
	return document
}

// Name is the field's name in the grammar.
func (d *Document[T, V]) Name() string { return d.name }

// Eq matches rows whose document equals v.
func (d *Document[T, V]) Eq(v V) Cond[T] {
	eq := Cond[T](Compare(d.name, OpEq, v))
	return eq
}

// Ne matches rows whose document differs from v.
func (d *Document[T, V]) Ne(v V) Cond[T] {
	ne := Cond[T](Compare(d.name, OpNe, v))
	return ne
}

// Contains matches rows whose document contains v: every member v encodes,
// at any depth, is in the document with the same value.
func (d *Document[T, V]) Contains(v V) Cond[T] {
	contains := Cond[T](Compare(d.name, OpContains, v))
	return contains
}

// HasKey matches rows whose document has the top-level member key.
func (d *Document[T, V]) HasKey(key string) Cond[T] {
	hasKey := Cond[T](Compare(d.name, OpHasKey, key))
	return hasKey
}

// Null matches rows whose document is null.
func (d *Document[T, V]) Null() Cond[T] {
	null := Cond[T](Compare(d.name, OpNull, true))
	return null
}

// NotNull matches rows whose document is not null.
func (d *Document[T, V]) NotNull() Cond[T] {
	notNull := Cond[T](Compare(d.name, OpNotNull, true))
	return notNull
}

// Elements is T's JSON array of objects whose element members the server
// declares, with values of type V: it compares as a Document does, and
// Some, None and Every test one element against a condition of E, the
// element, whose fields are the element's members.
type Elements[T, E, V any] struct{ name string }

// NewElements returns T's element array named name.
func NewElements[T, E, V any](name string) *Elements[T, E, V] {
	elements := &Elements[T, E, V]{name: name}
	return elements
}

// Name is the field's name in the grammar.
func (e *Elements[T, E, V]) Name() string { return e.name }

// Eq is Document.Eq.
func (e *Elements[T, E, V]) Eq(v V) Cond[T] {
	eq := Cond[T](Compare(e.name, OpEq, v))
	return eq
}

// Ne is Document.Ne.
func (e *Elements[T, E, V]) Ne(v V) Cond[T] {
	ne := Cond[T](Compare(e.name, OpNe, v))
	return ne
}

// Contains is Document.Contains.
func (e *Elements[T, E, V]) Contains(v V) Cond[T] {
	contains := Cond[T](Compare(e.name, OpContains, v))
	return contains
}

// HasKey is Document.HasKey.
func (e *Elements[T, E, V]) HasKey(key string) Cond[T] {
	hasKey := Cond[T](Compare(e.name, OpHasKey, key))
	return hasKey
}

// Null is Document.Null.
func (e *Elements[T, E, V]) Null() Cond[T] {
	null := Cond[T](Compare(e.name, OpNull, true))
	return null
}

// NotNull is Document.NotNull.
func (e *Elements[T, E, V]) NotNull() Cond[T] {
	notNull := Cond[T](Compare(e.name, OpNotNull, true))
	return notNull
}

// Some matches rows with an element that c matches.
func (e *Elements[T, E, V]) Some(c Cond[E]) Cond[T] {
	some := Cond[T](Nested(e.name, OpSome, Filter(c)))
	return some
}

// None matches rows with no element that c matches.
func (e *Elements[T, E, V]) None(c Cond[E]) Cond[T] {
	none := Cond[T](Nested(e.name, OpNone, Filter(c)))
	return none
}

// Every matches rows with no element c is not true for, a row with no
// element included. The empty filter is ErrEmptyEvery.
func (e *Elements[T, E, V]) Every(c Cond[E]) Cond[T] {
	quantified := Cond[T](Nested(e.name, OpEvery, Filter(c)))
	return quantified
}

// Relation is T's to-many relation, has-many or many-to-many, to the rows
// of R, whose keys have type K. Its key comparisons (Eq, In, Null, ...) are
// a Field's, and ask whether a related row has that key; Some, None and
// Every filter by R's fields.
type Relation[T, R, K any] struct{ name string }

// NewRelation returns T's relation to R named name.
func NewRelation[T, R, K any](name string) *Relation[T, R, K] {
	relation := &Relation[T, R, K]{name: name}
	return relation
}

// Name is the relation's name in the grammar.
func (r *Relation[T, R, K]) Name() string { return r.name }

// Eq is Field.Eq of the related rows' keys.
func (r *Relation[T, R, K]) Eq(v K) Cond[T] {
	eq := Cond[T](Compare(r.name, OpEq, v))
	return eq
}

// Ne is Field.Ne of the related rows' keys.
func (r *Relation[T, R, K]) Ne(v K) Cond[T] {
	ne := Cond[T](Compare(r.name, OpNe, v))
	return ne
}

// In is Field.In of the related rows' keys.
func (r *Relation[T, R, K]) In(vs ...K) Cond[T] {
	matched := Cond[T](CompareList(r.name, OpIn, vs))
	return matched
}

// Nin is Field.Nin of the related rows' keys.
func (r *Relation[T, R, K]) Nin(vs ...K) Cond[T] {
	nin := Cond[T](CompareList(r.name, OpNin, vs))
	return nin
}

// Null is Field.Null of the related rows' keys.
func (r *Relation[T, R, K]) Null() Cond[T] {
	null := Cond[T](Compare(r.name, OpNull, true))
	return null
}

// NotNull is Field.NotNull of the related rows' keys.
func (r *Relation[T, R, K]) NotNull() Cond[T] {
	notNull := Cond[T](Compare(r.name, OpNotNull, true))
	return notNull
}

// Some matches rows with a related row that c matches; the empty filter
// matches rows with any related row.
func (r *Relation[T, R, K]) Some(c Cond[R]) Cond[T] {
	some := Cond[T](Nested(r.name, OpSome, Filter(c)))
	return some
}

// None matches rows with no related row that c matches; the empty filter
// matches rows with no related row.
func (r *Relation[T, R, K]) None(c Cond[R]) Cond[T] {
	none := Cond[T](Nested(r.name, OpNone, Filter(c)))
	return none
}

// Every matches rows with no visible related row c is not true for: a
// related row c is unknown on (a NULL it compares) fails it, as one c is
// false on does. A row with no related row matches; And it with
// r.NotNull() to require one. The empty filter is ErrEmptyEvery.
func (r *Relation[T, R, K]) Every(c Cond[R]) Cond[T] {
	quantified := Cond[T](Nested(r.name, OpEvery, Filter(c)))
	return quantified
}

// Replace sets the relation's members to keys, as a JSON Patch operation.
func (r *Relation[T, R, K]) Replace(keys ...K) Operation {
	operation := ReplaceMembers(r.name, keys)
	return operation
}

// Add adds keys to the relation's members, as a JSON Patch operation.
func (r *Relation[T, R, K]) Add(keys ...K) Operation {
	operation := AddMembers(r.name, keys)
	return operation
}

// Remove removes keys from the relation's members, as a JSON Patch
// operation. Unlike Remove of a path, it carries the keys.
func (r *Relation[T, R, K]) Remove(keys ...K) Operation {
	operation := RemoveMembers(r.name, keys)
	return operation
}

// Reference is T's to-one (belongs-to) relation to the rows of R, whose
// key has type K. Its key comparisons are a Field's; Is and IsNot filter
// by R's fields.
type Reference[T, R, K any] struct{ name string }

// NewReference returns T's reference to R named name.
func NewReference[T, R, K any](name string) *Reference[T, R, K] {
	reference := &Reference[T, R, K]{name: name}
	return reference
}

// Name is the reference's name in the grammar.
func (r *Reference[T, R, K]) Name() string { return r.name }

// Eq is Field.Eq of the referenced row's key.
func (r *Reference[T, R, K]) Eq(v K) Cond[T] {
	eq := Cond[T](Compare(r.name, OpEq, v))
	return eq
}

// Ne is Field.Ne of the referenced row's key.
func (r *Reference[T, R, K]) Ne(v K) Cond[T] {
	ne := Cond[T](Compare(r.name, OpNe, v))
	return ne
}

// In is Field.In of the referenced row's key.
func (r *Reference[T, R, K]) In(vs ...K) Cond[T] {
	matched := Cond[T](CompareList(r.name, OpIn, vs))
	return matched
}

// Nin is Field.Nin of the referenced row's key.
func (r *Reference[T, R, K]) Nin(vs ...K) Cond[T] {
	nin := Cond[T](CompareList(r.name, OpNin, vs))
	return nin
}

// Null is Field.Null of the referenced row's key.
func (r *Reference[T, R, K]) Null() Cond[T] {
	null := Cond[T](Compare(r.name, OpNull, true))
	return null
}

// NotNull is Field.NotNull of the referenced row's key.
func (r *Reference[T, R, K]) NotNull() Cond[T] {
	notNull := Cond[T](Compare(r.name, OpNotNull, true))
	return notNull
}

// Is matches rows whose referenced row c matches.
func (r *Reference[T, R, K]) Is(c Cond[R]) Cond[T] {
	matched := Cond[T](Nested(r.name, OpIs, Filter(c)))
	return matched
}

// IsNot matches rows whose referenced row c does not match, or that
// reference none.
func (r *Reference[T, R, K]) IsNot(c Cond[R]) Cond[T] {
	isNot := Cond[T](Nested(r.name, OpIsNot, Filter(c)))
	return isNot
}
