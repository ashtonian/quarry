package exchange

import (
	"errors"
	"fmt"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
)

// Coded returns err as the coded error a client is answered with, and
// whether it has one: a *core.Error anywhere in its chain as it is;
// quarry.ErrNotFound and quarry.ErrNoSuchKey as E2101; a
// *core.ConstraintError as E2093 for the key or a unique constraint, E2099
// for a reference, E2100 for a check and E2124 for a member whose column
// takes no NULL; quarry.ErrTooManyRows as E2098;
// quarry.ErrTenantUnbound as E2122, the server's failure, with the catalog
// message alone. Every transport answers the same code for the same refusal
// through it. Any other error, an application's own among them, is not
// coded.
//
// A coded error discloses no more than the request names. E2101 is the
// same for a key no row has, a row outside the scope and text no key
// column holds. E2093 names the constraint (details.constraint) or the key
// (details.key) and, in a batch, the row (Index); a reference or check
// constraint is left unnamed, since the database names it and the name
// may describe the schema. E2124 names the member the write's body gives
// a value to (Field, Path) and, in a batch, the row; a column that takes
// no NULL and that no body of the write fills (ConstraintError.Member
// empty) is the server's to fill, and is not coded. The coded error wraps
// err, so errors.Is and errors.As still find the store's error under it.
func Coded(err error) (*core.Error, bool) {
	pe, ok := errors.AsType[*core.Error](err)
	if ok {
		return pe, true
	}
	ce, ok := errors.AsType[*core.ConstraintError](err)
	if ok {
		coded, known := constraintCoded(ce, err)
		return coded, known
	}
	switch {
	case errors.Is(err, quarry.ErrNotFound), errors.Is(err, quarry.ErrNoSuchKey):
		coded := core.NewError(core.CodeNotFound, "the scope reaches no row with this key", core.WithCause(err))
		return coded, true
	case errors.Is(err, quarry.ErrTooManyRows):
		coded := core.NewError(core.CodeTooManyRows, "the request reaches more rows than one request may", core.WithCause(err))
		return coded, true
	case errors.Is(err, quarry.ErrTenantUnbound):
		coded := core.NewError(core.CodeTenantUnbound, core.CodeTenantUnbound.ErrorMessage(), core.WithCause(err))
		return coded, true
	}
	return nil, false
}

// constraintCoded is the coded error of ce, a violation err carries, and
// whether ce is of a kind a code answers.
func constraintCoded(ce *core.ConstraintError, err error) (*core.Error, bool) {
	opts := []core.ErrorOption{core.WithCause(err)}
	switch {
	case ce.Key:
		opts = append(opts, core.WithDetail("key", true))
		if ce.Index >= 0 {
			opts = append(opts, core.WithIndex(ce.Index))
		}
		coded := core.NewError(core.CodeConflict, "a row with this key exists already", opts...)
		return coded, true
	case ce.Kind == core.ConstraintUnique:
		if ce.Constraint != "" {
			opts = append(opts, core.WithDetail("constraint", ce.Constraint))
		}
		if ce.Index >= 0 {
			opts = append(opts, core.WithIndex(ce.Index))
		}
		coded := core.NewError(core.CodeConflict, "a unique constraint holds the value already", opts...)
		return coded, true
	case ce.Kind == core.ConstraintReference:
		coded := core.NewError(core.CodeReferenceViolated, "a reference refuses the write", opts...)
		return coded, true
	case ce.Kind == core.ConstraintCheck:
		coded := core.NewError(core.CodeCheckViolated, "a check constraint refuses the row", opts...)
		return coded, true
	case ce.Kind == core.ConstraintNotNull && ce.Member != "":
		opts = append(opts, core.WithPath(core.FormatPointer(ce.Member)), core.WithField(ce.Member))
		if ce.Index >= 0 {
			opts = append(opts, core.WithIndex(ce.Index))
		}
		coded := core.NewError(core.CodeNotNullViolated, fmt.Sprintf("member %q takes no null, and the write gives it no value", ce.Member), opts...)
		return coded, true
	}
	return nil, false
}
