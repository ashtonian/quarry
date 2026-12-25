package corevalue

import (
	"database/sql/driver"
	"fmt"
	"reflect"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corebase"
)

// maxValuerDepth bounds how many Valuers StoredValue reads in a chain, each
// returning the next, so a Valuer that returns itself cannot loop.
const maxValuerDepth = 8

// StoredValue is the value the database holds for v, as a driver binds it:
// v followed through pointers and interfaces (core.Deref), then read
// through its driver.Valuer, again while the result is a Valuer, a
// pointer-receiver Valuer included. null reports SQL NULL: a nil value,
// pointer or interface, or a Valuer whose value is nil. A Valuer that fails
// is an error.
//
// A value of a type core.TypeOf classifies by the type itself
// (core.IsTypedScalar: time.Time, a UUID type, a decimal type and rowtype's
// six) is kept as it is. Where such a type
// has a Valuer, it writes the canonical text NormalizeScalar gives the
// value, so keeping the type loses nothing, and the value still compares
// as its type: a decimal by value, a UUID as a UUID. Every other Valuer
// (sql.NullString, an application's own codec) stands for the value it
// returns. Cursors, facets, memberships and relation keys read stored
// values through this one rule.
//
// More than 32 pointers and interfaces in a chain, as a *any holding
// itself makes, is an error (core.Deref), here and in every reader that
// follows them through it.
func StoredValue(v any) (value any, null bool, err error) {
	if corebase.HeldAsIs(v) {
		return v, false, nil
	}
	for depth := 0; ; depth++ {
		v, err = core.Deref(v)
		if err != nil {
			return nil, false, err
		}
		if v == nil {
			return nil, true, nil
		}
		typeOf := reflect.TypeOf(v)
		if core.IsTypedScalar(typeOf) {
			return v, false, nil
		}
		valuer, ok := valuerOf(v)
		if !ok {
			return v, false, nil
		}
		if depth == maxValuerDepth {
			err = fmt.Errorf("reading the value of %s: more than %d Valuers in a chain", gowalker.TypeText(reflect.TypeOf(v)), maxValuerDepth)
			return nil, false, err
		}
		next, err := valuer.Value()
		if err != nil {
			err = fmt.Errorf("reading the value of %s: %w", gowalker.TypeText(reflect.TypeOf(v)), err)
			return nil, false, err
		}
		v = next
	}
}

// valuerOf is v's driver.Valuer, its pointer's for a pointer-receiver
// method: a value read from a row need not be addressable, so it is given
// a copy rather than losing its pointer methods.
func valuerOf(v any) (driver.Valuer, bool) {
	valuer, ok := v.(driver.Valuer)
	if ok {
		return valuer, true
	}
	rv := reflect.ValueOf(v)
	pointerTo := reflect.PointerTo(rv.Type())
	typeFor := reflect.TypeFor[driver.Valuer]()
	if !pointerTo.Implements(typeFor) {
		return nil, false
	}
	valuer, ok = reflect.TypeAssert[driver.Valuer](corebase.Addressable(rv))
	return valuer, ok
}
