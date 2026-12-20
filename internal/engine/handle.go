package engine

// Handle carries an engine value inside a root type that embeds it. It has
// no exported field or method, so only quarry's own packages make or open
// one.
type Handle[E any] struct{ e *E }

// Wrap returns the handle of e.
func Wrap[E any](e *E) Handle[E] {
	h := Handle[E]{e: e}
	return h
}

// engineValue has a pointer receiver so that a generic root type embedding
// a Handle promotes it to its pointer alone: each method promoted to a
// generic type is compiled once per type argument.
func (h *Handle[E]) engineValue() *E {
	return h.e
}

// Holder is a pointer to a root type that embeds a Handle[E].
type Holder[E any] interface{ engineValue() *E }

// Of opens the engine value h holds.
func Of[E any](h Holder[E]) *E {
	e := h.engineValue()
	return e
}
