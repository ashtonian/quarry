package exchange

import (
	"errors"
	"fmt"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/quarryerr"
)

// Coded returns err as the coded error a client is answered with, and
// whether it has one: a *quarryerr.Error anywhere in its chain as it is;
// quarry.ErrNotFound and quarry.ErrNoSuchKey as E2101; a
// *quarryerr.ConstraintError as E2093 for the key or a unique constraint, E2099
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
func Coded(err error) (*quarryerr.Error, bool) {
	pe, ok := errors.AsType[*quarryerr.Error](err)
	if ok {
		return pe, true
	}
	ce, ok := errors.AsType[*quarryerr.ConstraintError](err)
	if ok {
		coded, known := constraintCoded(ce, err)
		return coded, known
	}
	switch {
	case errors.Is(err, quarry.ErrNotFound), errors.Is(err, quarry.ErrNoSuchKey):
		coded := quarryerr.NewError(quarryerr.CodeNotFound, "the scope reaches no row with this key", quarryerr.WithCause(err))
		return coded, true
	case errors.Is(err, quarry.ErrTooManyRows):
		coded := quarryerr.NewError(quarryerr.CodeTooManyRows, "the request reaches more rows than one request may", quarryerr.WithCause(err))
		return coded, true
	case errors.Is(err, quarry.ErrTenantUnbound):
		coded := quarryerr.NewError(quarryerr.CodeTenantUnbound, quarryerr.CodeTenantUnbound.ErrorMessage(), quarryerr.WithCause(err))
		return coded, true
	}
	return nil, false
}

// constraintCoded is the coded error of ce, a violation err carries, and
// whether ce is of a kind a code answers.
func constraintCoded(ce *quarryerr.ConstraintError, err error) (*quarryerr.Error, bool) {
	opts := []quarryerr.ErrorOption{quarryerr.WithCause(err)}
	switch {
	case ce.Key:
		opts = append(opts, quarryerr.WithDetail("key", true))
		if ce.Index >= 0 {
			opts = append(opts, quarryerr.WithIndex(ce.Index))
		}
		coded := quarryerr.NewError(quarryerr.CodeConflict, "a row with this key exists already", opts...)
		return coded, true
	case ce.Kind == quarryerr.ConstraintUnique:
		if ce.Constraint != "" {
			opts = append(opts, quarryerr.WithDetail("constraint", ce.Constraint))
		}
		if ce.Index >= 0 {
			opts = append(opts, quarryerr.WithIndex(ce.Index))
		}
		coded := quarryerr.NewError(quarryerr.CodeConflict, "a unique constraint holds the value already", opts...)
		return coded, true
	case ce.Kind == quarryerr.ConstraintReference:
		coded := quarryerr.NewError(quarryerr.CodeReferenceViolated, "a reference refuses the write", opts...)
		return coded, true
	case ce.Kind == quarryerr.ConstraintCheck:
		coded := quarryerr.NewError(quarryerr.CodeCheckViolated, "a check constraint refuses the row", opts...)
		return coded, true
	case ce.Kind == quarryerr.ConstraintNotNull && ce.Member != "":
		opts = append(opts, quarryerr.WithPath(core.FormatPointer(ce.Member)), quarryerr.WithField(ce.Member))
		if ce.Index >= 0 {
			opts = append(opts, quarryerr.WithIndex(ce.Index))
		}
		coded := quarryerr.NewError(quarryerr.CodeNotNullViolated, fmt.Sprintf("member %q takes no null, and the write gives it no value", ce.Member), opts...)
		return coded, true
	}
	return nil, false
}
